package forum

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"app/src/model"
)

func handoffEventFixture() model.HandoffEvent {
	return model.HandoffEvent{
		CommentID:          "comment-1",
		ProductionID:       "prod-1",
		SourceTaskID:       "task-lay-1",
		SourceTaskTypeName: "Layout",
		SourceAuthorName:   "Layout Artist",
		EntityName:         "sh002",
		ProductName:        "camera",
		ProductVersion:     "v003",
		NotifyTaskID:       "task-1",
		NotifyTaskTypeName: "Compositing",
	}
}

// A receiving task without a post gets one opened for the delivery, and the
// signal is queued behind the creation.
func TestPlanHandoffOpensThreadForTaskWithoutPost(t *testing.T) {
	db := newForumDB(t)
	now := time.Date(2026, 11, 15, 9, 0, 0, 0, time.UTC)
	planner := testPlanner(db, now)
	seedForumTask(t, db, "", "s-wip")

	queued, err := planner.PlanHandoff(taskInput("s-wip", model.ForumRoleWIP, "person-1"), stubCard(), handoffEventFixture(), []string{"person-1"}, json.RawMessage(`[]`))
	if err != nil || !queued {
		t.Fatalf("queued=%v err=%v", queued, err)
	}
	rows := outboxRows(t, db)
	if len(rows) != 2 || rows[0].Kind != model.ForumOutboxCreateThread || rows[1].Kind != model.ForumOutboxPostMessage {
		t.Fatalf("rows = %+v", rows)
	}
	if rows[1].DedupeKey != "handoff:comment-1" {
		t.Fatalf("dedupe = %q", rows[1].DedupeKey)
	}
	var payload model.ForumPostMessagePayload
	if err := json.Unmarshal([]byte(rows[1].Payload), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Intent != model.ForumIntentHandoff || payload.HandoffProductName != "camera" || payload.HandoffProductVersion != "v003" ||
		payload.HandoffSourceTaskType != "Layout" || payload.HandoffSourceAuthor != "Layout Artist" ||
		len(payload.Mentions) != 1 || payload.Mentions[0] != "person-1" {
		t.Fatalf("payload = %+v", payload)
	}
}

// A task that already has a post only gains the signal message.
func TestPlanHandoffUsesExistingPost(t *testing.T) {
	db := newForumDB(t)
	now := time.Date(2026, 11, 15, 9, 0, 0, 0, time.UTC)
	planner := testPlanner(db, now)
	seedForumTask(t, db, "thread-1", "s-wip")

	queued, err := planner.PlanHandoff(taskInput("s-wip", model.ForumRoleWIP), stubCard(), handoffEventFixture(), nil, nil)
	if err != nil || !queued {
		t.Fatalf("queued=%v err=%v", queued, err)
	}
	rows := outboxRows(t, db)
	if len(rows) != 1 || rows[0].Kind != model.ForumOutboxPostMessage {
		t.Fatalf("rows = %+v", rows)
	}
}

// A task the ledger has not recorded yet is skipped, so the caller leaves
// the event pending instead of losing it.
func TestPlanHandoffSkipsUnrecordedTask(t *testing.T) {
	db := newForumDB(t)
	now := time.Date(2026, 11, 15, 9, 0, 0, 0, time.UTC)
	planner := testPlanner(db, now)

	queued, err := planner.PlanHandoff(taskInput("s-wip", model.ForumRoleWIP), stubCard(), handoffEventFixture(), nil, nil)
	if err != nil || queued {
		t.Fatalf("queued=%v err=%v", queued, err)
	}
	if rows := outboxRows(t, db); len(rows) != 0 {
		t.Fatalf("rows = %+v", rows)
	}
}

// The executor posts the handoff signal into the thread with its mentions
// and the pre-built reply buttons attached.
func TestExecutorPostsHandoffSignalWithButtons(t *testing.T) {
	db := newForumDB(t)
	seedForumSettings(t, db)
	seedForumTask(t, db, "thread-1", "s-wip")
	components := `[{"type":1,"components":[{"type":2,"style":3,"label":"OK","custom_id":"handoff:ok:1","disabled":true}]}]`
	payload, err := json.Marshal(model.ForumPostMessagePayload{
		Intent:                model.ForumIntentHandoff,
		Mentions:              []string{"person-1"},
		EntityType:            "Shot",
		ParentName:            "sq010",
		EntityName:            "sh002",
		TaskType:              "Compositing",
		HandoffProductName:    "camera",
		HandoffProductVersion: "v003",
		HandoffSourceTaskType: "Layout",
		HandoffSourceAuthor:   "Layout Artist",
		Components:            json.RawMessage(components),
	})
	if err != nil {
		t.Fatal(err)
	}
	enqueue(t, db, model.ForumOutbox{
		TaskID:    "task-1",
		Kind:      model.ForumOutboxPostMessage,
		DedupeKey: "handoff:comment-1",
		Payload:   string(payload),
		State:     model.ForumOutboxPending,
	})
	executor, fake := newExecutor(t, db)
	if _, err := executor.Drain(10); err != nil {
		t.Fatalf("drain: %v", err)
	}
	var posted map[string]any
	for _, req := range fake.snapshot() {
		if req.Method == "POST" && strings.HasSuffix(req.Path, "/messages") {
			posted = req.Body
		}
	}
	if posted == nil {
		t.Fatal("no message posted")
	}
	if content, _ := posted["content"].(string); !strings.Contains(content, "<@111111111111111111>") {
		t.Fatalf("content = %v", posted["content"])
	}
	embeds, _ := posted["embeds"].([]any)
	if len(embeds) != 1 {
		t.Fatalf("embeds = %v", posted["embeds"])
	}
	embed, _ := embeds[0].(map[string]any)
	if desc, _ := embed["description"].(string); !strings.Contains(desc, "素材の受け渡し") || !strings.Contains(desc, "camera") {
		t.Fatalf("description = %v", embed["description"])
	}
	rows, _ := posted["components"].([]any)
	if len(rows) != 1 {
		t.Fatalf("components = %v", posted["components"])
	}
}

// Handoff recipients: the dispatcher's pinned people win; without a pinned
// set the receiving task's current assignees are mentioned.
func TestRecipientsHandoffIntent(t *testing.T) {
	db := newForumDB(t)
	seedRecipientTask(t, db, "person-1", "person-2")
	recipients := commentRecipients(db)

	users, _, err := recipients.ForTask("task-1", model.ForumPostMessagePayload{
		Intent:   model.ForumIntentHandoff,
		Mentions: []string{"person-9"},
	})
	if err != nil || len(users) != 1 || users[0] != "d-person-9" {
		t.Fatalf("pinned: users=%v err=%v", users, err)
	}
	users, _, err = recipients.ForTask("task-1", model.ForumPostMessagePayload{Intent: model.ForumIntentHandoff})
	if err != nil || len(users) != 2 {
		t.Fatalf("assignees: users=%v err=%v", users, err)
	}
}

// N5: PlanHandoff waits ForumMentionWindow (30s), and if the source task is no
// longer in a done-nature status at send time, the executor cancels the
// queued handoff (and marks the handoff event cancelled).
func TestPlanHandoffWaitsWindowAndCancelsOnSourceRevert(t *testing.T) {
	db := newForumDB(t)
	if err := db.AutoMigrate(&model.HandoffEvent{}); err != nil {
		t.Fatalf("migrate handoff_events: %v", err)
	}
	seedForumSettings(t, db)
	now := time.Date(2026, 11, 15, 9, 0, 0, 0, time.UTC)
	planner := testPlanner(db, now)

	// Seed receiving task (task-1) and source task (task-lay-1, initially DONE).
	seedForumTask(t, db, "thread-1", "s-wip")
	srcThread := "thread-src"
	if err := db.Create(&model.ForumTask{
		TaskID:      "task-lay-1",
		ProjectID:   "prod-1",
		TaskTypeID:  "tt-comp",
		EntityID:    "entity-1",
		EntityKind:  model.ForumEntityKindShot,
		Title:       "Layout sq010 sh002",
		StatusID:    "s-done",
		StatusSince: now,
		ForumID:     "forum-1",
		ThreadID:    &srcThread,
		FirstSeenAt: now,
		LastSeenAt:  now,
	}).Error; err != nil {
		t.Fatalf("seed source task: %v", err)
	}
	event := handoffEventFixture()
	event.State = model.HandoffEventNotified
	if err := db.Create(&event).Error; err != nil {
		t.Fatalf("seed handoff event: %v", err)
	}

	queued, err := planner.PlanHandoff(taskInput("s-wip", model.ForumRoleWIP, "person-1"), stubCard(), event, []string{"person-1"}, json.RawMessage(`[]`))
	if err != nil || !queued {
		t.Fatalf("queued=%v err=%v", queued, err)
	}
	rows := outboxRows(t, db)
	if len(rows) != 1 {
		t.Fatalf("rows = %+v, want 1", rows)
	}
	if !rows[0].NotBefore.Equal(now.Add(model.ForumMentionWindow)) {
		t.Fatalf("NotBefore = %v, want %v", rows[0].NotBefore, now.Add(model.ForumMentionWindow))
	}

	// At t=0, executor must not deliver the handoff yet.
	executor, fake := newExecutor(t, db)
	executor.Now = func() time.Time { return now }
	if _, err := executor.Drain(10); err != nil {
		t.Fatalf("drain at t=0: %v", err)
	}
	if reqs := fake.snapshot(); len(reqs) != 0 {
		t.Fatalf("requests at t=0 = %d, want 0", len(reqs))
	}

	// Source task is reverted from DONE to WIP before the 30s window closes.
	if err := db.Model(&model.ForumTask{}).Where("task_id = ?", "task-lay-1").Update("status_id", "s-wip").Error; err != nil {
		t.Fatalf("revert source task: %v", err)
	}

	// At t=30s, executor cancels the handoff instead of delivering it.
	executor.Now = func() time.Time { return now.Add(model.ForumMentionWindow) }
	if _, err := executor.Drain(10); err != nil {
		t.Fatalf("drain at t=30s: %v", err)
	}
	if reqs := fake.snapshot(); len(reqs) != 0 {
		t.Fatalf("requests after revert = %d, want 0", len(reqs))
	}
	got, err := loadOutbox(db, rows[0].ID)
	if err != nil {
		t.Fatalf("load outbox: %v", err)
	}
	if got.State != model.ForumOutboxCancelled || got.Note != "source_reverted" {
		t.Fatalf("outbox = (%q, %q), want (cancelled, source_reverted)", got.State, got.Note)
	}
	var gotEvent model.HandoffEvent
	if err := db.Where("comment_id = ?", event.CommentID).First(&gotEvent).Error; err != nil {
		t.Fatalf("load handoff event: %v", err)
	}
	if gotEvent.State != model.HandoffEventCancelled {
		t.Fatalf("handoff event state = %q, want cancelled", gotEvent.State)
	}
}

func seedHandoffSourceTask(t *testing.T, db *gorm.DB, statusID string, now time.Time) {
	t.Helper()
	srcThread := "thread-src"
	if err := db.Create(&model.ForumTask{
		TaskID:      "task-lay-1",
		ProjectID:   "prod-1",
		TaskTypeID:  "tt-comp",
		EntityID:    "entity-1",
		EntityKind:  model.ForumEntityKindShot,
		Title:       "Layout sq010 sh002",
		StatusID:    statusID,
		StatusSince: now,
		ForumID:     "forum-1",
		ThreadID:    &srcThread,
		FirstSeenAt: now,
		LastSeenAt:  now,
	}).Error; err != nil {
		t.Fatalf("seed source task: %v", err)
	}
}

// X2: cancelling an undone handoff must be scoped to its episode so an earlier
// still-unanswered episode is not cancelled.
func TestPlanHandoffCancelScopedToEpisode(t *testing.T) {
	db := newForumDB(t)
	if err := db.AutoMigrate(&model.HandoffEvent{}); err != nil {
		t.Fatalf("migrate handoff_events: %v", err)
	}
	seedForumSettings(t, db)
	now := time.Date(2026, 11, 15, 9, 0, 0, 0, time.UTC)
	planner := testPlanner(db, now)

	seedForumTask(t, db, "thread-1", "s-wip")
	seedHandoffSourceTask(t, db, "s-wip", now)

	ep1 := handoffEventFixture()
	ep1.CommentID = "episode:ep-1:task-1"
	ep1.EpisodeKey = "ep-1"
	ep1.State = model.HandoffEventNotified
	if err := db.Create(&ep1).Error; err != nil {
		t.Fatalf("seed ep1: %v", err)
	}
	ep2 := handoffEventFixture()
	ep2.CommentID = "episode:ep-2:task-1"
	ep2.EpisodeKey = "ep-2"
	ep2.State = model.HandoffEventPending
	if err := db.Create(&ep2).Error; err != nil {
		t.Fatalf("seed ep2: %v", err)
	}

	queued, err := planner.PlanHandoff(taskInput("s-wip", model.ForumRoleWIP, "person-1"), stubCard(), ep2, []string{"person-1"}, json.RawMessage(`[]`))
	if err != nil || !queued {
		t.Fatalf("queued=%v err=%v", queued, err)
	}

	executor, _ := newExecutor(t, db)
	executor.Now = func() time.Time { return now.Add(model.ForumMentionWindow) }
	if _, err := executor.Drain(10); err != nil {
		t.Fatalf("drain: %v", err)
	}

	var got1, got2 model.HandoffEvent
	if err := db.Where("comment_id = ?", ep1.CommentID).First(&got1).Error; err != nil {
		t.Fatalf("load ep1: %v", err)
	}
	if err := db.Where("comment_id = ?", ep2.CommentID).First(&got2).Error; err != nil {
		t.Fatalf("load ep2: %v", err)
	}
	if got1.State != model.HandoffEventNotified {
		t.Errorf("ep1 state = %q, want notified (must not be cancelled by ep2)", got1.State)
	}
	if got2.State != model.HandoffEventCancelled {
		t.Errorf("ep2 state = %q, want cancelled", got2.State)
	}
}

// X3: a handoff whose source stays Done fires after the 30s window.
func TestPlanHandoffFiresAfterWindowWhenSourceStaysDone(t *testing.T) {
	db := newForumDB(t)
	if err := db.AutoMigrate(&model.HandoffEvent{}); err != nil {
		t.Fatalf("migrate handoff_events: %v", err)
	}
	seedForumSettings(t, db)
	now := time.Date(2026, 11, 15, 9, 0, 0, 0, time.UTC)
	planner := testPlanner(db, now)

	seedForumTask(t, db, "thread-1", "s-wip")
	seedHandoffSourceTask(t, db, "s-done", now)

	event := handoffEventFixture()
	event.EpisodeKey = "ep-1"
	queued, err := planner.PlanHandoff(taskInput("s-wip", model.ForumRoleWIP, "person-1"), stubCard(), event, []string{"person-1"}, json.RawMessage(`[]`))
	if err != nil || !queued {
		t.Fatalf("queued=%v err=%v", queued, err)
	}

	executor, fake := newExecutor(t, db)
	executor.Now = func() time.Time { return now.Add(model.ForumMentionWindow) }
	if _, err := executor.Drain(10); err != nil {
		t.Fatalf("drain: %v", err)
	}
	rows := outboxRows(t, db)
	if len(rows) != 1 || rows[0].State != model.ForumOutboxDone {
		t.Fatalf("outbox = %+v, want 1 done row", rows)
	}
	var posts int
	for _, req := range fake.snapshot() {
		if req.Method == "POST" && strings.HasSuffix(req.Path, "/messages") {
			posts++
		}
	}
	if posts != 1 {
		t.Fatalf("discord posts = %d, want 1", posts)
	}
}

// X3: a legacy handoff payload without HandoffSourceTaskID still sends normally.
func TestExecutorHandoffLegacyPayloadWithoutSourceTaskIDSends(t *testing.T) {
	db := newForumDB(t)
	seedForumSettings(t, db)
	seedForumTask(t, db, "thread-1", "s-wip")
	executor, fake := newExecutor(t, db)
	now := executor.Now()

	payload, _ := json.Marshal(model.ForumPostMessagePayload{
		Intent:                model.ForumIntentHandoff,
		WindowOpenedAt:        now,
		Mentions:              []string{"person-1"},
		HandoffProductName:    "camera",
		HandoffProductVersion: "v003",
		HandoffSourceTaskType: "Layout",
		HandoffSourceAuthor:   "Layout Artist",
	})
	row := enqueue(t, db, model.ForumOutbox{
		TaskID:    "task-1",
		Kind:      model.ForumOutboxPostMessage,
		DedupeKey: "handoff:legacy-1",
		Payload:   string(payload),
		State:     model.ForumOutboxPending,
		NotBefore: now.Add(model.ForumMentionWindow),
		CreatedAt: now,
	})

	executor.Now = func() time.Time { return now.Add(model.ForumMentionWindow) }
	if _, err := executor.Drain(10); err != nil {
		t.Fatalf("drain: %v", err)
	}
	got, err := loadOutbox(db, row.ID)
	if err != nil {
		t.Fatalf("load outbox: %v", err)
	}
	if got.State != model.ForumOutboxDone {
		t.Fatalf("outbox state = %q (note=%q), want done", got.State, got.Note)
	}
	var posts int
	for _, req := range fake.snapshot() {
		if req.Method == "POST" && strings.HasSuffix(req.Path, "/messages") {
			posts++
		}
	}
	if posts != 1 {
		t.Fatalf("discord posts = %d, want 1", posts)
	}
}
