package forum

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"app/src/api/kitsu"
	"app/src/model"
)

func newForumDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file::memory:?cache=shared&_busy_timeout=5000"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(
		&model.ForumBaseline{}, &model.ForumTask{}, &model.ForumTransition{}, &model.ForumOutbox{},
		&model.ForumFlapState{}, &model.ForumDMChannel{},
		&model.ProductionForumConfig{}, &model.ProductionForumRoute{},
		&model.ProductionForumStatusRole{}, &model.ProductionForumTag{},
		&model.StudioStatusPolicy{}, &model.NotificationDecision{}, &model.Project{}, &model.UserMap{},
	); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	t.Cleanup(func() {
		sqlDB, err := db.DB()
		if err == nil {
			_ = sqlDB.Close()
		}
	})
	return db
}

func testSettings() model.ProductionForumSettings {
	return model.ProductionForumSettings{
		Config: model.ProductionForumConfig{ProductionID: "prod-1", GuildID: "guild-1"},
		Routes: []model.ProductionForumRoute{{
			ProductionID:     "prod-1",
			TaskTypeID:       "tt-comp",
			TaskTypeName:     "Compositing",
			ForumChannelID:   "forum-1",
			ForumChannelName: "Compositing",
		}},
		StatusRoles: []model.ProductionForumStatusRole{
			{ProductionID: "prod-1", StatusID: "s-wip", StatusName: "WIP", Role: model.ForumRoleWIP},
			{ProductionID: "prod-1", StatusID: "s-wfa", StatusName: "WFA", Role: model.ForumRoleWFA},
			{ProductionID: "prod-1", StatusID: "s-retake", StatusName: "RETAKE", Role: model.ForumRoleRetake},
			{ProductionID: "prod-1", StatusID: "s-done", StatusName: "DONE", Role: model.ForumRoleDone},
		},
		Tags: []model.ProductionForumTag{
			{ProductionID: "prod-1", ForumChannelID: "forum-1", Role: model.ForumRoleWFA, TagID: "tag-wfa"},
			{ProductionID: "prod-1", ForumChannelID: "forum-1", Role: model.ForumRoleRetake, TagID: "tag-retake"},
			{ProductionID: "prod-1", ForumChannelID: "forum-1", Role: model.ForumRoleDone, TagID: "tag-done"},
		},
	}
}

func testPolicies() map[string]model.StudioStatusPolicy {
	return map[string]model.StudioStatusPolicy{
		"s-wip":    {StatusID: "s-wip", StatusName: "WIP", Nature: model.StatusNatureWIP},
		"s-wfa":    {StatusID: "s-wfa", StatusName: "WFA", Nature: model.StatusNatureReview},
		"s-retake": {StatusID: "s-retake", StatusName: "RETAKE", Nature: model.StatusNatureRetake},
		"s-done":   {StatusID: "s-done", StatusName: "DONE", Nature: model.StatusNatureDone},
	}
}

func testPlanner(db *gorm.DB, now time.Time) Planner {
	settings := testSettings()
	return Planner{DB: db, Production: "prod-1", Settings: settings, Policies: testPolicies(), Now: now}
}

func taskInput(statusID, role string, assignees ...string) TaskInput {
	return TaskInput{
		TaskID:     "task-1",
		ProjectID:  "prod-1",
		TaskTypeID: "tt-comp",
		EntityID:   "entity-1",
		EntityKind: model.ForumEntityKindShot,
		EntityName: "sh002",
		ParentName: "sq010",
		EntityType: "Shot",
		Title:      TaskTitle("Compositing", "sq010", "sh002"),
		StatusID:   statusID,
		StatusRole: role,
		Assignees:  assignees,
	}
}

func stubCard() func() (json.RawMessage, error) {
	return func() (json.RawMessage, error) {
		return json.RawMessage(`{"embeds":[{"description":"card"}]}`), nil
	}
}

func outboxRows(t *testing.T, db *gorm.DB) []model.ForumOutbox {
	t.Helper()
	var rows []model.ForumOutbox
	if err := db.Order("id asc").Find(&rows).Error; err != nil {
		t.Fatalf("load outbox: %v", err)
	}
	return rows
}

func TestPlannerBaselinesWithoutPosting(t *testing.T) {
	db := newForumDB(t)
	now := time.Date(2026, 11, 15, 9, 0, 0, 0, time.UTC)
	planner := testPlanner(db, now)

	result, err := planner.PlanTask(taskInput("s-wfa", model.ForumRoleWFA), stubCard())
	if err != nil {
		t.Fatalf("PlanTask: %v", err)
	}
	if !result.Baselined {
		t.Fatalf("first observation must baseline, got %+v", result)
	}
	if rows := outboxRows(t, db); len(rows) != 0 {
		t.Fatalf("baseline must not queue anything, got %d rows", len(rows))
	}
	row, err := model.FindForumTaskWithError(db, "task-1")
	if err != nil {
		t.Fatalf("ledger row: %v", err)
	}
	if row.ThreadID != nil {
		t.Errorf("baseline row has a thread: %v", *row.ThreadID)
	}
	if row.Title != "Compositing sq010 sh002" {
		t.Errorf("title = %q", row.Title)
	}
}

// A task row written without its create outbox row would look like a posted
// task and the thread would never open, so both are written in one transaction.
func TestPlannerCreateTaskIsAtomicWithOutbox(t *testing.T) {
	db := newForumDB(t)
	now := time.Date(2026, 11, 15, 9, 0, 0, 0, time.UTC)
	planner := testPlanner(db, now)

	if err := planner.PlanBaseline("tt-comp", nil); err != nil {
		t.Fatalf("baseline: %v", err)
	}
	failingCard := func() (json.RawMessage, error) {
		return nil, errors.New("card render failed")
	}
	if _, err := planner.PlanTask(taskInput("s-wfa", model.ForumRoleWFA), failingCard); err == nil {
		t.Fatal("PlanTask must fail when the card cannot be rendered")
	}
	if _, err := model.FindForumTaskWithError(db, "task-1"); err == nil {
		t.Fatal("failed create left a task row")
	}
	if rows := outboxRows(t, db); len(rows) != 0 {
		t.Fatalf("failed create left %d outbox rows", len(rows))
	}
}

func TestPlannerCreatesThreadOnFirstTriggerAfterBaseline(t *testing.T) {
	db := newForumDB(t)
	now := time.Date(2026, 11, 15, 9, 0, 0, 0, time.UTC)
	planner := testPlanner(db, now)

	if err := planner.PlanBaseline("tt-comp", nil); err != nil {
		t.Fatalf("baseline: %v", err)
	}
	result, err := planner.PlanTask(taskInput("s-wfa", model.ForumRoleWFA), stubCard())
	if err != nil {
		t.Fatalf("PlanTask: %v", err)
	}
	if !result.Created {
		t.Fatalf("expected a thread to be created, got %+v", result)
	}
	rows := outboxRows(t, db)
	if len(rows) != 2 {
		t.Fatalf("outbox rows = %d, want create_thread + post_message", len(rows))
	}
	if rows[0].Kind != model.ForumOutboxCreateThread {
		t.Errorf("first row kind = %q", rows[0].Kind)
	}
	if rows[1].Kind != model.ForumOutboxPostMessage {
		t.Errorf("second row kind = %q", rows[1].Kind)
	}
	var create model.ForumCreateThreadPayload
	if err := json.Unmarshal([]byte(rows[0].Payload), &create); err != nil {
		t.Fatalf("decode create payload: %v", err)
	}
	if create.Name != "Compositing sq010 sh002" {
		t.Errorf("thread name = %q", create.Name)
	}
	if create.ArchiveMinutes != model.ForumArchiveOtherMinutes {
		t.Errorf("archive minutes = %d", create.ArchiveMinutes)
	}
	if create.ForumID != "forum-1" {
		t.Errorf("forum id = %q", create.ForumID)
	}
	if len(create.Card) == 0 {
		t.Error("create payload has no card")
	}
	if !rows[1].NotBefore.Equal(now.Add(model.ForumMentionWindow)) {
		t.Errorf("signal not_before = %v", rows[1].NotBefore)
	}
	row, err := model.FindForumTaskWithError(db, "task-1")
	if err != nil {
		t.Fatalf("ledger row: %v", err)
	}
	if row.StatusID != "s-wfa" {
		t.Errorf("status not advanced: %q", row.StatusID)
	}
}

// A baselined task whose status change opens the thread must signal that
// change too: without the signal the new post exists but nobody mentioned.
func TestPlannerSignalsWFAWhenStatusChangeCreatesThread(t *testing.T) {
	db := newForumDB(t)
	now := time.Date(2026, 11, 15, 9, 0, 0, 0, time.UTC)
	planner := testPlanner(db, now)

	if _, err := planner.PlanTask(taskInput("s-wip", model.ForumRoleWIP), stubCard()); err != nil {
		t.Fatalf("baseline: %v", err)
	}
	planner.Now = now.Add(time.Minute)
	result, err := planner.PlanTask(taskInput("s-wfa", model.ForumRoleWFA, "person-1"), stubCard())
	if err != nil {
		t.Fatalf("transition: %v", err)
	}
	if !result.Created || result.Signalled != model.ForumIntentStatusWFA {
		t.Fatalf("result = %+v, want a created thread plus a wfa signal", result)
	}
	rows := outboxRows(t, db)
	if len(rows) != 2 {
		t.Fatalf("outbox rows = %d, want create_thread + post_message", len(rows))
	}
	if rows[0].Kind != model.ForumOutboxCreateThread || rows[1].Kind != model.ForumOutboxPostMessage {
		t.Fatalf("row kinds = %q, %q, want create then signal", rows[0].Kind, rows[1].Kind)
	}
	if !rows[1].NotBefore.Equal(planner.Now.Add(model.ForumMentionWindow)) {
		t.Errorf("signal not_before = %v, want the mention window", rows[1].NotBefore)
	}
	if rows[1].CoalesceKey != model.ForumStatusCoalesceKey("task-1") {
		t.Errorf("signal coalesce key = %q", rows[1].CoalesceKey)
	}
	var payload model.ForumPostMessagePayload
	if err := json.Unmarshal([]byte(rows[1].Payload), &payload); err != nil {
		t.Fatalf("decode payload: %v", err)
	}
	if payload.Intent != model.ForumIntentStatusWFA {
		t.Errorf("intent = %q", payload.Intent)
	}
	if payload.BaseStatusID != "s-wip" {
		t.Errorf("base status = %q, want the stored status before the change", payload.BaseStatusID)
	}
}

// RETAKE opens a thread the same way when the task had no post; the signal
// must be queued there too, with the same shape as the WFA case.
func TestPlannerSignalsRetakeWhenStatusChangeCreatesThread(t *testing.T) {
	db := newForumDB(t)
	now := time.Date(2026, 11, 15, 9, 0, 0, 0, time.UTC)
	planner := testPlanner(db, now)

	if _, err := planner.PlanTask(taskInput("s-wip", model.ForumRoleWIP), stubCard()); err != nil {
		t.Fatalf("baseline: %v", err)
	}
	planner.Now = now.Add(time.Minute)
	result, err := planner.PlanTask(taskInput("s-retake", model.ForumRoleRetake, "person-1"), stubCard())
	if err != nil {
		t.Fatalf("transition: %v", err)
	}
	if !result.Created || result.Signalled != model.ForumIntentStatusRetake {
		t.Fatalf("result = %+v, want a created thread plus a retake signal", result)
	}
	rows := outboxRows(t, db)
	if len(rows) != 2 {
		t.Fatalf("outbox rows = %d, want create_thread + post_message", len(rows))
	}
	if rows[0].Kind != model.ForumOutboxCreateThread || rows[1].Kind != model.ForumOutboxPostMessage {
		t.Fatalf("row kinds = %q, %q, want create then signal", rows[0].Kind, rows[1].Kind)
	}
	if !rows[1].NotBefore.Equal(planner.Now.Add(model.ForumMentionWindow)) {
		t.Errorf("signal not_before = %v, want the mention window", rows[1].NotBefore)
	}
	var payload model.ForumPostMessagePayload
	if err := json.Unmarshal([]byte(rows[1].Payload), &payload); err != nil {
		t.Fatalf("decode payload: %v", err)
	}
	if payload.Intent != model.ForumIntentStatusRetake {
		t.Errorf("intent = %q", payload.Intent)
	}
}

// After a thread is lost and cleared, the next status change must queue a
// fresh create for the new generation instead of being swallowed as a
// duplicate of the spent generation-0 key.
func TestPlannerQueuesCreateAfterThreadLost(t *testing.T) {
	db := newForumDB(t)
	now := time.Date(2026, 11, 15, 9, 0, 0, 0, time.UTC)
	planner := testPlanner(db, now)
	seedPostedTask(t, db, &planner)

	if _, err := model.ClearForumTaskThread(db, "task-1"); err != nil {
		t.Fatalf("clear thread: %v", err)
	}
	planner.Now = now.Add(time.Minute)
	result, err := planner.PlanTask(taskInput("s-wfa", model.ForumRoleWFA, "person-1"), stubCard())
	if err != nil {
		t.Fatalf("PlanTask after loss: %v", err)
	}
	if !result.Created {
		t.Fatalf("expected a replacement create, got %+v", result)
	}
	var row model.ForumOutbox
	if err := db.Where("kind = ? AND dedupe_key = ?", model.ForumOutboxCreateThread,
		model.ForumCreateThreadDedupeKey("task-1", 1)).First(&row).Error; err != nil {
		t.Fatalf("no create row for generation 1: %v", err)
	}
	if row.TaskID != "task-1" {
		t.Errorf("create row task id = %q", row.TaskID)
	}
}

// A task baselined in a trigger status must stay quiet on the next poll while
// its status is unchanged: only a thread that was actually lost (generation
// advanced by ClearForumTaskThread) re-queues its create.
func TestPlannerDoesNotPostForUnchangedBaselinedTask(t *testing.T) {
	db := newForumDB(t)
	now := time.Date(2026, 11, 15, 9, 0, 0, 0, time.UTC)
	planner := testPlanner(db, now)

	if _, err := planner.PlanTask(taskInput("s-wfa", model.ForumRoleWFA), stubCard()); err != nil {
		t.Fatalf("baseline: %v", err)
	}
	planner.Now = now.Add(time.Minute)
	result, err := planner.PlanTask(taskInput("s-wfa", model.ForumRoleWFA), stubCard())
	if err != nil {
		t.Fatalf("second poll: %v", err)
	}
	if result.Created || result.Baselined {
		t.Fatalf("unchanged baselined task must not post: %+v", result)
	}
	if rows := outboxRows(t, db); len(rows) != 0 {
		t.Fatalf("outbox rows = %d, want 0 for an unchanged baselined task", len(rows))
	}
}

// A create that already failed permanently must not be re-queued on every
// poll: it would fail the same way again.
func TestPlannerDoesNotRequeuePermanentlyFailedCreate(t *testing.T) {
	db := newForumDB(t)
	now := time.Date(2026, 11, 15, 9, 0, 0, 0, time.UTC)
	planner := testPlanner(db, now)
	seedPostedTask(t, db, &planner)

	if _, err := model.ClearForumTaskThread(db, "task-1"); err != nil {
		t.Fatalf("clear thread: %v", err)
	}
	// The recovery create for generation 1 is queued and then fails for good.
	planner.Now = now.Add(time.Minute)
	if _, err := planner.PlanTask(taskInput("s-wfa", model.ForumRoleWFA, "person-1"), stubCard()); err != nil {
		t.Fatalf("recovery poll: %v", err)
	}
	if err := db.Model(&model.ForumOutbox{}).
		Where("task_id = ? AND kind = ? AND dedupe_key = ?", "task-1", model.ForumOutboxCreateThread,
			model.ForumCreateThreadDedupeKey("task-1", 1)).
		Update("state", model.ForumOutboxFailed).Error; err != nil {
		t.Fatalf("fail create: %v", err)
	}
	var before int64
	if err := db.Model(&model.ForumOutbox{}).Where("task_id = ? AND kind = ?", "task-1", model.ForumOutboxCreateThread).Count(&before).Error; err != nil {
		t.Fatalf("count: %v", err)
	}

	planner.Now = now.Add(2 * time.Minute)
	result, err := planner.PlanTask(taskInput("s-wfa", model.ForumRoleWFA, "person-1"), stubCard())
	if err != nil {
		t.Fatalf("poll after permanent failure: %v", err)
	}
	if result.Created {
		t.Fatalf("a permanently failed create must not be re-queued: %+v", result)
	}
	var after int64
	if err := db.Model(&model.ForumOutbox{}).Where("task_id = ? AND kind = ?", "task-1", model.ForumOutboxCreateThread).Count(&after).Error; err != nil {
		t.Fatalf("count: %v", err)
	}
	if after != before {
		t.Fatalf("create rows = %d, want %d (no re-queue)", after, before)
	}
}

func TestPlannerDoesNotPostForNonTriggerStatus(t *testing.T) {
	db := newForumDB(t)
	now := time.Date(2026, 11, 15, 9, 0, 0, 0, time.UTC)
	planner := testPlanner(db, now)

	if _, err := planner.PlanTask(taskInput("s-wip", model.ForumRoleWIP), stubCard()); err != nil {
		t.Fatalf("baseline: %v", err)
	}
	result, err := planner.PlanTask(taskInput("s-wip", model.ForumRoleWIP), stubCard())
	if err != nil {
		t.Fatalf("PlanTask: %v", err)
	}
	if result.Created || result.Synced {
		t.Fatalf("a non-trigger status must not create or sync: %+v", result)
	}
	if rows := outboxRows(t, db); len(rows) != 0 {
		t.Fatalf("outbox rows = %d, want 0", len(rows))
	}
}

func TestPlannerSyncsBeforeSignallingExistingPost(t *testing.T) {
	db := newForumDB(t)
	now := time.Date(2026, 11, 15, 9, 0, 0, 0, time.UTC)
	planner := testPlanner(db, now)

	if _, err := planner.PlanTask(taskInput("s-wip", model.ForumRoleWIP), stubCard()); err != nil {
		t.Fatalf("baseline: %v", err)
	}
	if _, err := planner.PlanTask(taskInput("s-wfa", model.ForumRoleWFA), stubCard()); err != nil {
		t.Fatalf("create: %v", err)
	}
	// Pretend the thread now exists.
	if err := db.Model(&model.ForumTask{}).Where("task_id = ?", "task-1").Updates(map[string]interface{}{
		"thread_id": "thread-1",
		"forum_id":  "forum-1",
	}).Error; err != nil {
		t.Fatalf("store thread: %v", err)
	}
	if err := db.Model(&model.ForumOutbox{}).Where("task_id = ?", "task-1").Update("state", model.ForumOutboxDone).Error; err != nil {
		t.Fatalf("finish rows: %v", err)
	}

	later := now.Add(10 * time.Minute)
	planner.Now = later
	result, err := planner.PlanTask(taskInput("s-retake", model.ForumRoleRetake, "person-1"), stubCard())
	if err != nil {
		t.Fatalf("PlanTask: %v", err)
	}
	if !result.Synced || result.Signalled != model.ForumIntentStatusRetake {
		t.Fatalf("unexpected result %+v", result)
	}
	rows := outboxRows(t, db)
	// create_thread, the creation signal, the assignee signal queued by this
	// poll (assignees went from none to person-1), sync_thread, and the retake
	// signal. The sync row must sit before the retake signal.
	syncIndex := -1
	for i, row := range rows {
		if row.Kind == model.ForumOutboxSyncThread {
			syncIndex = i
			break
		}
	}
	if syncIndex == -1 {
		t.Fatalf("no sync_thread row: %+v", rows)
	}
	if syncIndex+1 >= len(rows) || rows[syncIndex+1].Kind != model.ForumOutboxPostMessage {
		t.Fatalf("sync_thread must be followed by the signal row: %+v", rows)
	}
}

func TestPlannerMergesWindowSignalsIntoOneFinalStateMessage(t *testing.T) {
	db := newForumDB(t)
	now := time.Date(2026, 11, 15, 9, 0, 0, 0, time.UTC)
	planner := testPlanner(db, now)

	if err := planner.PlanBaseline("tt-comp", nil); err != nil {
		t.Fatalf("baseline: %v", err)
	}
	if _, err := planner.PlanTask(taskInput("s-wfa", model.ForumRoleWFA), stubCard()); err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := db.Model(&model.ForumTask{}).Where("task_id = ?", "task-1").Update("thread_id", "thread-1").Error; err != nil {
		t.Fatalf("store thread: %v", err)
	}

	// A retake and a progression to DONE inside the same mention window must
	// land in the one pending signal the window opened with: no second row,
	// and the window start stays at the creation time.
	planner.Now = now.Add(10 * time.Second)
	if _, err := planner.PlanTask(taskInput("s-retake", model.ForumRoleRetake), stubCard()); err != nil {
		t.Fatalf("retake: %v", err)
	}
	planner.Now = now.Add(20 * time.Second)
	if _, err := planner.PlanTask(taskInput("s-done", model.ForumRoleDone), stubCard()); err != nil {
		t.Fatalf("done: %v", err)
	}

	var signals []model.ForumOutbox
	if err := db.Where("kind = ?", model.ForumOutboxPostMessage).Order("id asc").Find(&signals).Error; err != nil {
		t.Fatalf("load signals: %v", err)
	}
	if len(signals) != 1 {
		t.Fatalf("signals = %d, want one final-state row per window", len(signals))
	}
	if !signals[0].NotBefore.Equal(now.Add(model.ForumMentionWindow)) {
		t.Errorf("coalesced not_before = %v, want the window the task opened with", signals[0].NotBefore)
	}
	var payload model.ForumPostMessagePayload
	if err := json.Unmarshal([]byte(signals[0].Payload), &payload); err != nil {
		t.Fatalf("decode payload: %v", err)
	}
	if payload.Intent != model.ForumIntentStatusDone {
		t.Errorf("final intent = %q, want the window's last state", payload.Intent)
	}
	if payload.BaseStatusID != "s-wfa" {
		t.Errorf("base status = %q, want the status the window opened from", payload.BaseStatusID)
	}
	if !payload.WindowOpenedAt.Equal(now) {
		t.Errorf("window opened at = %v, want the creation time (never extended)", payload.WindowOpenedAt)
	}
}

func TestPlannerSignalsAssigneeChangeOnlyWhenPostExists(t *testing.T) {
	db := newForumDB(t)
	now := time.Date(2026, 11, 15, 9, 0, 0, 0, time.UTC)
	planner := testPlanner(db, now)

	if _, err := planner.PlanTask(taskInput("s-wip", model.ForumRoleWIP), stubCard()); err != nil {
		t.Fatalf("baseline: %v", err)
	}
	// No post yet: an assignee change must stay silent.
	if _, err := planner.PlanTask(taskInput("s-wip", model.ForumRoleWIP, "person-1"), stubCard()); err != nil {
		t.Fatalf("assignee change: %v", err)
	}
	if rows := outboxRows(t, db); len(rows) != 0 {
		t.Fatalf("outbox rows = %d, want 0 before a post exists", len(rows))
	}
}

func TestPlannerIgnoresUnroutedTaskType(t *testing.T) {
	db := newForumDB(t)
	planner := testPlanner(db, time.Now().UTC())
	input := taskInput("s-wfa", model.ForumRoleWFA)
	input.TaskTypeID = "tt-other"

	result, err := planner.PlanTask(input, stubCard())
	if err != nil {
		t.Fatalf("PlanTask: %v", err)
	}
	if !result.Skipped {
		t.Fatalf("unrouted task type must be skipped: %+v", result)
	}
	if rows := outboxRows(t, db); len(rows) != 0 {
		t.Fatalf("outbox rows = %d, want 0", len(rows))
	}
}

func TestPlannerRecordsSingleTransitionPerChange(t *testing.T) {
	db := newForumDB(t)
	now := time.Date(2026, 11, 15, 9, 0, 0, 0, time.UTC)
	planner := testPlanner(db, now)

	if _, err := planner.PlanTask(taskInput("s-wip", model.ForumRoleWIP), stubCard()); err != nil {
		t.Fatalf("baseline: %v", err)
	}
	if _, err := planner.PlanTask(taskInput("s-wip", model.ForumRoleWIP), stubCard()); err != nil {
		t.Fatalf("no-op poll: %v", err)
	}
	planner.Now = now.Add(time.Minute)
	if _, err := planner.PlanTask(taskInput("s-wfa", model.ForumRoleWFA), stubCard()); err != nil {
		t.Fatalf("status change: %v", err)
	}

	var transitions []model.ForumTransition
	if err := db.Order("id asc").Find(&transitions).Error; err != nil {
		t.Fatalf("load transitions: %v", err)
	}
	if len(transitions) != 1 {
		t.Fatalf("transitions = %d, want 1", len(transitions))
	}
	if transitions[0].FromStatusID != "s-wip" || transitions[0].ToStatusID != "s-wfa" {
		t.Errorf("transition = %+v", transitions[0])
	}
}

func TestPlannerAssetTitleUsesEntityTypeAsMiddleSegment(t *testing.T) {
	payload := kitsu.MessagePayload{}
	payload.Project.Project.ID = "prod-1"
	payload.Task.Task.ID = "task-9"
	payload.Task.Task.TaskTypeID = "tt-comp"
	payload.Task.Task.EntityID = "entity-9"
	payload.Task.Task.TaskStatusID = "s-wfa"
	payload.Entity.Entity.ID = "entity-9"
	payload.Entity.Entity.Name = "tree_A"
	payload.Entity.Entity.ParentID = "seq-1"
	payload.Entity.Entity.EntityTypeID = "et-1"
	payload.EntityType.EntityType.Name = "Model"
	payload.Parent.Entity.Name = "sq010"
	payload.TaskType.TaskType.Name = "Compositing"

	input := taskInputFromPayload(payload)
	if input.Title != "Compositing Model tree_A" {
		t.Errorf("asset title = %q, want the Q-02 form", input.Title)
	}
	if input.EntityKind != model.ForumEntityKindAsset {
		t.Errorf("entity kind = %q", input.EntityKind)
	}
}

func TestPlannerShotTitleUsesSequenceName(t *testing.T) {
	payload := kitsu.MessagePayload{}
	payload.Project.Project.ID = "prod-1"
	payload.Task.Task.ID = "task-8"
	payload.Task.Task.TaskTypeID = "tt-comp"
	payload.Task.Task.EntityID = "entity-8"
	payload.Task.Task.TaskStatusID = "s-wfa"
	payload.Entity.Entity.ID = "entity-8"
	payload.Entity.Entity.Name = "sh002"
	payload.Entity.Entity.ParentID = "seq-1"
	payload.Entity.Entity.EntityTypeID = "et-1"
	payload.EntityType.EntityType.Name = "Shot"
	payload.Parent.Entity.Name = "sq010"
	payload.TaskType.TaskType.Name = "Compositing"

	input := taskInputFromPayload(payload)
	if input.Title != "Compositing sq010 sh002" {
		t.Errorf("shot title = %q", input.Title)
	}
	if input.EntityKind != model.ForumEntityKindShot {
		t.Errorf("entity kind = %q", input.EntityKind)
	}
}

func TestPlannerManualStatusRoleOverridesDictionaryAndIgnoresProductionRows(t *testing.T) {
	db := newForumDB(t)
	now := time.Date(2026, 11, 15, 9, 0, 0, 0, time.UTC)
	settings := testSettings()
	// Per-production status-role rows must be ignored even if they disagree
	// with the studio-wide policy or classify a status the studio left unset.
	settings.StatusRoles = []model.ProductionForumStatusRole{
		{ProductionID: "prod-1", StatusID: "s-rejected", StatusName: "Rejected", Role: model.ForumRoleWFA},
		{ProductionID: "prod-1", StatusID: "s-only-prod", StatusName: "OnlyProd", Role: model.ForumRoleDone},
	}
	planner := Planner{
		DB:         db,
		Production: "prod-1",
		Settings:   settings,
		Policies: map[string]model.StudioStatusPolicy{
			"s-rejected": {StatusID: "s-rejected", StatusName: "Rejected", Nature: model.StatusNatureRetake, Manual: true},
		},
		Now: now,
	}
	if got := planner.NatureForStatus("s-rejected"); got != model.StatusNatureRetake {
		t.Fatalf("NatureForStatus = %q, want %q", got, model.StatusNatureRetake)
	}
	if got := planner.RoleForStatus("s-rejected"); got != model.ForumRoleRetake {
		t.Fatalf("RoleForStatus = %q, want %q", got, model.ForumRoleRetake)
	}
	if got := planner.NatureForStatus("s-only-prod"); got != "" {
		t.Fatalf("NatureForStatus(s-only-prod) = %q, want empty (per-production rows must be ignored)", got)
	}
	if got := planner.RoleForStatus("s-only-prod"); got != "" {
		t.Fatalf("RoleForStatus(s-only-prod) = %q, want empty (per-production rows must be ignored)", got)
	}
}

// A transition into a status the studio policies cannot classify must leave
// a suppressed decision instead of vanishing without a trace: the
// determination model logs every decision, and this is the one transition
// that otherwise signals nothing (audit report 3, finding 3). Both an
// ambiguous nature and a missing policy row (e.g. after a policies load
// failure) count as unclassified.
func TestPlannerRecordsSuppressedDecisionForUnclassifiedStatus(t *testing.T) {
	cases := []struct {
		name     string
		policies map[string]model.StudioStatusPolicy
	}{
		{"ambiguous nature", map[string]model.StudioStatusPolicy{
			"s-mystery": {StatusID: "s-mystery", StatusName: "Pending Review", Nature: model.StatusNatureAmbiguous},
		}},
		{"no policy loaded", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			db := newForumDB(t)
			now := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
			planner := Planner{DB: db, Production: "prod-1", Settings: testSettings(), Policies: tc.policies, Now: now}
			if _, err := planner.PlanTask(taskInput("s-wip", model.ForumRoleWIP), stubCard()); err != nil {
				t.Fatalf("baseline: %v", err)
			}
			result, err := planner.PlanTask(taskInput("s-mystery", ""), stubCard())
			if err != nil {
				t.Fatalf("PlanTask: %v", err)
			}
			if result.Signalled != "" || result.Created || result.Synced {
				t.Fatalf("an unclassified status must not signal, got %+v", result)
			}
			if rows := outboxRows(t, db); len(rows) != 0 {
				t.Fatalf("an unclassified status must not queue anything, got %d rows", len(rows))
			}
			var decision model.NotificationDecision
			if err := db.Where("task_id = ? AND outcome = ? AND suppress_reason = ?",
				"task-1", model.DecisionOutcomeSuppressed, "unclassified_status").First(&decision).Error; err != nil {
				t.Fatalf("no suppressed decision for the unclassified transition: %v", err)
			}
			if decision.RuleID != "status.unclassified" || decision.SignalKind != "status" {
				t.Fatalf("decision rule/signal = %q/%q, want status.unclassified/status", decision.RuleID, decision.SignalKind)
			}
			if decision.RefID != "s-mystery" {
				t.Fatalf("decision ref = %q, want s-mystery", decision.RefID)
			}
		})
	}
}
