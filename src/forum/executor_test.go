package forum

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"gorm.io/gorm"

	"app/src/api/discord"
	"app/src/model"
)

type recordedRequest struct {
	Method string
	Path   string
	Body   map[string]any
}

type fakeDiscord struct {
	mu       sync.Mutex
	requests []recordedRequest
	// respond lets a test override the reply for a path.
	respond func(r *http.Request) (int, string)
}

func (f *fakeDiscord) handler(t *testing.T) http.HandlerFunc {
	t.Helper()
	return func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if r.Body != nil {
			_ = json.NewDecoder(r.Body).Decode(&body)
		}
		f.mu.Lock()
		f.requests = append(f.requests, recordedRequest{Method: r.Method, Path: r.URL.Path, Body: body})
		respond := f.respond
		f.mu.Unlock()
		if respond != nil {
			status, payload := respond(r)
			w.WriteHeader(status)
			_, _ = w.Write([]byte(payload))
			return
		}
		switch {
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/threads"):
			_, _ = w.Write([]byte(`{"id":"thread-1","parent_id":"forum-1"}`))
		case r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`{"id":"thread-1","applied_tags":[],"thread_metadata":{"archived":false,"auto_archive_duration":10080}}`))
		case r.Method == http.MethodPatch:
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/messages"):
			_, _ = w.Write([]byte(`{"id":"msg-1","channel_id":"thread-1"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"code":10003,"message":"Unknown Channel"}`))
		}
	}
}

func (f *fakeDiscord) snapshot() []recordedRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]recordedRequest, len(f.requests))
	copy(out, f.requests)
	return out
}

func newExecutor(t *testing.T, db *gorm.DB) (Executor, *fakeDiscord) {
	t.Helper()
	fake := &fakeDiscord{}
	server := httptest.NewServer(fake.handler(t))
	previous := discord.SetDiscordBotAPIBase(server.URL)
	t.Cleanup(func() {
		discord.SetDiscordBotAPIBase(previous)
		server.Close()
	})
	now := time.Date(2026, 11, 15, 9, 0, 0, 0, time.UTC)
	return Executor{
		DB:       db,
		BotToken: func() string { return "token-1" },
		GuildID:  func() string { return "guild-1" },
		TaskURL:  func(taskID string) string { return "https://kitsu.example/tasks/" + taskID },
		Recipients: func(taskID string, payload model.ForumPostMessagePayload) ([]string, []string, error) {
			return []string{"111111111111111111"}, nil, nil
		},
		Now:   func() time.Time { return now },
		Sleep: func(time.Duration) {},
	}, fake
}

func seedForumSettings(t *testing.T, db *gorm.DB) {
	t.Helper()
	settings := testSettings()
	if err := db.Create(&settings.Config).Error; err != nil {
		t.Fatalf("create config: %v", err)
	}
	for i := range settings.Routes {
		if err := db.Create(&settings.Routes[i]).Error; err != nil {
			t.Fatalf("create route: %v", err)
		}
	}
	for i := range settings.StatusRoles {
		if err := db.Create(&settings.StatusRoles[i]).Error; err != nil {
			t.Fatalf("create status role: %v", err)
		}
	}
	for i := range settings.Tags {
		if err := db.Create(&settings.Tags[i]).Error; err != nil {
			t.Fatalf("create tag: %v", err)
		}
	}
	for _, policy := range testPolicies() {
		if err := db.Create(&policy).Error; err != nil {
			t.Fatalf("create studio status policy: %v", err)
		}
	}
}

func seedForumTask(t *testing.T, db *gorm.DB, threadID, statusID string) {
	t.Helper()
	now := time.Date(2026, 11, 15, 9, 0, 0, 0, time.UTC)
	var thread *string
	if threadID != "" {
		thread = &threadID
	}
	row := model.ForumTask{
		TaskID:      "task-1",
		ProjectID:   "prod-1",
		TaskTypeID:  "tt-comp",
		EntityID:    "entity-1",
		EntityKind:  model.ForumEntityKindShot,
		Title:       "Compositing sq010 sh002",
		StatusID:    statusID,
		StatusSince: now,
		ForumID:     "forum-1",
		ThreadID:    thread,
		FirstSeenAt: now,
		LastSeenAt:  now,
	}
	if err := db.Create(&row).Error; err != nil {
		t.Fatalf("create forum task: %v", err)
	}
}

func enqueue(t *testing.T, db *gorm.DB, row model.ForumOutbox) model.ForumOutbox {
	t.Helper()
	id, err := model.EnqueueForumOutbox(db, row)
	if err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	loaded, err := loadOutbox(db, id)
	if err != nil {
		t.Fatalf("load outbox: %v", err)
	}
	return loaded
}

func loadOutbox(db *gorm.DB, id uint) (model.ForumOutbox, error) {
	var row model.ForumOutbox
	err := db.Where("id = ?", id).First(&row).Error
	return row, err
}

func TestExecutorCreatesThreadAndStoresThreadID(t *testing.T) {
	db := newForumDB(t)
	seedForumSettings(t, db)
	seedForumTask(t, db, "", "s-wfa")
	executor, fake := newExecutor(t, db)

	payload, _ := json.Marshal(model.ForumCreateThreadPayload{
		ForumID:        "forum-1",
		Name:           "Compositing sq010 sh002",
		Role:           model.ForumRoleWFA,
		ArchiveMinutes: model.ForumArchiveOtherMinutes,
		Card:           json.RawMessage(`{"embeds":[{"description":"card"}]}`),
	})
	row := enqueue(t, db, model.ForumOutbox{
		TaskID:    "task-1",
		Kind:      model.ForumOutboxCreateThread,
		DedupeKey: model.ForumCreateThreadDedupeKey("task-1", 0),
		Payload:   string(payload),
		State:     model.ForumOutboxPending,
		NotBefore: executor.Now(),
		CreatedAt: executor.Now(),
	})

	if _, err := executor.Drain(10); err != nil {
		t.Fatalf("Drain: %v", err)
	}
	task, err := model.FindForumTaskWithError(db, "task-1")
	if err != nil {
		t.Fatalf("load task: %v", err)
	}
	if task.ThreadID == nil || *task.ThreadID != "thread-1" {
		t.Errorf("thread id = %v, want it stored immediately", task.ThreadID)
	}
	done, err := loadOutbox(db, row.ID)
	if err != nil {
		t.Fatalf("load row: %v", err)
	}
	if done.State != model.ForumOutboxDone {
		t.Errorf("row state = %q", done.State)
	}
	requests := fake.snapshot()
	if len(requests) != 1 {
		t.Fatalf("requests = %d, want 1", len(requests))
	}
	if requests[0].Path != "/channels/forum-1/threads" {
		t.Errorf("path = %q", requests[0].Path)
	}
	tags, _ := requests[0].Body["applied_tags"].([]any)
	if len(tags) != 1 || tags[0] != "tag-wfa" {
		t.Errorf("applied tags = %v", requests[0].Body["applied_tags"])
	}
}

// P7 regression: main.go builds the Executor without a GuildID, so a create
// retried after a transient server error used to panic when it looked for the
// thread it may already have opened. The retry must resolve the guild from the
// production's forum settings, finish the create, and let the queued signal
// (the mention) proceed.
func TestExecutorRetriedCreateResolvesGuildFromProductionSettings(t *testing.T) {
	db := newForumDB(t)
	seedForumSettings(t, db)
	seedForumTask(t, db, "", "s-wfa")
	executor, fake := newExecutor(t, db)
	executor.GuildID = nil

	creates := 0
	fake.respond = func(r *http.Request) (int, string) {
		switch {
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/threads"):
			creates++
			if creates == 1 {
				return http.StatusBadGateway, `{}`
			}
			return http.StatusOK, `{"id":"thread-1","parent_id":"forum-1"}`
		case r.URL.Path == "/guilds/guild-1/threads/active":
			return http.StatusOK, `{"threads":[]}`
		case strings.HasSuffix(r.URL.Path, "/messages"):
			return http.StatusOK, `{"id":"msg-1","channel_id":"thread-1"}`
		}
		return http.StatusOK, `{"threads":[]}`
	}

	createPayload, _ := json.Marshal(model.ForumCreateThreadPayload{
		ForumID:        "forum-1",
		Name:           "Compositing sq010 sh002",
		Role:           model.ForumRoleWFA,
		ArchiveMinutes: model.ForumArchiveOtherMinutes,
		Card:           json.RawMessage(`{"embeds":[{"description":"card"}]}`),
	})
	createRow := enqueue(t, db, model.ForumOutbox{
		TaskID:    "task-1",
		Kind:      model.ForumOutboxCreateThread,
		DedupeKey: model.ForumCreateThreadDedupeKey("task-1", 0),
		Payload:   string(createPayload),
		State:     model.ForumOutboxPending,
		NotBefore: executor.Now(),
		CreatedAt: executor.Now(),
	})
	signalPayload, _ := json.Marshal(model.ForumPostMessagePayload{
		Intent:         model.ForumIntentStatusWFA,
		WindowOpenedAt: executor.Now(),
	})
	signalRow := enqueue(t, db, model.ForumOutbox{
		TaskID:      "task-1",
		Kind:        model.ForumOutboxPostMessage,
		DedupeKey:   model.ForumPostMessageCoalesceKey(model.ForumIntentStatusWFA, "task-1") + ":1",
		CoalesceKey: model.ForumPostMessageCoalesceKey(model.ForumIntentStatusWFA, "task-1"),
		Payload:     string(signalPayload),
		State:       model.ForumOutboxPending,
		NotBefore:   executor.Now(),
		CreatedAt:   executor.Now(),
	})

	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("retried create panicked: %v", r)
		}
	}()
	// First pass: the thread create fails with a 502 and goes back to pending.
	if _, err := executor.Drain(10); err != nil {
		t.Fatalf("Drain 1: %v", err)
	}
	if failed, err := loadOutbox(db, createRow.ID); err != nil || failed.State != model.ForumOutboxPending {
		t.Fatalf("create row after first drain = %v, %v; want pending", failed.State, err)
	}
	// Second pass: the retry must not panic.
	base := executor.Now()
	executor.Now = func() time.Time { return base.Add(2 * time.Minute) }
	if _, err := executor.Drain(10); err != nil {
		t.Fatalf("Drain 2: %v", err)
	}
	task, err := model.FindForumTaskWithError(db, "task-1")
	if err != nil {
		t.Fatalf("load task: %v", err)
	}
	if task.ThreadID == nil || *task.ThreadID != "thread-1" {
		t.Errorf("task thread id = %v, want the retried create to store it", task.ThreadID)
	}
	for _, row := range []model.ForumOutbox{createRow, signalRow} {
		done, err := loadOutbox(db, row.ID)
		if err != nil {
			t.Fatalf("load row %d: %v", row.ID, err)
		}
		if done.State != model.ForumOutboxDone {
			t.Errorf("row %d state = %q, want done", row.ID, done.State)
		}
	}
	mentioned := false
	for _, request := range fake.snapshot() {
		if request.Method == http.MethodPost && request.Path == "/channels/thread-1/messages" {
			mentioned = true
		}
	}
	if !mentioned {
		t.Errorf("the signal following the retried create was not posted")
	}
}

// Without any resolvable guild (no forum settings stored), the retried create
// must skip the duplicate search safely and retry the create normally instead
// of panicking.
func TestExecutorRetriedCreateWithoutGuildSkipsThreadSearch(t *testing.T) {
	db := newForumDB(t)
	seedForumTask(t, db, "", "s-wfa")
	executor, fake := newExecutor(t, db)
	executor.GuildID = nil

	creates := 0
	fake.respond = func(r *http.Request) (int, string) {
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/threads") {
			creates++
			if creates == 1 {
				return http.StatusBadGateway, `{}`
			}
			return http.StatusOK, `{"id":"thread-1","parent_id":"forum-1"}`
		}
		return http.StatusOK, `{"threads":[]}`
	}

	createPayload, _ := json.Marshal(model.ForumCreateThreadPayload{
		ForumID:        "forum-1",
		Name:           "Compositing sq010 sh002",
		Role:           model.ForumRoleWFA,
		ArchiveMinutes: model.ForumArchiveOtherMinutes,
	})
	createRow := enqueue(t, db, model.ForumOutbox{
		TaskID:    "task-1",
		Kind:      model.ForumOutboxCreateThread,
		DedupeKey: model.ForumCreateThreadDedupeKey("task-1", 0),
		Payload:   string(createPayload),
		State:     model.ForumOutboxPending,
		NotBefore: executor.Now(),
		CreatedAt: executor.Now(),
	})

	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("retried create panicked without a guild: %v", r)
		}
	}()
	if _, err := executor.Drain(10); err != nil {
		t.Fatalf("Drain 1: %v", err)
	}
	base := executor.Now()
	executor.Now = func() time.Time { return base.Add(2 * time.Minute) }
	if _, err := executor.Drain(10); err != nil {
		t.Fatalf("Drain 2: %v", err)
	}
	if creates != 2 {
		t.Errorf("thread create calls = %d, want the retry to attempt the create again", creates)
	}
	for _, request := range fake.snapshot() {
		if strings.Contains(request.Path, "/threads/active") {
			t.Errorf("unexpected guild thread search for %q", request.Path)
		}
	}
	task, err := model.FindForumTaskWithError(db, "task-1")
	if err != nil {
		t.Fatalf("load task: %v", err)
	}
	if task.ThreadID == nil || *task.ThreadID != "thread-1" {
		t.Errorf("task thread id = %v, want the retried create to store it", task.ThreadID)
	}
	if done, err := loadOutbox(db, createRow.ID); err != nil || done.State != model.ForumOutboxDone {
		t.Fatalf("create row after retry = %v, %v; want done", done.State, err)
	}
}

// A status change that opens a thread must also deliver its mention: the
// planner queues create + signal, the creation card names the recipients of the
// transition that opened the thread, and the signal that follows keeps its
// timeline entry without pinging the same people a second time.
func TestExecutorDeliversMentionForSignalFromStatusChangeCreate(t *testing.T) {
	db := newForumDB(t)
	seedForumSettings(t, db)
	now := time.Date(2026, 11, 15, 9, 0, 0, 0, time.UTC)
	planner := testPlanner(db, now)

	// A baselined task without a post; the next poll moves it to WFA.
	if _, err := planner.PlanTask(taskInput("s-wip", model.ForumRoleWIP), stubCard()); err != nil {
		t.Fatalf("baseline: %v", err)
	}
	planner.Now = now.Add(time.Minute)
	if _, err := planner.PlanTask(taskInput("s-wfa", model.ForumRoleWFA, "person-1"), stubCard()); err != nil {
		t.Fatalf("transition: %v", err)
	}

	executor, fake := newExecutor(t, db)
	window := planner.Now.Add(model.ForumMentionWindow)
	// The planner queues the signal at window start + mention window; a drain
	// 5s earlier must post nothing. A create from an earlier poll may still be
	// pending then, so assert on the signal row itself.
	executor.Now = func() time.Time { return window.Add(-5 * time.Second) }
	if _, err := executor.Drain(10); err != nil {
		t.Fatalf("Drain before window: %v", err)
	}
	for _, request := range fake.snapshot() {
		if request.Path == "/channels/thread-1/messages" {
			t.Fatalf("signal posted 5s before the mention window: %+v", request)
		}
	}
	executor.Now = func() time.Time { return window }
	if _, err := executor.Drain(10); err != nil {
		t.Fatalf("Drain: %v", err)
	}
	requests := fake.snapshot()
	if len(requests) != 2 {
		t.Fatalf("requests = %d, want the thread create then the signal message", len(requests))
	}
	if requests[0].Path != "/channels/forum-1/threads" {
		t.Errorf("thread create path = %q", requests[0].Path)
	}
	if requests[1].Path != "/channels/thread-1/messages" {
		t.Errorf("signal path = %q, want it posted into the created thread", requests[1].Path)
	}
	// The creation card carries the ping now (it is the message that opens the
	// thread), and the signal of the same transition repeats no mention.
	first, _ := requests[0].Body["message"].(map[string]any)
	if content, _ := first["content"].(string); !strings.HasPrefix(content, "<@111111111111111111>") {
		t.Errorf("thread card content = %q, want the resolved mention first", content)
	}
	if content, _ := requests[1].Body["content"].(string); content != "" {
		t.Errorf("signal content = %q, want no repeated ping after the creation card", content)
	}
	var done int64
	if err := db.Model(&model.ForumOutbox{}).Where("state = ?", model.ForumOutboxDone).Count(&done).Error; err != nil {
		t.Fatalf("count done rows: %v", err)
	}
	if done != 2 {
		t.Errorf("done rows = %d, want the create and the signal both done", done)
	}
}

func TestExecutorSyncsUnarchiveThenRetag(t *testing.T) {
	db := newForumDB(t)
	seedForumSettings(t, db)
	seedForumTask(t, db, "thread-1", "s-done")
	executor, fake := newExecutor(t, db)
	fake.respond = func(r *http.Request) (int, string) {
		switch r.Method {
		case http.MethodGet:
			return http.StatusOK, `{"id":"thread-1","applied_tags":["tag-wfa"],"thread_metadata":{"archived":true,"auto_archive_duration":10080}}`
		case http.MethodPatch:
			return http.StatusNoContent, ""
		}
		return http.StatusNotFound, `{}`
	}

	enqueue(t, db, model.ForumOutbox{
		TaskID:      "task-1",
		Kind:        model.ForumOutboxSyncThread,
		DedupeKey:   model.ForumSyncThreadCoalesceKey("task-1") + ":1",
		CoalesceKey: model.ForumSyncThreadCoalesceKey("task-1"),
		Payload:     "{}",
		State:       model.ForumOutboxPending,
		NotBefore:   executor.Now(),
		CreatedAt:   executor.Now(),
	})

	if _, err := executor.Drain(10); err != nil {
		t.Fatalf("Drain: %v", err)
	}
	var patches []recordedRequest
	for _, request := range fake.snapshot() {
		if request.Method == http.MethodPatch {
			patches = append(patches, request)
		}
	}
	if len(patches) != 2 {
		t.Fatalf("patch calls = %d, want unarchive then retag", len(patches))
	}
	if patches[0].Body["archived"] != false {
		t.Errorf("first patch = %v, want archived:false", patches[0].Body)
	}
	if _, has := patches[0].Body["applied_tags"]; has {
		t.Errorf("unarchive patch must not carry tags: %v", patches[0].Body)
	}
	tags, _ := patches[1].Body["applied_tags"].([]any)
	if len(tags) != 1 || tags[0] != "tag-done" {
		t.Errorf("retag patch tags = %v", patches[1].Body["applied_tags"])
	}
	if patches[1].Body["auto_archive_duration"] != float64(model.ForumArchiveDoneMinutes) {
		t.Errorf("done archive duration = %v", patches[1].Body["auto_archive_duration"])
	}
}

func TestExecutorPostsSignalWithNonce(t *testing.T) {
	db := newForumDB(t)
	seedForumSettings(t, db)
	seedForumTask(t, db, "thread-1", "s-wfa")
	executor, fake := newExecutor(t, db)

	payload, _ := json.Marshal(model.ForumPostMessagePayload{
		Intent:         model.ForumIntentStatusWFA,
		WindowOpenedAt: executor.Now(),
	})
	row := enqueue(t, db, model.ForumOutbox{
		TaskID:      "task-1",
		Kind:        model.ForumOutboxPostMessage,
		DedupeKey:   model.ForumPostMessageCoalesceKey(model.ForumIntentStatusWFA, "task-1") + ":1",
		CoalesceKey: model.ForumPostMessageCoalesceKey(model.ForumIntentStatusWFA, "task-1"),
		Payload:     string(payload),
		State:       model.ForumOutboxPending,
		NotBefore:   executor.Now(),
		CreatedAt:   executor.Now(),
	})

	if _, err := executor.Drain(10); err != nil {
		t.Fatalf("Drain: %v", err)
	}
	requests := fake.snapshot()
	if len(requests) != 1 {
		t.Fatalf("requests = %d, want 1", len(requests))
	}
	if requests[0].Path != "/channels/thread-1/messages" {
		t.Errorf("path = %q", requests[0].Path)
	}
	if requests[0].Body["nonce"] != discord.ForumNonce("task-1", row.ID) {
		t.Errorf("nonce = %v", requests[0].Body["nonce"])
	}
	if requests[0].Body["enforce_nonce"] != true {
		t.Errorf("enforce_nonce = %v", requests[0].Body["enforce_nonce"])
	}
	content, _ := requests[0].Body["content"].(string)
	if content != "<@111111111111111111>" {
		t.Errorf("content = %q, want the mention-only contract", content)
	}
	bodyEmbeds, _ := requests[0].Body["embeds"].([]any)
	if len(bodyEmbeds) != 1 {
		t.Fatalf("embeds = %v, want 1", requests[0].Body["embeds"])
	}
	bodyEmbed, _ := bodyEmbeds[0].(map[string]any)
	description, _ := bodyEmbed["description"].(string)
	for _, want := range []string{"### 👀 WFA", "チェックをお願いします", "https://kitsu.example/tasks/task-1", "ステータス：wfa"} {
		if !strings.Contains(description, want) {
			t.Errorf("description %q missing %q", description, want)
		}
	}
	done, err := loadOutbox(db, row.ID)
	if err != nil {
		t.Fatalf("load row: %v", err)
	}
	if done.State != model.ForumOutboxDone {
		t.Errorf("state = %q", done.State)
	}
}

// TestExecutorRetriesSignalWhenRecipientResolutionFails reproduces the audit
// finding H3/F10: a failing reviewer resolution must not post the signal
// unmentioned and mark the row done. It must retry instead.
func TestExecutorRetriesSignalWhenRecipientResolutionFails(t *testing.T) {
	db := newForumDB(t)
	seedForumSettings(t, db)
	seedForumTask(t, db, "thread-1", "s-wfa")
	executor, fake := newExecutor(t, db)
	executor.Recipients = func(taskID string, payload model.ForumPostMessagePayload) ([]string, []string, error) {
		return nil, nil, errors.New("kitsu unavailable")
	}

	payload, _ := json.Marshal(model.ForumPostMessagePayload{Intent: model.ForumIntentStatusWFA})
	row := enqueue(t, db, model.ForumOutbox{
		TaskID:    "task-1",
		Kind:      model.ForumOutboxPostMessage,
		DedupeKey: "post:retry-resolution",
		Payload:   string(payload),
		State:     model.ForumOutboxPending,
		NotBefore: executor.Now(),
		CreatedAt: executor.Now(),
	})

	if _, err := executor.Drain(10); err != nil {
		t.Fatalf("Drain: %v", err)
	}
	if requests := fake.snapshot(); len(requests) != 0 {
		t.Fatalf("requests = %d, want no message while recipients are unresolved", len(requests))
	}
	got, err := loadOutbox(db, row.ID)
	if err != nil {
		t.Fatalf("load row: %v", err)
	}
	if got.State != model.ForumOutboxPending {
		t.Fatalf("state = %q, want pending for a later retry", got.State)
	}
	if got.LastErrorClass != "forum_recipient_resolution_failed" {
		t.Errorf("error class = %q", got.LastErrorClass)
	}
}

// TestExecutorSendsWithoutMentionsAfterRepeatedResolutionFailures checks the
// approved fallback: once the retries are spent the signal is posted without
// mentions, so the thread still records the state change.
func TestExecutorSendsWithoutMentionsAfterRepeatedResolutionFailures(t *testing.T) {
	db := newForumDB(t)
	seedForumSettings(t, db)
	seedForumTask(t, db, "thread-1", "s-wfa")
	executor, fake := newExecutor(t, db)
	calls := 0
	executor.Recipients = func(taskID string, payload model.ForumPostMessagePayload) ([]string, []string, error) {
		calls++
		return nil, nil, errors.New("kitsu unavailable")
	}

	payload, _ := json.Marshal(model.ForumPostMessagePayload{Intent: model.ForumIntentStatusWFA})
	row := enqueue(t, db, model.ForumOutbox{
		TaskID:    "task-1",
		Kind:      model.ForumOutboxPostMessage,
		DedupeKey: "post:resolution-giveup",
		Payload:   string(payload),
		State:     model.ForumOutboxPending,
		NotBefore: executor.Now(),
		CreatedAt: executor.Now(),
	})
	if err := db.Model(&model.ForumOutbox{}).Where("id = ?", row.ID).Update("attempts", forumRecipientResolutionMaxAttempts-1).Error; err != nil {
		t.Fatalf("mark attempted: %v", err)
	}

	if _, err := executor.Drain(10); err != nil {
		t.Fatalf("Drain: %v", err)
	}
	if calls != 1 {
		t.Fatalf("resolver calls = %d, want 1", calls)
	}
	// This is a resend (attempts > 1), so the drain first lists the thread's
	// messages looking for an already-posted copy; only the POST is the signal.
	var requests []recordedRequest
	for _, request := range fake.snapshot() {
		if request.Method == http.MethodPost {
			requests = append(requests, request)
		}
	}
	if len(requests) != 1 {
		t.Fatalf("posts = %d, want the unmentioned signal", len(requests))
	}
	content, _ := requests[0].Body["content"].(string)
	if strings.Contains(content, "<@111111111111111111>") {
		t.Errorf("content = %q, want no mention after failed resolutions", content)
	}
	bodyEmbeds, _ := requests[0].Body["embeds"].([]any)
	var description string
	if len(bodyEmbeds) == 1 {
		if bodyEmbed, ok := bodyEmbeds[0].(map[string]any); ok {
			description, _ = bodyEmbed["description"].(string)
		}
	}
	if !strings.Contains(description, "### 👀 WFA") || !strings.Contains(description, "チェックをお願いします") {
		t.Errorf("description %q, want the WFA signal", description)
	}
	got, err := loadOutbox(db, row.ID)
	if err != nil {
		t.Fatalf("load row: %v", err)
	}
	if got.State != model.ForumOutboxDone {
		t.Errorf("state = %q, want done", got.State)
	}
}

// TestExecutorCancelsSignalWithoutRecipients: resolved but empty targets must
// not post a bare message (D-06); the row is cancelled as no_recipient.
func TestExecutorCancelsSignalWithoutRecipients(t *testing.T) {
	db := newForumDB(t)
	seedForumSettings(t, db)
	seedForumTask(t, db, "thread-1", "s-wfa")
	executor, fake := newExecutor(t, db)
	executor.Recipients = func(taskID string, payload model.ForumPostMessagePayload) ([]string, []string, error) {
		return nil, nil, nil
	}

	payload, _ := json.Marshal(model.ForumPostMessagePayload{Intent: model.ForumIntentStatusWFA})
	row := enqueue(t, db, model.ForumOutbox{
		TaskID:    "task-1",
		Kind:      model.ForumOutboxPostMessage,
		DedupeKey: "post:no-recipient",
		Payload:   string(payload),
		State:     model.ForumOutboxPending,
		NotBefore: executor.Now(),
		CreatedAt: executor.Now(),
	})

	if _, err := executor.Drain(10); err != nil {
		t.Fatalf("Drain: %v", err)
	}
	if requests := fake.snapshot(); len(requests) != 0 {
		t.Fatalf("requests = %d, want none without recipients", len(requests))
	}
	got, err := loadOutbox(db, row.ID)
	if err != nil {
		t.Fatalf("load row: %v", err)
	}
	if got.State != model.ForumOutboxCancelled {
		t.Errorf("state = %q, want cancelled", got.State)
	}
	if got.Note != "no_recipient" {
		t.Errorf("note = %q, want no_recipient", got.Note)
	}
	var decision model.NotificationDecision
	if err := db.Where("task_id = ? AND outcome = ? AND suppress_reason = ?", "task-1", model.DecisionOutcomeSuppressed, "no_recipient").First(&decision).Error; err != nil {
		t.Fatalf("expected suppressed/no_recipient decision row: %v", err)
	}
}

// N1: when all WFA reviewers are excluded as the task's own assignees, the
// executor posts the timeline signal without mentions instead of cancelling.
func TestExecutorWFAAllReviewersSelfExcludedPostsWithoutMentions(t *testing.T) {
	db := newForumDB(t)
	seedForumSettings(t, db)
	seedForumTask(t, db, "thread-1", "s-wfa")
	if err := db.Model(&model.ForumTask{}).Where("task_id = ?", "task-1").Update("assignee_ids", `["person-1"]`).Error; err != nil {
		t.Fatalf("update assignees: %v", err)
	}
	recipients := Recipients{
		DB: db,
		ResolveAssignees: func(projectID string, ids []string) []string {
			out := make([]string, len(ids))
			for i, id := range ids {
				out[i] = "d-" + id
			}
			return out
		},
		ResolveReviewers: func(projectID, taskTypeID, taskTypeName string) ([]discord.ReviewerTarget, error) {
			return []discord.ReviewerTarget{{Kind: model.ReviewerTargetUser, ID: "d-person-1"}}, nil
		},
	}
	executor, fake := newExecutor(t, db)
	executor.RecipientsWithSuppress = recipients.ForTaskSignal

	payload, _ := json.Marshal(model.ForumPostMessagePayload{Intent: model.ForumIntentStatusWFA})
	row := enqueue(t, db, model.ForumOutbox{
		TaskID:    "task-1",
		Kind:      model.ForumOutboxPostMessage,
		DedupeKey: "post:wfa-self",
		Payload:   string(payload),
		State:     model.ForumOutboxPending,
		NotBefore: executor.Now(),
		CreatedAt: executor.Now(),
	})

	if _, err := executor.Drain(10); err != nil {
		t.Fatalf("Drain: %v", err)
	}
	got, err := loadOutbox(db, row.ID)
	if err != nil {
		t.Fatalf("load row: %v", err)
	}
	if got.State != model.ForumOutboxDone {
		t.Fatalf("state = %q (note=%q), want done", got.State, got.Note)
	}
	var posted map[string]any
	for _, req := range fake.snapshot() {
		if req.Method == "POST" && strings.HasSuffix(req.Path, "/messages") {
			posted = req.Body
		}
	}
	if posted == nil {
		t.Fatal("expected message posted without mentions")
	}
	if content, _ := posted["content"].(string); strings.Contains(content, "<@") {
		t.Fatalf("content = %q, want no mentions", content)
	}
}

// N2: when a WFA status signal and a comment mentioning a reviewer land in the
// same window, the comment signal must not re-mention the WFA reviewer, while
// still mentioning any third person.
func TestExecutorCommentSkipsWFAReviewersInSameWindow(t *testing.T) {
	db := newForumDB(t)
	seedForumSettings(t, db)
	seedForumTask(t, db, "thread-1", "s-wfa")
	executor, fake := newExecutor(t, db)
	now := executor.Now()
	executor.Recipients = func(taskID string, payload model.ForumPostMessagePayload) ([]string, []string, error) {
		switch payload.Intent {
		case model.ForumIntentStatusWFA:
			return []string{"111111111111111111"}, nil, nil
		case model.ForumIntentComment:
			out := make([]string, 0, len(payload.Mentions))
			for _, id := range payload.Mentions {
				switch id {
				case "reviewer":
					out = append(out, "111111111111111111")
				case "third":
					out = append(out, "222222222222222222")
				}
			}
			return out, nil, nil
		default:
			return nil, nil, nil
		}
	}

	wfaPayload, _ := json.Marshal(model.ForumPostMessagePayload{
		Intent:         model.ForumIntentStatusWFA,
		WindowOpenedAt: now,
	})
	enqueue(t, db, model.ForumOutbox{
		TaskID:      "task-1",
		Kind:        model.ForumOutboxPostMessage,
		DedupeKey:   model.ForumStatusCoalesceKey("task-1") + ":1",
		CoalesceKey: model.ForumStatusCoalesceKey("task-1"),
		Payload:     string(wfaPayload),
		State:       model.ForumOutboxPending,
		NotBefore:   now.Add(model.ForumMentionWindow),
		CreatedAt:   now,
	})
	commentPayload, _ := json.Marshal(model.ForumPostMessagePayload{
		Intent:         model.ForumIntentComment,
		WindowOpenedAt: now,
		Quote:          "please check",
		Mentions:       []string{"reviewer", "third"},
	})
	commentRow := enqueue(t, db, model.ForumOutbox{
		TaskID:    "task-1",
		Kind:      model.ForumOutboxPostMessage,
		DedupeKey: model.ForumCommentCoalesceKey("c-1", "task-1"),
		Payload:   string(commentPayload),
		State:     model.ForumOutboxPending,
		NotBefore: now,
		CreatedAt: now,
	})

	if _, err := executor.Drain(10); err != nil {
		t.Fatalf("Drain at t=0: %v", err)
	}
	executor.Now = func() time.Time { return now.Add(model.ForumMentionWindow) }
	if _, err := executor.Drain(10); err != nil {
		t.Fatalf("Drain at t=30s: %v", err)
	}
	got, err := loadOutbox(db, commentRow.ID)
	if err != nil {
		t.Fatalf("load comment row: %v", err)
	}
	if got.State != model.ForumOutboxDone {
		t.Fatalf("comment state = %q (note=%q), want done", got.State, got.Note)
	}
	var messages []string
	for _, req := range fake.snapshot() {
		if req.Method == "POST" && strings.HasSuffix(req.Path, "/messages") {
			if content, ok := req.Body["content"].(string); ok {
				messages = append(messages, content)
			}
		}
	}
	if len(messages) != 2 {
		t.Fatalf("posted %d messages (%v), want 2 (WFA + comment)", len(messages), messages)
	}
	if !strings.Contains(messages[0], "<@111111111111111111>") {
		t.Fatalf("WFA message = %q, want reviewer mentioned", messages[0])
	}
	if strings.Contains(messages[1], "<@111111111111111111>") {
		t.Fatalf("comment message = %q, must not re-mention WFA reviewer", messages[1])
	}
	if !strings.Contains(messages[1], "<@222222222222222222>") {
		t.Fatalf("comment message = %q, want third person mentioned", messages[1])
	}
}

// X5: when a comment row's mentions are emptied by the N2 WFA dedup, the
// cancel note and decision suppress_reason record duplicate_wfa_signal instead
// of no_recipient.
func TestExecutorCommentEmptiedByWFADedupRecordsDuplicateReason(t *testing.T) {
	db := newForumDB(t)
	seedForumSettings(t, db)
	seedForumTask(t, db, "thread-1", "s-wfa")
	executor, _ := newExecutor(t, db)
	now := executor.Now()
	executor.Recipients = func(taskID string, payload model.ForumPostMessagePayload) ([]string, []string, error) {
		return []string{"111111111111111111"}, nil, nil
	}

	wfaPayload, _ := json.Marshal(model.ForumPostMessagePayload{
		Intent:         model.ForumIntentStatusWFA,
		WindowOpenedAt: now,
	})
	enqueue(t, db, model.ForumOutbox{
		TaskID:      "task-1",
		Kind:        model.ForumOutboxPostMessage,
		DedupeKey:   model.ForumStatusCoalesceKey("task-1") + ":1",
		CoalesceKey: model.ForumStatusCoalesceKey("task-1"),
		Payload:     string(wfaPayload),
		State:       model.ForumOutboxPending,
		NotBefore:   now.Add(model.ForumMentionWindow),
		CreatedAt:   now,
	})
	commentPayload, _ := json.Marshal(model.ForumPostMessagePayload{
		Intent:         model.ForumIntentComment,
		WindowOpenedAt: now,
		Quote:          "please check",
		Mentions:       []string{"reviewer"},
	})
	commentRow := enqueue(t, db, model.ForumOutbox{
		TaskID:    "task-1",
		Kind:      model.ForumOutboxPostMessage,
		DedupeKey: model.ForumCommentCoalesceKey("c-1", "task-1"),
		Payload:   string(commentPayload),
		State:     model.ForumOutboxPending,
		NotBefore: now,
		CreatedAt: now,
	})

	executor.Now = func() time.Time { return now.Add(model.ForumMentionWindow) }
	if _, err := executor.Drain(10); err != nil {
		t.Fatalf("Drain: %v", err)
	}
	got, err := loadOutbox(db, commentRow.ID)
	if err != nil {
		t.Fatalf("load comment row: %v", err)
	}
	if got.State != model.ForumOutboxCancelled || got.Note != "duplicate_wfa_signal" {
		t.Fatalf("comment outbox = (%q, %q), want (cancelled, duplicate_wfa_signal)", got.State, got.Note)
	}
	var decision model.NotificationDecision
	if err := db.Where("task_id = ? AND signal_kind = ? AND outcome = ?", "task-1", "comment_mention", model.DecisionOutcomeSuppressed).First(&decision).Error; err != nil {
		t.Fatalf("load decision: %v", err)
	}
	if decision.SuppressReason != "duplicate_wfa_signal" {
		t.Fatalf("decision suppress_reason = %q, want duplicate_wfa_signal", decision.SuppressReason)
	}
}

// TestExecutorResolvesReviewersOncePerProductionAndTaskType: signals of the
// same production and task type within one drain share one reviewer lookup.
func TestExecutorResolvesReviewersOncePerProductionAndTaskType(t *testing.T) {
	db := newForumDB(t)
	seedForumSettings(t, db)
	seedForumTask(t, db, "thread-1", "s-wfa")
	secondThread := "thread-2"
	second := model.ForumTask{
		TaskID:      "task-2",
		ProjectID:   "prod-1",
		TaskTypeID:  "tt-comp",
		EntityID:    "entity-2",
		EntityKind:  model.ForumEntityKindShot,
		Title:       "Compositing sq010 sh003",
		StatusID:    "s-wfa",
		StatusSince: time.Date(2026, 11, 15, 9, 0, 0, 0, time.UTC),
		ForumID:     "forum-1",
		ThreadID:    &secondThread,
		FirstSeenAt: time.Date(2026, 11, 15, 9, 0, 0, 0, time.UTC),
		LastSeenAt:  time.Date(2026, 11, 15, 9, 0, 0, 0, time.UTC),
	}
	if err := db.Create(&second).Error; err != nil {
		t.Fatalf("create second task: %v", err)
	}
	executor, fake := newExecutor(t, db)
	calls := 0
	executor.Recipients = func(taskID string, payload model.ForumPostMessagePayload) ([]string, []string, error) {
		calls++
		return []string{"111111111111111111"}, nil, nil
	}

	for _, taskID := range []string{"task-1", "task-2"} {
		payload, _ := json.Marshal(model.ForumPostMessagePayload{Intent: model.ForumIntentStatusWFA})
		enqueue(t, db, model.ForumOutbox{
			TaskID:    taskID,
			Kind:      model.ForumOutboxPostMessage,
			DedupeKey: "post:" + taskID,
			Payload:   string(payload),
			State:     model.ForumOutboxPending,
			NotBefore: executor.Now(),
			CreatedAt: executor.Now(),
		})
	}

	if _, err := executor.Drain(10); err != nil {
		t.Fatalf("Drain: %v", err)
	}
	if calls != 1 {
		t.Errorf("resolver calls = %d, want 1 for the shared production and task type", calls)
	}
	var messages []recordedRequest
	for _, request := range fake.snapshot() {
		if request.Method == http.MethodPost && strings.HasSuffix(request.Path, "/messages") {
			messages = append(messages, request)
		}
	}
	if len(messages) != 2 {
		t.Fatalf("messages = %d, want one signal per task", len(messages))
	}
}

func TestExecutorPostWaitsForPendingSync(t *testing.T) {
	db := newForumDB(t)
	seedForumSettings(t, db)
	seedForumTask(t, db, "thread-1", "s-retake")
	executor, _ := newExecutor(t, db)

	enqueue(t, db, model.ForumOutbox{
		TaskID:      "task-1",
		Kind:        model.ForumOutboxSyncThread,
		DedupeKey:   model.ForumSyncThreadCoalesceKey("task-1") + ":1",
		CoalesceKey: model.ForumSyncThreadCoalesceKey("task-1"),
		Payload:     "{}",
		State:       model.ForumOutboxPending,
		NotBefore:   executor.Now().Add(time.Hour),
		CreatedAt:   executor.Now(),
	})
	signal := enqueue(t, db, model.ForumOutbox{
		TaskID:      "task-1",
		Kind:        model.ForumOutboxPostMessage,
		DedupeKey:   model.ForumPostMessageCoalesceKey(model.ForumIntentStatusRetake, "task-1") + ":1",
		CoalesceKey: model.ForumPostMessageCoalesceKey(model.ForumIntentStatusRetake, "task-1"),
		Payload:     `{"intent":"retake"}`,
		State:       model.ForumOutboxPending,
		NotBefore:   executor.Now(),
		CreatedAt:   executor.Now(),
	})

	processed, err := executor.Drain(10)
	if err != nil {
		t.Fatalf("Drain: %v", err)
	}
	if processed != 0 {
		t.Fatalf("processed = %d, want the signal blocked by the pending sync", processed)
	}
	row, err := loadOutbox(db, signal.ID)
	if err != nil {
		t.Fatalf("load row: %v", err)
	}
	if row.State != model.ForumOutboxPending {
		t.Errorf("state = %q, want pending", row.State)
	}
}

func TestExecutorRetriesRateLimitWithoutConsumingAttempts(t *testing.T) {
	db := newForumDB(t)
	seedForumSettings(t, db)
	seedForumTask(t, db, "thread-1", "s-wfa")
	executor, fake := newExecutor(t, db)
	fake.respond = func(r *http.Request) (int, string) {
		return http.StatusTooManyRequests, `{"retry_after":12,"message":"rate limited"}`
	}

	payload, _ := json.Marshal(model.ForumPostMessagePayload{Intent: model.ForumIntentStatusWFA})
	row := enqueue(t, db, model.ForumOutbox{
		TaskID:    "task-1",
		Kind:      model.ForumOutboxPostMessage,
		DedupeKey: "post:1",
		Payload:   string(payload),
		State:     model.ForumOutboxPending,
		NotBefore: executor.Now(),
		CreatedAt: executor.Now(),
	})

	if _, err := executor.Drain(10); !errors.Is(err, ErrForumRateLimited) {
		t.Fatalf("Drain err = %v, want ErrForumRateLimited", err)
	}
	got, err := loadOutbox(db, row.ID)
	if err != nil {
		t.Fatalf("load row: %v", err)
	}
	if got.State != model.ForumOutboxPending {
		t.Fatalf("state = %q, want pending after a 429", got.State)
	}
	if got.Attempts != 0 {
		t.Errorf("attempts = %d, a rate limit must not count as an attempt", got.Attempts)
	}
	if !got.NextAttemptAt.Equal(executor.Now().Add(12 * time.Second)) {
		t.Errorf("next attempt = %v", got.NextAttemptAt)
	}
}

// TestDrainStopsWhileDiscordIsRateLimited reproduces the audit finding: a 429
// with no retry_after for a global limit must end the drain pass instead of
// letting it claim the next 49 rows and hammer Discord.
func TestDrainStopsWhileDiscordIsRateLimited(t *testing.T) {
	db := newForumDB(t)
	seedForumSettings(t, db)
	seedForumTask(t, db, "thread-1", "s-wfa")
	executor, fake := newExecutor(t, db)
	fake.respond = func(r *http.Request) (int, string) {
		if r.URL.Path == "/channels/thread-1/messages" {
			return http.StatusTooManyRequests, `{"message":"You are being rate limited.","global":true,"retry_after":0}`
		}
		return http.StatusOK, `{"id":"thread-1"}`
	}
	for i := 0; i < 5; i++ {
		payload, _ := json.Marshal(model.ForumPostMessagePayload{Intent: model.ForumIntentStatusWFA})
		enqueue(t, db, model.ForumOutbox{
			TaskID:    "task-1",
			Kind:      model.ForumOutboxPostMessage,
			DedupeKey: fmt.Sprintf("post:%d", i),
			Payload:   string(payload),
			State:     model.ForumOutboxPending,
			NotBefore: executor.Now(),
			CreatedAt: executor.Now(),
		})
	}

	_, err := executor.Drain(50)
	if !errors.Is(err, ErrForumRateLimited) {
		t.Fatalf("Drain error = %v, want ErrForumRateLimited", err)
	}
	if got := len(fake.snapshot()); got != 1 {
		t.Errorf("discord requests = %d, want the drain to stop after the first 429", got)
	}
}

func TestExecutorFailsOnPermanentError(t *testing.T) {
	db := newForumDB(t)
	seedForumSettings(t, db)
	seedForumTask(t, db, "thread-1", "s-wfa")
	executor, fake := newExecutor(t, db)
	fake.respond = func(r *http.Request) (int, string) {
		return http.StatusBadRequest, `{"code":50035,"message":"Invalid Form Body"}`
	}

	payload, _ := json.Marshal(model.ForumPostMessagePayload{Intent: model.ForumIntentStatusWFA})
	row := enqueue(t, db, model.ForumOutbox{
		TaskID:    "task-1",
		Kind:      model.ForumOutboxPostMessage,
		DedupeKey: "post:2",
		Payload:   string(payload),
		State:     model.ForumOutboxPending,
		NotBefore: executor.Now(),
		CreatedAt: executor.Now(),
	})

	if _, err := executor.Drain(10); err != nil {
		t.Fatalf("Drain: %v", err)
	}
	got, err := loadOutbox(db, row.ID)
	if err != nil {
		t.Fatalf("load row: %v", err)
	}
	if got.State != model.ForumOutboxFailed {
		t.Errorf("state = %q, want failed", got.State)
	}
	if got.LastErrorClass != "invalid_request" {
		t.Errorf("error class = %q", got.LastErrorClass)
	}
}

func TestExecutorRecreatesThreadOnMissingDestination(t *testing.T) {
	db := newForumDB(t)
	seedForumSettings(t, db)
	seedForumTask(t, db, "thread-1", "s-wfa")
	executor, fake := newExecutor(t, db)
	fake.respond = func(r *http.Request) (int, string) {
		return http.StatusNotFound, `{"code":10003,"message":"Unknown Channel"}`
	}

	payload, _ := json.Marshal(model.ForumPostMessagePayload{Intent: model.ForumIntentStatusWFA})
	row := enqueue(t, db, model.ForumOutbox{
		TaskID:    "task-1",
		Kind:      model.ForumOutboxPostMessage,
		DedupeKey: "post:3",
		Payload:   string(payload),
		State:     model.ForumOutboxPending,
		NotBefore: executor.Now(),
		CreatedAt: executor.Now(),
	})

	if _, err := executor.Drain(10); err != nil {
		t.Fatalf("Drain: %v", err)
	}
	task, err := model.FindForumTaskWithError(db, "task-1")
	if err != nil {
		t.Fatalf("load task: %v", err)
	}
	if task.ThreadID != nil && *task.ThreadID != "" {
		t.Errorf("thread id = %v, want cleared so a new post is created", *task.ThreadID)
	}
	if task.ThreadGeneration != 1 {
		t.Errorf("thread generation = %d, want 1", task.ThreadGeneration)
	}
	got, err := loadOutbox(db, row.ID)
	if err != nil {
		t.Fatalf("load row: %v", err)
	}
	if got.State != model.ForumOutboxCancelled {
		t.Errorf("state = %q, want cancelled", got.State)
	}
}

func TestExecutorQueuesReplacementThreadWhenThreadIsLost(t *testing.T) {
	db := newForumDB(t)
	seedForumSettings(t, db)
	seedForumTask(t, db, "thread-1", "s-wfa")
	executor, fake := newExecutor(t, db)
	fake.respond = func(r *http.Request) (int, string) {
		return http.StatusNotFound, `{"code":10003,"message":"Unknown Channel"}`
	}

	payload, _ := json.Marshal(model.ForumPostMessagePayload{Intent: model.ForumIntentStatusWFA})
	row := enqueue(t, db, model.ForumOutbox{
		TaskID:    "task-1",
		Kind:      model.ForumOutboxPostMessage,
		DedupeKey: "post:replacement",
		Payload:   string(payload),
		State:     model.ForumOutboxPending,
		NotBefore: executor.Now(),
		CreatedAt: executor.Now(),
	})
	// The task already had a thread, so its create payload is spent; the
	// replacement must still carry a usable name and card.
	createPayload, _ := json.Marshal(model.ForumCreateThreadPayload{
		ForumID:        "forum-1",
		Name:           "Compositing sq010 sh002",
		Role:           model.ForumRoleWFA,
		ArchiveMinutes: model.ForumArchiveOtherMinutes,
		Card:           json.RawMessage(`{"embeds":[{"description":"card"}]}`),
	})
	enqueue(t, db, model.ForumOutbox{
		TaskID:    "task-1",
		Kind:      model.ForumOutboxCreateThread,
		DedupeKey: model.ForumCreateThreadDedupeKey("task-1", 0),
		Payload:   string(createPayload),
		State:     model.ForumOutboxDone,
		NotBefore: executor.Now(),
		CreatedAt: executor.Now(),
	})

	if _, err := executor.Drain(10); err != nil {
		t.Fatalf("Drain: %v", err)
	}
	var replacement model.ForumOutbox
	err := db.Where("task_id = ? AND kind = ? AND dedupe_key = ?", "task-1", model.ForumOutboxCreateThread, model.ForumCreateThreadDedupeKey("task-1", 1)).First(&replacement).Error
	if err != nil {
		t.Fatalf("no replacement create queued: %v", err)
	}
	if replacement.State != model.ForumOutboxFailed {
		t.Errorf("replacement state = %q, want failed once its own create was refused", replacement.State)
	}
	if replacement.DedupeKey != model.ForumCreateThreadDedupeKey("task-1", 1) {
		t.Errorf("dedupe key = %q, want the generation-1 create", replacement.DedupeKey)
	}
	var create model.ForumCreateThreadPayload
	if err := json.Unmarshal([]byte(replacement.Payload), &create); err != nil {
		t.Fatalf("decode replacement payload: %v", err)
	}
	if create.ForumID != "forum-1" || create.Name == "" || len(create.Card) == 0 {
		t.Errorf("replacement payload = %+v", create)
	}
	got, err := loadOutbox(db, row.ID)
	if err != nil {
		t.Fatalf("load row: %v", err)
	}
	if got.State != model.ForumOutboxCancelled {
		t.Errorf("lost post state = %q, want cancelled", got.State)
	}
}

func TestExecutorAdoptsExistingThreadBeforeRetryingCreate(t *testing.T) {
	db := newForumDB(t)
	seedForumSettings(t, db)
	seedForumTask(t, db, "", "s-wfa")
	executor, fake := newExecutor(t, db)
	fake.respond = func(r *http.Request) (int, string) {
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/threads/active"):
			return http.StatusOK, `{"threads":[{"id":"thread-9","name":"Compositing sq010 sh002","parent_id":"forum-1"}]}`
		case r.Method == http.MethodGet && r.URL.Path == "/channels/thread-9/messages/thread-9":
			// The first message carries this task's marker.
			return http.StatusOK, `{"id":"thread-9","embeds":[{"description":"card","footer":{"text":"kitsusync-task:task-1"}}]}`
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/threads"):
			return http.StatusOK, `{"id":"thread-2","parent_id":"forum-1"}`
		}
		return http.StatusNotFound, `{"code":10003,"message":"Unknown Channel"}`
	}

	payload, _ := json.Marshal(model.ForumCreateThreadPayload{
		ForumID:        "forum-1",
		Name:           "Compositing sq010 sh002",
		Role:           model.ForumRoleWFA,
		ArchiveMinutes: model.ForumArchiveOtherMinutes,
		Card:           json.RawMessage(`{"embeds":[{"description":"card"}]}`),
	})
	row := enqueue(t, db, model.ForumOutbox{
		TaskID:    "task-1",
		Kind:      model.ForumOutboxCreateThread,
		DedupeKey: model.ForumCreateThreadDedupeKey("task-1", 0),
		Payload:   string(payload),
		State:     model.ForumOutboxPending,
		NotBefore: executor.Now(),
		CreatedAt: executor.Now(),
	})
	if err := db.Model(&model.ForumOutbox{}).Where("id = ?", row.ID).Update("attempts", 1).Error; err != nil {
		t.Fatalf("mark attempted: %v", err)
	}

	if _, err := executor.Drain(10); err != nil {
		t.Fatalf("Drain: %v", err)
	}
	for _, request := range fake.snapshot() {
		if request.Method == http.MethodPost && strings.HasSuffix(request.Path, "/threads") {
			t.Fatalf("a retried create posted a second thread: %+v", request)
		}
	}
	task, err := model.FindForumTaskWithError(db, "task-1")
	if err != nil {
		t.Fatalf("load task: %v", err)
	}
	if task.ThreadID == nil || *task.ThreadID != "thread-9" {
		t.Errorf("thread id = %v, want the already-created thread", task.ThreadID)
	}
}

func TestExecutorRequeuesWithoutToken(t *testing.T) {
	db := newForumDB(t)
	seedForumSettings(t, db)
	seedForumTask(t, db, "thread-1", "s-wfa")
	executor, fake := newExecutor(t, db)
	executor.BotToken = func() string { return "" }

	payload, _ := json.Marshal(model.ForumPostMessagePayload{Intent: model.ForumIntentStatusWFA})
	row := enqueue(t, db, model.ForumOutbox{
		TaskID:    "task-1",
		Kind:      model.ForumOutboxPostMessage,
		DedupeKey: "post:4",
		Payload:   string(payload),
		State:     model.ForumOutboxPending,
		NotBefore: executor.Now(),
		CreatedAt: executor.Now(),
	})

	if _, err := executor.Drain(10); err != nil {
		t.Fatalf("Drain: %v", err)
	}
	if requests := fake.snapshot(); len(requests) != 0 {
		t.Fatalf("requests = %d, want none without a token", len(requests))
	}
	got, err := loadOutbox(db, row.ID)
	if err != nil {
		t.Fatalf("load row: %v", err)
	}
	if got.State != model.ForumOutboxPending {
		t.Errorf("state = %q", got.State)
	}
	if got.LastErrorClass != "missing_bot_token" {
		t.Errorf("error class = %q", got.LastErrorClass)
	}
}

func TestReconcileSendingRowsRequeuesClaimedRows(t *testing.T) {
	db := newForumDB(t)
	now := time.Date(2026, 11, 15, 9, 0, 0, 0, time.UTC)
	row := enqueue(t, db, model.ForumOutbox{
		TaskID:    "task-1",
		Kind:      model.ForumOutboxPostMessage,
		DedupeKey: "post:5",
		Payload:   `{"intent":"wfa"}`,
		State:     model.ForumOutboxPending,
		NotBefore: now,
		CreatedAt: now,
	})
	if _, err := model.ClaimNextForumOutboxRow(db, now); err != nil {
		t.Fatalf("claim: %v", err)
	}

	if err := ReconcileSendingRows(db); err != nil {
		t.Fatalf("ReconcileSendingRows: %v", err)
	}
	got, err := loadOutbox(db, row.ID)
	if err != nil {
		t.Fatalf("load row: %v", err)
	}
	if got.State != model.ForumOutboxPending {
		t.Errorf("state = %q, want pending", got.State)
	}
	if got.Note != "reconciled_after_restart" {
		t.Errorf("note = %q", got.Note)
	}
}

// The audit's P1: WFA → RETAKE → DONE inside the 3-minute mention window.
// Every leg coalesces into the row the window opened with, and the drain
// speaks the window's final state once: one message, DONE.
func TestExecutorSendsOnlyFinalSignalAfterConsecutiveTransitions(t *testing.T) {
	db := newForumDB(t)
	seedForumSettings(t, db)
	now := time.Date(2026, 11, 15, 9, 0, 0, 0, time.UTC)
	planner := testPlanner(db, now)
	seedPostedTask(t, db, &planner)

	planner.Now = now.Add(time.Minute)
	if _, err := planner.PlanTask(taskInput("s-retake", model.ForumRoleRetake), stubCard()); err != nil {
		t.Fatalf("retake: %v", err)
	}
	planner.Now = now.Add(100 * time.Second)
	if _, err := planner.PlanTask(taskInput("s-done", model.ForumRoleDone), stubCard()); err != nil {
		t.Fatalf("done: %v", err)
	}

	executor, fake := newExecutor(t, db)
	executor.Now = func() time.Time { return now.Add(6 * time.Minute) }
	if _, err := executor.Drain(10); err != nil {
		t.Fatalf("Drain: %v", err)
	}
	var posts []recordedRequest
	for _, request := range fake.snapshot() {
		if request.Method == http.MethodPost && strings.HasSuffix(request.Path, "/messages") {
			posts = append(posts, request)
		}
	}
	if len(posts) != 1 {
		t.Fatalf("messages posted = %d, want the window's final state only", len(posts))
	}
	description := ""
	if bodyEmbeds, ok := posts[0].Body["embeds"].([]any); ok && len(bodyEmbeds) == 1 {
		if bodyEmbed, ok := bodyEmbeds[0].(map[string]any); ok {
			description, _ = bodyEmbed["description"].(string)
		}
	}
	if !strings.Contains(description, "### ✅ DONE") || !strings.Contains(description, "完了しました。") {
		t.Errorf("description = %q, want the DONE signal of the window's last state", description)
	}
	for _, stale := range []string{"WFA", "RETAKE"} {
		if strings.Contains(description, stale) {
			t.Errorf("description = %q, want no %q from an intermediate state", description, stale)
		}
	}
}

// The audit's P2: a round trip inside the window returns the task to the
// status it already had, so the mention is cancelled. The flap warning
// that used to go out instead was abolished (owner ruling, 2026-11-24),
// so nothing is posted at all.
func TestExecutorRoundTripPostsNothingAndCancelsMention(t *testing.T) {
	db := newForumDB(t)
	seedForumSettings(t, db)
	now := time.Date(2026, 11, 15, 9, 0, 0, 0, time.UTC)
	planner := testPlanner(db, now)
	seedPostedTask(t, db, &planner)

	planner.Now = now.Add(time.Minute)
	if _, err := planner.PlanTask(taskInput("s-retake", model.ForumRoleRetake), stubCard()); err != nil {
		t.Fatalf("retake: %v", err)
	}
	planner.Now = now.Add(2 * time.Minute)
	if _, err := planner.PlanTask(taskInput("s-wfa", model.ForumRoleWFA), stubCard()); err != nil {
		t.Fatalf("wfa back: %v", err)
	}

	executor, fake := newExecutor(t, db)
	executor.Now = func() time.Time { return now.Add(6 * time.Minute) }
	if _, err := executor.Drain(10); err != nil {
		t.Fatalf("Drain: %v", err)
	}
	var posts []recordedRequest
	for _, request := range fake.snapshot() {
		if request.Method == http.MethodPost && strings.HasSuffix(request.Path, "/messages") {
			posts = append(posts, request)
		}
	}
	if len(posts) != 0 {
		t.Fatalf("messages posted = %d, want none: the mention is cancelled and no warning replaces it", len(posts))
	}
	var signal model.ForumOutbox
	if err := db.Where("kind = ? AND dedupe_key LIKE ?", model.ForumOutboxPostMessage, "msg:status:%").
		Order("id desc").First(&signal).Error; err != nil {
		t.Fatalf("load signal row: %v", err)
	}
	if signal.State != model.ForumOutboxCancelled || signal.Note != "round_trip" {
		t.Errorf("signal row = %q/%q, want cancelled/round_trip", signal.State, signal.Note)
	}
}

// A window whose task ends on a non-trigger status (WIP) has nothing left to
// announce: the coalesced signal is cancelled, not sent.
func TestExecutorCancelsSignalForNonTriggerFinalStatus(t *testing.T) {
	db := newForumDB(t)
	seedForumSettings(t, db)
	seedForumTask(t, db, "thread-1", "s-wip")
	executor, fake := newExecutor(t, db)
	encoded, err := json.Marshal(model.ForumPostMessagePayload{
		Intent:       model.ForumIntentStatusRetake,
		BaseStatusID: "s-wfa",
	})
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	row := enqueue(t, db, model.ForumOutbox{
		TaskID:      "task-1",
		Kind:        model.ForumOutboxPostMessage,
		DedupeKey:   model.ForumStatusCoalesceKey("task-1") + ":1",
		CoalesceKey: model.ForumStatusCoalesceKey("task-1"),
		Payload:     string(encoded),
		State:       model.ForumOutboxPending,
		NotBefore:   executor.Now(),
		CreatedAt:   executor.Now(),
	})
	if _, err := executor.Drain(10); err != nil {
		t.Fatalf("Drain: %v", err)
	}
	got, err := loadOutbox(db, row.ID)
	if err != nil {
		t.Fatalf("load row: %v", err)
	}
	if got.State != model.ForumOutboxCancelled || got.Note != "not_trigger" {
		t.Errorf("state/note = %q/%q, want cancelled/not_trigger", got.State, got.Note)
	}
	if requests := fake.snapshot(); len(requests) != 0 {
		t.Errorf("requests = %d, want no Discord call for a cancelled signal", len(requests))
	}
}

func TestExecutor_SyncThreadMissingPermissionDoesNotBlockMention(t *testing.T) {
	db := newForumDB(t)
	if err := db.AutoMigrate(&model.AuditLog{}); err != nil {
		t.Fatalf("migrate audit: %v", err)
	}
	seedForumSettings(t, db)
	seedForumTask(t, db, "thread-1", "s-retake")
	executor, fake := newExecutor(t, db)

	// slog の出力をキャプチャする
	var logBuf bytes.Buffer
	prevLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() {
		slog.SetDefault(prevLogger)
	})

	fake.respond = func(r *http.Request) (int, string) {
		switch {
		case r.Method == http.MethodGet:
			return http.StatusOK, `{"id":"thread-1","applied_tags":["tag-wfa"],"thread_metadata":{"archived":false,"auto_archive_duration":10080}}`
		case r.Method == http.MethodPatch:
			// 403 Forbidden (Missing Permissions)
			return http.StatusForbidden, `{"code":50013,"message":"Missing Permissions"}`
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/messages"):
			return http.StatusOK, `{"id":"msg-1","channel_id":"thread-1"}`
		}
		return http.StatusNotFound, `{}`
	}

	syncRow := enqueue(t, db, model.ForumOutbox{
		TaskID:      "task-1",
		Kind:        model.ForumOutboxSyncThread,
		DedupeKey:   model.ForumSyncThreadCoalesceKey("task-1") + ":1",
		CoalesceKey: model.ForumSyncThreadCoalesceKey("task-1"),
		Payload:     "{}",
		State:       model.ForumOutboxPending,
		NotBefore:   executor.Now(),
		CreatedAt:   executor.Now(),
	})
	signalRow := enqueue(t, db, model.ForumOutbox{
		TaskID:      "task-1",
		Kind:        model.ForumOutboxPostMessage,
		DedupeKey:   model.ForumPostMessageCoalesceKey(model.ForumIntentStatusRetake, "task-1") + ":1",
		CoalesceKey: model.ForumPostMessageCoalesceKey(model.ForumIntentStatusRetake, "task-1"),
		Payload:     `{"intent":"retake"}`,
		State:       model.ForumOutboxPending,
		NotBefore:   executor.Now(),
		CreatedAt:   executor.Now(),
	})

	// Drain: syncRow が 403 で即座に failed になり、同じタスクの後続の signalRow が直ちに送信される
	processed, err := executor.Drain(10)
	if err != nil {
		t.Fatalf("Drain: %v", err)
	}
	if processed != 2 {
		t.Fatalf("processed = %d, want 2 (sync_thread failed + post_message done)", processed)
	}

	syncGot, err := loadOutbox(db, syncRow.ID)
	if err != nil {
		t.Fatalf("load sync: %v", err)
	}
	if syncGot.State != model.ForumOutboxFailed {
		t.Errorf("syncRow state = %q, want failed", syncGot.State)
	}
	if syncGot.LastErrorClass != "missing_permission" {
		t.Errorf("syncRow last_error_class = %q, want missing_permission", syncGot.LastErrorClass)
	}
	if syncGot.Note != "Manage Threads required" {
		t.Errorf("syncRow note = %q, want 'Manage Threads required'", syncGot.Note)
	}

	signalGot, err := loadOutbox(db, signalRow.ID)
	if err != nil {
		t.Fatalf("load signal: %v", err)
	}
	if signalGot.State != model.ForumOutboxDone {
		t.Errorf("signalRow state = %q, want done", signalGot.State)
	}

	// Discord へのメッセージ送信リクエストが 1 回送信されたこと
	var messageCalls int
	for _, req := range fake.snapshot() {
		if req.Method == http.MethodPost && strings.HasSuffix(req.Path, "/messages") {
			messageCalls++
		}
	}
	if messageCalls != 1 {
		t.Errorf("messageCalls = %d, want 1", messageCalls)
	}

	// エラーログが記録されたこと
	logOutput := logBuf.String()
	if !strings.Contains(logOutput, "Forum thread sync lacks Discord permission") {
		t.Errorf("expected log message 'Forum thread sync lacks Discord permission', got: %s", logOutput)
	}
	if !strings.Contains(logOutput, "forum_missing_permission") {
		t.Errorf("expected log to contain error_class 'forum_missing_permission', got: %s", logOutput)
	}

	// 監査ログに失敗として記録されたこと
	var audit model.AuditLog
	if err := db.Where("task_id = ? AND success = ?", "task-1", false).First(&audit).Error; err != nil {
		t.Fatalf("failed to find audit log for failed sync: %v", err)
	}
	if !strings.Contains(audit.ErrorMessage, "missing_permission") {
		t.Errorf("audit error message = %q, want missing_permission", audit.ErrorMessage)
	}
}

func TestExecutor_RetryLaterLogsError(t *testing.T) {
	db := newForumDB(t)
	seedForumSettings(t, db)
	seedForumTask(t, db, "thread-1", "s-retake")
	executor, fake := newExecutor(t, db)

	var logBuf bytes.Buffer
	prevLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() {
		slog.SetDefault(prevLogger)
	})

	// 500 Discord Server Error を返す
	fake.respond = func(r *http.Request) (int, string) {
		switch {
		case r.Method == http.MethodGet:
			return http.StatusInternalServerError, `{"message":"Internal Server Error"}`
		}
		return http.StatusNotFound, `{}`
	}

	row := enqueue(t, db, model.ForumOutbox{
		TaskID:      "task-1",
		Kind:        model.ForumOutboxSyncThread,
		DedupeKey:   model.ForumSyncThreadCoalesceKey("task-1") + ":1",
		CoalesceKey: model.ForumSyncThreadCoalesceKey("task-1"),
		Payload:     "{}",
		State:       model.ForumOutboxPending,
		NotBefore:   executor.Now(),
		CreatedAt:   executor.Now(),
	})

	processed, err := executor.Drain(10)
	if err != nil {
		t.Fatalf("Drain: %v", err)
	}
	if processed != 1 {
		t.Fatalf("processed = %d, want 1", processed)
	}

	got, err := loadOutbox(db, row.ID)
	if err != nil {
		t.Fatalf("load row: %v", err)
	}
	if got.State != model.ForumOutboxPending {
		t.Errorf("state = %q, want pending", got.State)
	}

	logOutput := logBuf.String()
	if !strings.Contains(logOutput, "Forum outbox delivery retrying later") {
		t.Errorf("expected log 'Forum outbox delivery retrying later', got: %s", logOutput)
	}
	if !strings.Contains(logOutput, "discord_server_error") {
		t.Errorf("expected log to contain error_class 'discord_server_error', got: %s", logOutput)
	}
}

// TestExecutorPostsPublishRowWithoutRecipients: the AYON publish trace pings
// nobody by design, so an empty recipient set must not cancel the row (spec:
// メンションなしで投稿する).
func TestExecutorPostsPublishRowWithoutRecipients(t *testing.T) {
	db := newForumDB(t)
	seedForumSettings(t, db)
	seedForumTask(t, db, "thread-1", "s-wip")
	executor, fake := newExecutor(t, db)
	executor.Recipients = func(taskID string, payload model.ForumPostMessagePayload) ([]string, []string, error) {
		return nil, nil, nil
	}

	payload, _ := json.Marshal(model.ForumPostMessagePayload{Intent: model.ForumIntentPublish})
	row := enqueue(t, db, model.ForumOutbox{
		TaskID:    "task-1",
		Kind:      model.ForumOutboxPostMessage,
		DedupeKey: "post:publish",
		Payload:   string(payload),
		State:     model.ForumOutboxPending,
		NotBefore: executor.Now(),
		CreatedAt: executor.Now(),
	})

	if _, err := executor.Drain(10); err != nil {
		t.Fatalf("Drain: %v", err)
	}
	posts := 0
	for _, request := range fake.snapshot() {
		if request.Method == http.MethodPost && strings.HasSuffix(request.Path, "/messages") {
			posts++
			if content, _ := request.Body["content"].(string); content != "" {
				t.Errorf("publish content = %q, want no mention line", content)
			}
		}
	}
	if posts != 1 {
		t.Fatalf("messages posted = %d, want the publish trace", posts)
	}
	got, err := loadOutbox(db, row.ID)
	if err != nil {
		t.Fatalf("load row: %v", err)
	}
	if got.State != model.ForumOutboxDone {
		t.Errorf("state = %q, want done", got.State)
	}
}

// TestExecutorOldPayloadFallsBackToLegacyTitle: rows queued before the payload
// carried display fields must still render the card with the legacy
// space-joined thread title.
func TestExecutorOldPayloadFallsBackToLegacyTitle(t *testing.T) {
	db := newForumDB(t)
	seedForumSettings(t, db)
	seedForumTask(t, db, "thread-1", "s-wfa")
	executor, fake := newExecutor(t, db)

	payload, _ := json.Marshal(model.ForumPostMessagePayload{Intent: model.ForumIntentStatusWFA})
	enqueue(t, db, model.ForumOutbox{
		TaskID:    "task-1",
		Kind:      model.ForumOutboxPostMessage,
		DedupeKey: "post:legacy",
		Payload:   string(payload),
		State:     model.ForumOutboxPending,
		NotBefore: executor.Now(),
		CreatedAt: executor.Now(),
	})

	if _, err := executor.Drain(10); err != nil {
		t.Fatalf("Drain: %v", err)
	}
	var description string
	for _, request := range fake.snapshot() {
		if request.Method == http.MethodPost && strings.HasSuffix(request.Path, "/messages") {
			if embeds, ok := request.Body["embeds"].([]any); ok && len(embeds) == 1 {
				if bodyEmbed, ok := embeds[0].(map[string]any); ok {
					description, _ = bodyEmbed["description"].(string)
				}
			}
		}
	}
	if !strings.Contains(description, "## Compositing sq010 sh002") {
		t.Errorf("embed description = %q, want the legacy task title as the heading", description)
	}
}
