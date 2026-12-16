package forum

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"app/src/api/discord"
	"app/src/model"
)

func enqueueCreateThreadRow(t *testing.T, executor Executor, attempts int) model.ForumOutbox {
	t.Helper()
	payload, _ := json.Marshal(model.ForumCreateThreadPayload{
		ForumID:        "forum-1",
		Name:           "Compositing sq010 sh002",
		Role:           model.ForumRoleWFA,
		ArchiveMinutes: model.ForumArchiveOtherMinutes,
		Card:           json.RawMessage(`{"embeds":[{"description":"card"}]}`),
	})
	row := enqueue(t, executor.DB, model.ForumOutbox{
		TaskID:    "task-1",
		Kind:      model.ForumOutboxCreateThread,
		DedupeKey: model.ForumCreateThreadDedupeKey("task-1", 0),
		Payload:   string(payload),
		State:     model.ForumOutboxPending,
		NotBefore: executor.Now(),
		CreatedAt: executor.Now(),
	})
	if attempts > 0 {
		if err := executor.DB.Model(&model.ForumOutbox{}).Where("id = ?", row.ID).Update("attempts", attempts).Error; err != nil {
			t.Fatalf("mark attempted: %v", err)
		}
	}
	return row
}

func firstEmbedFooter(t *testing.T, body map[string]any) string {
	t.Helper()
	embeds, _ := body["embeds"].([]any)
	if len(embeds) == 0 {
		t.Fatalf("no embeds in %+v", body)
	}
	embed, _ := embeds[0].(map[string]any)
	footer, _ := embed["footer"].(map[string]any)
	text, _ := footer["text"].(string)
	return text
}

// assertNoVisibleMarker checks the posted message as a Discord user would see
// it: the marker text must not appear in any part of the payload.
func assertNoVisibleMarker(t *testing.T, body map[string]any, visible string) {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("marshal body: %v", err)
	}
	if strings.Contains(string(raw), visible) {
		t.Fatalf("the posted message shows %q: %s", visible, raw)
	}
}

// The thread's first message carries its task's marker, so a later retry can
// recognise the thread as its own; the marker is not shown.
func TestExecutorStampsTheTaskMarkerOnTheFirstMessage(t *testing.T) {
	db := newForumDB(t)
	seedForumSettings(t, db)
	seedForumTask(t, db, "", "s-wfa")
	executor, fake := newExecutor(t, db)
	enqueueCreateThreadRow(t, executor, 0)

	if _, err := executor.Drain(10); err != nil {
		t.Fatalf("Drain: %v", err)
	}
	for _, request := range fake.snapshot() {
		if request.Method == http.MethodPost && request.Path == "/channels/forum-1/threads" {
			message, _ := request.Body["message"].(map[string]any)
			assertNoVisibleMarker(t, message, "kitsusync-task:")
			footer := firstEmbedFooter(t, message)
			stamped := discord.ForumMessage{Embeds: []discord.Embed{{Footer: discord.EmbedFooter{Text: footer}}}}
			if !discord.ForumMessageHasMarker(stamped, "kitsusync-task:task-1") {
				t.Fatalf("first message footer = %q, want the hidden task marker", footer)
			}
			return
		}
	}
	t.Fatal("no thread create request recorded")
}

// A same-named thread whose first message belongs to another task (titles are
// truncated, so names can collide) is not adopted: the create goes ahead.
func TestExecutorDoesNotAdoptASameNamedThreadOfAnotherTask(t *testing.T) {
	db := newForumDB(t)
	seedForumSettings(t, db)
	seedForumTask(t, db, "", "s-wfa")
	executor, fake := newExecutor(t, db)
	fake.respond = func(r *http.Request) (int, string) {
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/threads/active"):
			return http.StatusOK, `{"threads":[{"id":"thread-9","name":"Compositing sq010 sh002","parent_id":"forum-1"}]}`
		case r.Method == http.MethodGet && r.URL.Path == "/channels/thread-9/messages/thread-9":
			return http.StatusOK, `{"id":"thread-9","embeds":[{"description":"card","footer":{"text":"kitsusync-task:task-other"}}]}`
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/threads/archived/"):
			return http.StatusOK, `{"threads":[]}`
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/threads"):
			return http.StatusOK, `{"id":"thread-2","parent_id":"forum-1"}`
		}
		return http.StatusNotFound, `{"code":10003,"message":"Unknown Channel"}`
	}
	enqueueCreateThreadRow(t, executor, 1)

	if _, err := executor.Drain(10); err != nil {
		t.Fatalf("Drain: %v", err)
	}
	task, err := model.FindForumTaskWithError(db, "task-1")
	if err != nil {
		t.Fatalf("load task: %v", err)
	}
	if task.ThreadID == nil || *task.ThreadID != "thread-2" {
		t.Fatalf("thread id = %v, want the newly created thread, not the other task's", task.ThreadID)
	}
}

// A name match whose first message cannot be read is not adopted either.
func TestExecutorDoesNotAdoptAThreadWithAnUnreadableFirstMessage(t *testing.T) {
	db := newForumDB(t)
	seedForumSettings(t, db)
	seedForumTask(t, db, "", "s-wfa")
	executor, fake := newExecutor(t, db)
	fake.respond = func(r *http.Request) (int, string) {
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/threads/active"):
			return http.StatusOK, `{"threads":[{"id":"thread-9","name":"Compositing sq010 sh002","parent_id":"forum-1"}]}`
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/threads/archived/"):
			return http.StatusOK, `{"threads":[]}`
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/threads"):
			return http.StatusOK, `{"id":"thread-2","parent_id":"forum-1"}`
		}
		return http.StatusNotFound, `{"code":10008,"message":"Unknown Message"}`
	}
	enqueueCreateThreadRow(t, executor, 1)

	if _, err := executor.Drain(10); err != nil {
		t.Fatalf("Drain: %v", err)
	}
	task, err := model.FindForumTaskWithError(db, "task-1")
	if err != nil {
		t.Fatalf("load task: %v", err)
	}
	if task.ThreadID == nil || *task.ThreadID != "thread-2" {
		t.Fatalf("thread id = %v, want the newly created thread", task.ThreadID)
	}
}

func enqueueSignalRow(t *testing.T, executor Executor, attempts int) model.ForumOutbox {
	t.Helper()
	payload, _ := json.Marshal(model.ForumPostMessagePayload{Intent: model.ForumIntentStatusWFA})
	row := enqueue(t, executor.DB, model.ForumOutbox{
		TaskID:    "task-1",
		Kind:      model.ForumOutboxPostMessage,
		DedupeKey: "post:resend",
		Payload:   string(payload),
		State:     model.ForumOutboxPending,
		NotBefore: executor.Now(),
		CreatedAt: executor.Now(),
	})
	if attempts > 0 {
		if err := executor.DB.Model(&model.ForumOutbox{}).Where("id = ?", row.ID).Update("attempts", attempts).Error; err != nil {
			t.Fatalf("mark attempted: %v", err)
		}
	}
	return row
}

func postsTo(fake *fakeDiscord, path string) []recordedRequest {
	var posts []recordedRequest
	for _, request := range fake.snapshot() {
		if request.Method == http.MethodPost && request.Path == path {
			posts = append(posts, request)
		}
	}
	return posts
}

// A resend whose earlier attempt had in fact landed (the thread already holds
// a message with this row's marker) posts nothing and finishes the row.
func TestExecutorSkipsAResendWhenTheThreadAlreadyHoldsTheMessage(t *testing.T) {
	db := newForumDB(t)
	seedForumSettings(t, db)
	seedForumTask(t, db, "thread-1", "s-wfa")
	executor, fake := newExecutor(t, db)
	row := enqueueSignalRow(t, executor, 1)
	posted, err := json.Marshal(discord.StampForumMarker([]discord.Embed{{Description: "x"}}, discord.ForumSendMarker(row.ID)))
	if err != nil {
		t.Fatalf("marshal posted message: %v", err)
	}
	fake.respond = func(r *http.Request) (int, string) {
		if r.Method == http.MethodGet && r.URL.Path == "/channels/thread-1/messages" {
			// msg-77 is the message the earlier attempt posted, read back from
			// Discord exactly as it was sent.
			return http.StatusOK, fmt.Sprintf(`[{"id":"msg-other","embeds":[{"description":"x","footer":{"text":"kitsusync-send:%d"}}]},{"id":"msg-77","embeds":%s}]`, row.ID+1000, posted)
		}
		return http.StatusOK, `{"id":"msg-new","channel_id":"thread-1"}`
	}

	if _, err := executor.Drain(10); err != nil {
		t.Fatalf("Drain: %v", err)
	}
	if posts := postsTo(fake, "/channels/thread-1/messages"); len(posts) != 0 {
		t.Fatalf("a resend duplicated an already-posted message: %+v", posts)
	}
	got, err := loadOutbox(db, row.ID)
	if err != nil {
		t.Fatalf("load row: %v", err)
	}
	if got.State != model.ForumOutboxDone {
		t.Fatalf("row state = %q, want done", got.State)
	}
}

// A thread written by a build that still showed the marker keeps deduping: the
// row already landed before the upgrade, so the resend posts nothing.
func TestExecutorSkipsAResendWhenTheThreadHoldsAnOldVisibleMarker(t *testing.T) {
	db := newForumDB(t)
	seedForumSettings(t, db)
	seedForumTask(t, db, "thread-1", "s-wfa")
	executor, fake := newExecutor(t, db)
	row := enqueueSignalRow(t, executor, 1)
	oldFooter := "ステータス：wfa · " + discord.ForumSendMarker(row.ID)
	fake.respond = func(r *http.Request) (int, string) {
		if r.Method == http.MethodGet && r.URL.Path == "/channels/thread-1/messages" {
			return http.StatusOK, fmt.Sprintf(`[{"id":"msg-77","embeds":[{"description":"x","footer":{"text":%q}}]}]`, oldFooter)
		}
		return http.StatusOK, `{"id":"msg-new","channel_id":"thread-1"}`
	}

	if _, err := executor.Drain(10); err != nil {
		t.Fatalf("Drain: %v", err)
	}
	if posts := postsTo(fake, "/channels/thread-1/messages"); len(posts) != 0 {
		t.Fatalf("a resend duplicated a message posted by the old build: %+v", posts)
	}
	got, err := loadOutbox(db, row.ID)
	if err != nil {
		t.Fatalf("load row: %v", err)
	}
	if got.State != model.ForumOutboxDone {
		t.Fatalf("row state = %q, want done", got.State)
	}
}

// Without a matching marker the resend goes ahead, stamped with its marker.
func TestExecutorResendsWhenNoMarkerIsInTheThread(t *testing.T) {
	db := newForumDB(t)
	seedForumSettings(t, db)
	seedForumTask(t, db, "thread-1", "s-wfa")
	executor, fake := newExecutor(t, db)
	row := enqueueSignalRow(t, executor, 1)
	fake.respond = func(r *http.Request) (int, string) {
		if r.Method == http.MethodGet && r.URL.Path == "/channels/thread-1/messages" {
			return http.StatusOK, `[{"id":"msg-other","embeds":[{"description":"x","footer":{"text":"kitsusync-send:999999"}}]}]`
		}
		return http.StatusOK, `{"id":"msg-new","channel_id":"thread-1"}`
	}

	if _, err := executor.Drain(10); err != nil {
		t.Fatalf("Drain: %v", err)
	}
	posts := postsTo(fake, "/channels/thread-1/messages")
	if len(posts) != 1 {
		t.Fatalf("posts = %d, want 1", len(posts))
	}
	footer := firstEmbedFooter(t, posts[0].Body)
	assertNoVisibleMarker(t, posts[0].Body, "kitsusync-send:")
	stamped := discord.ForumMessage{Embeds: []discord.Embed{{Footer: discord.EmbedFooter{Text: footer}}}}
	if !discord.ForumMessageHasMarker(stamped, discord.ForumSendMarker(row.ID)) {
		t.Fatalf("footer = %q, want the hidden send marker", footer)
	}
}

// The first send of a row does not look through the thread: the nonce covers it.
func TestExecutorFirstSendDoesNotListTheThread(t *testing.T) {
	db := newForumDB(t)
	seedForumSettings(t, db)
	seedForumTask(t, db, "thread-1", "s-wfa")
	executor, fake := newExecutor(t, db)
	enqueueSignalRow(t, executor, 0)

	if _, err := executor.Drain(10); err != nil {
		t.Fatalf("Drain: %v", err)
	}
	for _, request := range fake.snapshot() {
		if request.Method == http.MethodGet {
			t.Fatalf("unexpected read on the first send: %+v", request)
		}
	}
	if posts := postsTo(fake, "/channels/thread-1/messages"); len(posts) != 1 {
		t.Fatalf("posts = %d, want 1", len(posts))
	}
}

// A retried create adopts a thread whose first message carries the hidden task
// marker, read back from Discord as the create request carried it.
func TestExecutorAdoptsAnExistingThreadByItsHiddenMarker(t *testing.T) {
	db := newForumDB(t)
	seedForumSettings(t, db)
	seedForumTask(t, db, "", "s-wfa")
	executor, fake := newExecutor(t, db)
	starter, err := json.Marshal(struct {
		ID     string          `json:"id"`
		Embeds []discord.Embed `json:"embeds"`
	}{ID: "thread-9", Embeds: discord.StampForumMarker([]discord.Embed{{Description: "card"}}, discord.ForumTaskMarker("task-1"))})
	if err != nil {
		t.Fatalf("marshal starter message: %v", err)
	}
	fake.respond = func(r *http.Request) (int, string) {
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/threads/active"):
			return http.StatusOK, `{"threads":[{"id":"thread-9","name":"Compositing sq010 sh002","parent_id":"forum-1"}]}`
		case r.Method == http.MethodGet && r.URL.Path == "/channels/thread-9/messages/thread-9":
			return http.StatusOK, string(starter)
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/threads/archived/"):
			return http.StatusOK, `{"threads":[]}`
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/threads"):
			return http.StatusOK, `{"id":"thread-2","parent_id":"forum-1"}`
		}
		return http.StatusNotFound, `{"code":10003,"message":"Unknown Channel"}`
	}
	enqueueCreateThreadRow(t, executor, 1)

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
		t.Fatalf("thread id = %v, want the already-created thread", task.ThreadID)
	}
}

func TestForumMessageHasMarkerMatchesExactly(t *testing.T) {
	message := func(footer string) discord.ForumMessage {
		return discord.ForumMessage{Embeds: []discord.Embed{{Footer: discord.EmbedFooter{Text: footer}}}}
	}
	if !discord.ForumMessageHasMarker(message("kitsusync-send:12"), "kitsusync-send:12") {
		t.Fatal("exact marker not found")
	}
	if discord.ForumMessageHasMarker(message("kitsusync-send:123"), "kitsusync-send:12") {
		t.Fatal("marker of row 123 matched row 12")
	}
	stamped := discord.StampForumMarker([]discord.Embed{{Footer: discord.EmbedFooter{Text: "note"}}}, "kitsusync-task:t1")
	if !discord.ForumMessageHasMarker(discord.ForumMessage{Embeds: stamped}, "kitsusync-task:t1") {
		t.Fatalf("marker lost next to an existing footer: %+v", stamped)
	}
	if discord.ForumMessageHasMarker(discord.ForumMessage{}, "kitsusync-task:t1") {
		t.Fatal("empty message matched")
	}
}
