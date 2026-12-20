package forum

import (
	"strconv"
	"testing"
	"time"

	"gorm.io/gorm"

	"app/src/api/kitsu"
	"app/src/model"
)

// The watcher tests seed the determination state directly: forum settings
// for prod-1 (Layout + Compositing routed to forum-1), studio policies for
// the statuses, and one studio route Layout -> Compositing. Transitions are
// inserted as the planner would have written them.

func migrateWatcherTables(t *testing.T, db *gorm.DB) {
	t.Helper()
	if err := db.AutoMigrate(
		&model.HandoffEvent{}, &model.StudioTaskRoute{}, &model.ProductionTaskRoute{},
		&model.StudioStatusPolicy{}, &model.NotificationDecision{},
		&model.ProductionHandoffConfig{}, &model.ProductionHandoffProductType{}, &model.ProductionHandoffRoute{},
		&model.UserMap{},
	); err != nil {
		t.Fatalf("migrate watcher tables: %v", err)
	}
}

func seedWatcherSettings(t *testing.T, db *gorm.DB) {
	t.Helper()
	settings := model.ProductionForumSettings{
		Config: model.ProductionForumConfig{ProductionID: "prod-1", GuildID: "guild-1"},
		Routes: []model.ProductionForumRoute{
			{ProductionID: "prod-1", TaskTypeID: "tt-layout", TaskTypeName: "Layout", ForumChannelID: "forum-1"},
			{ProductionID: "prod-1", TaskTypeID: "tt-comp", TaskTypeName: "Compositing", ForumChannelID: "forum-1"},
		},
		StatusRoles: []model.ProductionForumStatusRole{
			{StatusID: "s-wfa", StatusName: "Waiting For Approval", Role: model.ForumRoleWFA},
			{StatusID: "s-retake", StatusName: "Retake", Role: model.ForumRoleRetake},
			{StatusID: "s-done", StatusName: "Done", Role: model.ForumRoleDone},
			{StatusID: "s-approved", StatusName: "Approved", Role: model.ForumRoleDone},
		},
		Tags: []model.ProductionForumTag{
			{ProductionID: "prod-1", ForumChannelID: "forum-1", Role: model.ForumRoleWFA, TagID: "tag-wfa"},
			{ProductionID: "prod-1", ForumChannelID: "forum-1", Role: model.ForumRoleRetake, TagID: "tag-retake"},
			{ProductionID: "prod-1", ForumChannelID: "forum-1", Role: model.ForumRoleDone, TagID: "tag-done"},
		},
	}
	if err := model.SaveProductionForumSettings(db, settings); err != nil {
		t.Fatalf("seed forum settings: %v", err)
	}
	for _, policy := range []model.StudioStatusPolicy{
		{StatusID: "s-wip", StatusName: "Work In Progress", Nature: model.StatusNatureWIP},
		{StatusID: "s-wfa", StatusName: "Waiting For Approval", Nature: model.StatusNatureReview},
		{StatusID: "s-retake", StatusName: "Retake", Nature: model.StatusNatureRetake},
		{StatusID: "s-done", StatusName: "Done", Nature: model.StatusNatureDone},
		{StatusID: "s-approved", StatusName: "Approved", Nature: model.StatusNatureDone},
	} {
		if err := db.Create(&policy).Error; err != nil {
			t.Fatalf("seed policy: %v", err)
		}
	}
	if err := model.SaveStudioTaskRoute(db, model.StudioTaskRoute{FromTaskTypeID: "tt-layout", FromTaskTypeName: "Layout", NotifyTaskTypeIDs: "tt-comp"}); err != nil {
		t.Fatalf("seed route: %v", err)
	}
}

func watcherPayload(taskID, taskTypeID, taskTypeName, statusID, statusName string, assignees ...string) kitsu.MessagePayload {
	payload := kitsu.MessagePayload{}
	payload.Project.Project.ID = "prod-1"
	payload.Task.Task.ID = taskID
	payload.Task.Task.TaskTypeID = taskTypeID
	payload.Task.Task.EntityID = "shot-1"
	payload.Task.Task.TaskStatusID = statusID
	payload.Entity.Entity.ID = "shot-1"
	payload.Entity.Entity.Name = "sq010_sh001"
	payload.Parent.Entity.Name = "sq010"
	payload.EntityType.EntityType.Name = "Shot"
	payload.TaskType.TaskType.ID = taskTypeID
	payload.TaskType.TaskType.Name = taskTypeName
	payload.TaskStatus.TaskStatus.ID = statusID
	payload.TaskStatus.TaskStatus.Name = statusName
	for _, id := range assignees {
		payload.Assignees = append(payload.Assignees, kitsu.Person{ID: id})
	}
	return payload
}

func watcherPayloads(receiverStatus string) []kitsu.MessagePayload {
	return []kitsu.MessagePayload{
		watcherPayload("task-lay-1", "tt-layout", "Layout", "s-done", "Done", "person-layout"),
		watcherPayload("task-comp-1", "tt-comp", "Compositing", receiverStatus, "Work In Progress", "person-comp"),
	}
}

func insertTransition(t *testing.T, db *gorm.DB, taskID, from, to string) model.ForumTransition {
	t.Helper()
	row := model.ForumTransition{TaskID: taskID, At: time.Now().UTC(), FromStatusID: from, ToStatusID: to}
	if err := db.Create(&row).Error; err != nil {
		t.Fatalf("insert transition: %v", err)
	}
	return row
}

func episodeEvents(t *testing.T, db *gorm.DB) []model.HandoffEvent {
	t.Helper()
	var events []model.HandoffEvent
	if err := db.Where("episode_key <> ''").Order("id asc").Find(&events).Error; err != nil {
		t.Fatalf("load events: %v", err)
	}
	return events
}

func TestHandoffWatcherFiresOnDoneEntry(t *testing.T) {
	db := newForumDB(t)
	migrateWatcherTables(t, db)
	seedWatcherSettings(t, db)
	if err := db.Create(&model.UserMap{KitsuID: "person-comp", DiscordID: "discord-comp"}).Error; err != nil {
		t.Fatalf("seed user map: %v", err)
	}
	transition := insertTransition(t, db, "task-lay-1", "s-wip", "s-done")

	watcher := HandoffWatcher{DB: db}
	result, err := watcher.WatchHandoffs(watcherPayloads("s-wip"), 0)
	if err != nil || result.Fired != 1 {
		t.Fatalf("watch: fired=%d err=%v", result.Fired, err)
	}
	events := episodeEvents(t, db)
	if len(events) != 1 {
		t.Fatalf("events = %+v", events)
	}
	event := events[0]
	wantKey := "t" + strconv.Itoa(int(transition.ID))
	if event.EpisodeKey != wantKey || event.NotifyTaskID != "task-comp-1" || event.SourceTaskID != "task-lay-1" {
		t.Fatalf("event = %+v, want episode %s lay->comp", event, wantKey)
	}
	if event.FallbackUsed != model.HandoffFallbackNone || event.NotifyPersonIDs != "person-comp" {
		t.Fatalf("recipients = fallback %q persons %q", event.FallbackUsed, event.NotifyPersonIDs)
	}
	if event.ProductName != "" || event.ProductType != "" {
		t.Fatalf("episode events carry no product detail: %+v", event)
	}
	var decisions []model.NotificationDecision
	if err := db.Where("signal_kind = ?", "handoff").Find(&decisions).Error; err != nil || len(decisions) != 1 {
		t.Fatalf("decisions = %+v err=%v", decisions, err)
	}
	if decisions[0].RuleID != "handoff.status_route" || decisions[0].Outcome != model.DecisionOutcomeQueued {
		t.Fatalf("decision = %+v", decisions[0])
	}

	// Idempotency: the same watermark pass records nothing twice.
	result, err = watcher.WatchHandoffs(watcherPayloads("s-wip"), 0)
	if err != nil || result.Fired != 0 {
		t.Fatalf("rewatch: fired=%d err=%v", result.Fired, err)
	}
	if events := episodeEvents(t, db); len(events) != 1 {
		t.Fatalf("events after rewatch = %d", len(events))
	}
}

func TestHandoffWatcherRefiresAfterRetake(t *testing.T) {
	db := newForumDB(t)
	migrateWatcherTables(t, db)
	seedWatcherSettings(t, db)
	if err := db.Create(&model.UserMap{KitsuID: "person-comp", DiscordID: "discord-comp"}).Error; err != nil {
		t.Fatalf("seed user map: %v", err)
	}
	watcher := HandoffWatcher{DB: db}

	insertTransition(t, db, "task-lay-1", "s-wip", "s-done")
	if _, err := watcher.WatchHandoffs(watcherPayloads("s-wip"), 0); err != nil {
		t.Fatal(err)
	}
	// Retake, then done again: a new episode fires.
	insertTransition(t, db, "task-lay-1", "s-done", "s-retake")
	second := insertTransition(t, db, "task-lay-1", "s-retake", "s-done")
	result, err := watcher.WatchHandoffs(watcherPayloads("s-wip"), 0)
	if err != nil {
		t.Fatal(err)
	}
	events := episodeEvents(t, db)
	if len(events) != 2 {
		t.Fatalf("events = %+v (refire result %+v)", events, result)
	}
	if events[1].EpisodeKey != "t"+strconv.Itoa(int(second.ID)) {
		t.Fatalf("second episode key = %q", events[1].EpisodeKey)
	}
	// The first episode's unanswered event was superseded by the refire.
	if events[0].State != model.HandoffEventCancelled {
		t.Fatalf("first event state = %q, want cancelled (superseded)", events[0].State)
	}
	count, err := model.CountHandoffEpisodes(db, "task-lay-1")
	if err != nil || count != 2 {
		t.Fatalf("episode count = %d err=%v", count, err)
	}
}

func TestHandoffWatcherStaysSilentInsideDoneNature(t *testing.T) {
	db := newForumDB(t)
	migrateWatcherTables(t, db)
	seedWatcherSettings(t, db)
	insertTransition(t, db, "task-lay-1", "s-approved", "s-done")
	watcher := HandoffWatcher{DB: db}
	result, err := watcher.WatchHandoffs(watcherPayloads("s-wip"), 0)
	if err != nil || result.Fired != 0 {
		t.Fatalf("fired=%d err=%v, want silence within the done nature", result.Fired, err)
	}
	if events := episodeEvents(t, db); len(events) != 0 {
		t.Fatalf("events = %+v", events)
	}
}

func TestHandoffWatcherSuppressesClosedReceiver(t *testing.T) {
	db := newForumDB(t)
	migrateWatcherTables(t, db)
	seedWatcherSettings(t, db)
	insertTransition(t, db, "task-lay-1", "s-wip", "s-done")
	watcher := HandoffWatcher{DB: db}
	payloads := watcherPayloads("s-done") // the receiver already finished
	result, err := watcher.WatchHandoffs(payloads, 0)
	if err != nil || result.Fired != 0 || result.Suppressed != 1 {
		t.Fatalf("result = %+v err=%v", result, err)
	}
	if events := episodeEvents(t, db); len(events) != 0 {
		t.Fatalf("events = %+v", events)
	}
	var decision model.NotificationDecision
	if err := db.Where("signal_kind = ?", "handoff").First(&decision).Error; err != nil {
		t.Fatal(err)
	}
	if decision.Outcome != model.DecisionOutcomeSuppressed || decision.SuppressReason != "receiver_closed" {
		t.Fatalf("decision = %+v", decision)
	}
}

func TestHandoffWatcherNoRouteRecordsDecision(t *testing.T) {
	db := newForumDB(t)
	migrateWatcherTables(t, db)
	seedWatcherSettings(t, db)
	if err := db.Where("from_task_type_id = ?", "tt-layout").Delete(&model.StudioTaskRoute{}).Error; err != nil {
		t.Fatal(err)
	}
	insertTransition(t, db, "task-lay-1", "s-wip", "s-done")
	watcher := HandoffWatcher{DB: db}
	result, err := watcher.WatchHandoffs(watcherPayloads("s-wip"), 0)
	if err != nil || result.Suppressed != 1 {
		t.Fatalf("result = %+v err=%v", result, err)
	}
	var decision model.NotificationDecision
	if err := db.Where("signal_kind = ?", "handoff").First(&decision).Error; err != nil {
		t.Fatal(err)
	}
	if decision.RuleID != "handoff.no_route" || decision.SuppressReason != "no_route" {
		t.Fatalf("decision = %+v", decision)
	}
}

func seedNoAssigneeConfig(t *testing.T, db *gorm.DB, noAssignee string) {
	t.Helper()
	settings := model.ProductionHandoffSettings{
		Config: model.ProductionHandoffConfig{ProductionID: "prod-1", NotifyTiming: model.HandoffTimingDigest, NoAssignee: noAssignee},
	}
	if err := model.SaveProductionHandoffSettings(db, settings); err != nil {
		t.Fatalf("seed handoff config: %v", err)
	}
}

func TestHandoffWatcherUnlinkedAssigneesUseNoAssigneeFallback(t *testing.T) {
	db := newForumDB(t)
	migrateWatcherTables(t, db)
	seedWatcherSettings(t, db)
	seedNoAssigneeConfig(t, db, model.HandoffFallbackAdmin)
	insertTransition(t, db, "task-lay-1", "s-wip", "s-done")

	// person-comp is assigned to the receiver but has no user_maps row.
	watcher := HandoffWatcher{DB: db}
	result, err := watcher.WatchHandoffs(watcherPayloads("s-wip"), 0)
	if err != nil || result.Fired != 1 {
		t.Fatalf("watch: fired=%d err=%v", result.Fired, err)
	}
	events := episodeEvents(t, db)
	if len(events) != 1 {
		t.Fatalf("events = %+v", events)
	}
	if events[0].FallbackUsed != model.HandoffFallbackAdmin || events[0].NotifyPersonIDs != "" {
		t.Fatalf("recipients = fallback %q persons %q, want admin fallback with no pinned IDs", events[0].FallbackUsed, events[0].NotifyPersonIDs)
	}
	var decision model.NotificationDecision
	if err := db.Where("signal_kind = ?", "handoff").First(&decision).Error; err != nil {
		t.Fatal(err)
	}
	if decision.RuleID != "handoff.fallback_digest" || decision.Outcome != model.DecisionOutcomeDigest {
		t.Fatalf("decision = %+v", decision)
	}
}

func TestHandoffWatcherLinkedAssigneePinsRecipients(t *testing.T) {
	db := newForumDB(t)
	migrateWatcherTables(t, db)
	seedWatcherSettings(t, db)
	seedNoAssigneeConfig(t, db, model.HandoffFallbackAdmin)
	if err := db.Create(&model.UserMap{KitsuID: "person-comp", DiscordID: "discord-comp"}).Error; err != nil {
		t.Fatal(err)
	}
	insertTransition(t, db, "task-lay-1", "s-wip", "s-done")

	watcher := HandoffWatcher{DB: db}
	if _, err := watcher.WatchHandoffs(watcherPayloads("s-wip"), 0); err != nil {
		t.Fatal(err)
	}
	events := episodeEvents(t, db)
	if len(events) != 1 {
		t.Fatalf("events = %+v", events)
	}
	if events[0].FallbackUsed != model.HandoffFallbackNone || events[0].NotifyPersonIDs != "person-comp" {
		t.Fatalf("recipients = fallback %q persons %q, want none and person-comp", events[0].FallbackUsed, events[0].NotifyPersonIDs)
	}
}

func TestHandoffWatcherMixedAssigneesKeepAllPinned(t *testing.T) {
	db := newForumDB(t)
	migrateWatcherTables(t, db)
	seedWatcherSettings(t, db)
	seedNoAssigneeConfig(t, db, model.HandoffFallbackAdmin)
	if err := db.Create(&model.UserMap{KitsuID: "person-linked", DiscordID: "discord-linked"}).Error; err != nil {
		t.Fatal(err)
	}
	insertTransition(t, db, "task-lay-1", "s-wip", "s-done")

	payloads := []kitsu.MessagePayload{
		watcherPayload("task-lay-1", "tt-layout", "Layout", "s-done", "Done", "person-layout"),
		watcherPayload("task-comp-1", "tt-comp", "Compositing", "s-wip", "Work In Progress", "person-linked", "person-unlinked"),
	}
	watcher := HandoffWatcher{DB: db}
	if _, err := watcher.WatchHandoffs(payloads, 0); err != nil {
		t.Fatal(err)
	}
	events := episodeEvents(t, db)
	if len(events) != 1 {
		t.Fatalf("events = %+v", events)
	}
	if events[0].FallbackUsed != model.HandoffFallbackNone || events[0].NotifyPersonIDs != "person-linked,person-unlinked" {
		t.Fatalf("recipients = fallback %q persons %q, want none and both pinned", events[0].FallbackUsed, events[0].NotifyPersonIDs)
	}
}

func TestHandoffWatcherZeroAssigneesUseNoAssigneeFallback(t *testing.T) {
	db := newForumDB(t)
	migrateWatcherTables(t, db)
	seedWatcherSettings(t, db)
	seedNoAssigneeConfig(t, db, model.HandoffFallbackAdmin)
	insertTransition(t, db, "task-lay-1", "s-wip", "s-done")

	payloads := watcherPayloads("s-wip")
	payloads[1].Assignees = nil
	watcher := HandoffWatcher{DB: db}
	if _, err := watcher.WatchHandoffs(payloads, 0); err != nil {
		t.Fatal(err)
	}
	events := episodeEvents(t, db)
	if len(events) != 1 {
		t.Fatalf("events = %+v", events)
	}
	if events[0].FallbackUsed != model.HandoffFallbackAdmin || events[0].NotifyPersonIDs != "" {
		t.Fatalf("recipients = fallback %q persons %q, want admin fallback with no pinned IDs", events[0].FallbackUsed, events[0].NotifyPersonIDs)
	}
}

func TestHandoffWatcherWatermarkPersistsAndRecoversFromFailure(t *testing.T) {
	db := newForumDB(t)
	migrateWatcherTables(t, db)
	if err := db.AutoMigrate(&model.Setting{}); err != nil {
		t.Fatalf("migrate setting: %v", err)
	}
	seedWatcherSettings(t, db)
	if err := db.Create(&model.UserMap{KitsuID: "person-comp", DiscordID: "discord-comp"}).Error; err != nil {
		t.Fatal(err)
	}

	// Pre-existing transition before first watermark init should be skipped.
	insertTransition(t, db, "task-old", "s-wip", "s-done")
	wm, err := model.InitHandoffTransitionWatermark(db)
	if err != nil {
		t.Fatalf("init watermark: %v", err)
	}
	if wm == 0 {
		t.Fatalf("expected non-zero initial watermark")
	}

	// New transition after init.
	insertTransition(t, db, "task-lay-1", "s-wip", "s-done")

	// Simulate transient DB failure on route lookup by dropping studio_task_routes.
	if err := db.Migrator().DropTable(&model.StudioTaskRoute{}); err != nil {
		t.Fatalf("drop table: %v", err)
	}
	watcher := HandoffWatcher{DB: db}
	if _, err := watcher.WatchHandoffs(watcherPayloads("s-wip"), wm); err == nil {
		t.Fatalf("expected WatchHandoffs to fail when route lookup fails")
	}
	// Watermark was not advanced; InitHandoffTransitionWatermark still returns old wm.
	wmAfterFail, err := model.InitHandoffTransitionWatermark(db)
	if err != nil || wmAfterFail != wm {
		t.Fatalf("watermark after failure = %d (err=%v), want %d", wmAfterFail, err, wm)
	}

	// Restore table and route; re-run with persisted watermark -> succeeds.
	if err := db.AutoMigrate(&model.StudioTaskRoute{}); err != nil {
		t.Fatalf("re-migrate studio_task_routes: %v", err)
	}
	if err := model.SaveStudioTaskRoute(db, model.StudioTaskRoute{
		FromTaskTypeID:    "tt-layout",
		FromTaskTypeName:  "Layout",
		NotifyTaskTypeIDs: "tt-comp",
	}); err != nil {
		t.Fatalf("re-seed route: %v", err)
	}
	res, err := watcher.WatchHandoffs(watcherPayloads("s-wip"), wmAfterFail)
	if err != nil {
		t.Fatalf("recovery WatchHandoffs: %v", err)
	}
	if res.Fired != 1 || res.LastTransitionID <= wmAfterFail {
		t.Fatalf("recovery result = %+v, want Fired=1 and LastTransitionID > %d", res, wmAfterFail)
	}
	if err := model.SaveHandoffTransitionWatermark(db, res.LastTransitionID); err != nil {
		t.Fatalf("save watermark: %v", err)
	}
	if events := episodeEvents(t, db); len(events) != 1 {
		t.Fatalf("events after recovery = %d, want 1", len(events))
	}

	// Reprocessing with the old watermark is idempotent (episode dedupe prevents duplicates).
	res2, err := watcher.WatchHandoffs(watcherPayloads("s-wip"), wmAfterFail)
	if err != nil {
		t.Fatalf("reprocess WatchHandoffs: %v", err)
	}
	if res2.Fired != 0 {
		t.Fatalf("reprocess Fired = %d, want 0", res2.Fired)
	}
	if events := episodeEvents(t, db); len(events) != 1 {
		t.Fatalf("events after reprocess = %d, want 1", len(events))
	}
}

func TestHandoffWatcherMixedOverlapSuppressesSharedAssignee(t *testing.T) {
	db := newForumDB(t)
	migrateWatcherTables(t, db)
	seedWatcherSettings(t, db)
	seedNoAssigneeConfig(t, db, model.HandoffFallbackAdmin)
	for _, u := range []model.UserMap{
		{KitsuID: "person-shared", DiscordID: "discord-shared"},
		{KitsuID: "person-other", DiscordID: "discord-other"},
	} {
		if err := db.Create(&u).Error; err != nil {
			t.Fatal(err)
		}
	}
	insertTransition(t, db, "task-lay-1", "s-wip", "s-done")

	payloads := []kitsu.MessagePayload{
		watcherPayload("task-lay-1", "tt-layout", "Layout", "s-done", "Done", "person-shared"),
		watcherPayload("task-comp-1", "tt-comp", "Compositing", "s-wip", "Work In Progress", "person-shared", "person-other"),
	}
	watcher := HandoffWatcher{DB: db}
	result, err := watcher.WatchHandoffs(payloads, 0)
	if err != nil || result.Fired != 1 || result.Suppressed != 0 {
		t.Fatalf("result = %+v err=%v", result, err)
	}
	events := episodeEvents(t, db)
	if len(events) != 1 {
		t.Fatalf("events = %+v", events)
	}
	if events[0].State != model.HandoffEventPending || events[0].FallbackUsed != model.HandoffFallbackNone || events[0].NotifyPersonIDs != "person-other" {
		t.Fatalf("event = %+v, want pending with only person-other", events[0])
	}
}

func TestHandoffWatcherMixedOverlapWithUnlinkedRemainingFallsBack(t *testing.T) {
	db := newForumDB(t)
	migrateWatcherTables(t, db)
	seedWatcherSettings(t, db)
	seedNoAssigneeConfig(t, db, model.HandoffFallbackAdmin)
	if err := db.Create(&model.UserMap{KitsuID: "person-shared", DiscordID: "discord-shared"}).Error; err != nil {
		t.Fatal(err)
	}
	insertTransition(t, db, "task-lay-1", "s-wip", "s-done")

	payloads := []kitsu.MessagePayload{
		watcherPayload("task-lay-1", "tt-layout", "Layout", "s-done", "Done", "person-shared"),
		watcherPayload("task-comp-1", "tt-comp", "Compositing", "s-wip", "Work In Progress", "person-shared", "person-unlinked"),
	}
	watcher := HandoffWatcher{DB: db}
	result, err := watcher.WatchHandoffs(payloads, 0)
	if err != nil || result.Fired != 1 {
		t.Fatalf("result = %+v err=%v", result, err)
	}
	events := episodeEvents(t, db)
	if len(events) != 1 {
		t.Fatalf("events = %+v", events)
	}
	if events[0].FallbackUsed != model.HandoffFallbackAdmin || events[0].NotifyPersonIDs != "" {
		t.Fatalf("event = %+v, want admin fallback when only unlinked recipient remains", events[0])
	}
}

func TestHandoffWatcherFullOverlapSuppressesEvent(t *testing.T) {
	db := newForumDB(t)
	migrateWatcherTables(t, db)
	seedWatcherSettings(t, db)
	seedNoAssigneeConfig(t, db, model.HandoffFallbackAdmin)
	if err := db.Create(&model.UserMap{KitsuID: "person-shared", DiscordID: "discord-shared"}).Error; err != nil {
		t.Fatal(err)
	}
	insertTransition(t, db, "task-lay-1", "s-wip", "s-done")

	payloads := []kitsu.MessagePayload{
		watcherPayload("task-lay-1", "tt-layout", "Layout", "s-done", "Done", "person-shared"),
		watcherPayload("task-comp-1", "tt-comp", "Compositing", "s-wip", "Work In Progress", "person-shared"),
	}
	watcher := HandoffWatcher{DB: db}
	result, err := watcher.WatchHandoffs(payloads, 0)
	if err != nil || result.Fired != 0 || result.Suppressed != 1 {
		t.Fatalf("result = %+v err=%v", result, err)
	}
	events := episodeEvents(t, db)
	if len(events) != 1 {
		t.Fatalf("events = %+v", events)
	}
	if events[0].State != model.HandoffEventSuppressed || events[0].FallbackUsed != model.HandoffFallbackNone || events[0].NotifyPersonIDs != "" {
		t.Fatalf("event = %+v, want suppressed with no fallback and no notify IDs", events[0])
	}
	if pending, err := model.PendingHandoffEvents(db); err != nil || len(pending) != 0 {
		t.Fatalf("pending = %+v err=%v, want empty", pending, err)
	}
	if unanswered, err := model.UnansweredHandoffEvents(db); err != nil || len(unanswered) != 0 {
		t.Fatalf("unanswered = %+v err=%v, want empty", unanswered, err)
	}
	if fallbacks, err := model.FallbackHandoffEvents(db, 10); err != nil || len(fallbacks) != 0 {
		t.Fatalf("fallbacks = %+v err=%v, want empty", fallbacks, err)
	}
	var decision model.NotificationDecision
	if err := db.Where("signal_kind = ?", "handoff").First(&decision).Error; err != nil {
		t.Fatal(err)
	}
	if decision.Outcome != model.DecisionOutcomeSuppressed || decision.SuppressReason != "assignee_overlap" {
		t.Fatalf("decision = %+v", decision)
	}
}

func seedFallbackUsersConfig(t *testing.T, db *gorm.DB, fallbackUsers string) {
	t.Helper()
	settings := model.ProductionHandoffSettings{
		Config: model.ProductionHandoffConfig{
			ProductionID:   "prod-1",
			NotifyTiming:   model.HandoffTimingDigest,
			NoAssignee:     model.HandoffFallbackUsers,
			FallbackUserID: fallbackUsers,
		},
	}
	if err := model.SaveProductionHandoffSettings(db, settings); err != nil {
		t.Fatalf("seed fallback users config: %v", err)
	}
}

func TestHandoffWatcherFallbackUsersFiltersSourceAssignees(t *testing.T) {
	t.Run("partial fallback overlap keeps non-source fallback users", func(t *testing.T) {
		db := newForumDB(t)
		migrateWatcherTables(t, db)
		seedWatcherSettings(t, db)
		seedFallbackUsersConfig(t, db, "person-shared,person-fallback")
		if err := db.Create(&model.UserMap{KitsuID: "person-shared", DiscordID: "discord-shared"}).Error; err != nil {
			t.Fatal(err)
		}
		insertTransition(t, db, "task-lay-1", "s-wip", "s-done")

		payloads := []kitsu.MessagePayload{
			watcherPayload("task-lay-1", "tt-layout", "Layout", "s-done", "Done", "person-shared"),
			watcherPayload("task-comp-1", "tt-comp", "Compositing", "s-wip", "Work In Progress", "person-shared", "person-unlinked"),
		}
		result, err := (HandoffWatcher{DB: db}).WatchHandoffs(payloads, 0)
		if err != nil || result.Fired != 1 || result.Suppressed != 0 {
			t.Fatalf("result = %+v err=%v", result, err)
		}
		events := episodeEvents(t, db)
		if len(events) != 1 {
			t.Fatalf("events = %+v", events)
		}
		if events[0].State != model.HandoffEventPending || events[0].FallbackUsed != model.HandoffFallbackUsers || events[0].NotifyPersonIDs != "person-fallback" {
			t.Fatalf("event = %+v, want pending with fallback users and only person-fallback", events[0])
		}
	})

	t.Run("all fallback users overlap suppresses event", func(t *testing.T) {
		db := newForumDB(t)
		migrateWatcherTables(t, db)
		seedWatcherSettings(t, db)
		seedFallbackUsersConfig(t, db, "person-shared")
		if err := db.Create(&model.UserMap{KitsuID: "person-shared", DiscordID: "discord-shared"}).Error; err != nil {
			t.Fatal(err)
		}
		insertTransition(t, db, "task-lay-1", "s-wip", "s-done")

		payloads := []kitsu.MessagePayload{
			watcherPayload("task-lay-1", "tt-layout", "Layout", "s-done", "Done", "person-shared"),
			watcherPayload("task-comp-1", "tt-comp", "Compositing", "s-wip", "Work In Progress", "person-shared", "person-unlinked"),
		}
		result, err := (HandoffWatcher{DB: db}).WatchHandoffs(payloads, 0)
		if err != nil || result.Fired != 0 || result.Suppressed != 1 {
			t.Fatalf("result = %+v err=%v", result, err)
		}
		events := episodeEvents(t, db)
		if len(events) != 1 {
			t.Fatalf("events = %+v", events)
		}
		if events[0].State != model.HandoffEventSuppressed || events[0].FallbackUsed != model.HandoffFallbackNone || events[0].NotifyPersonIDs != "" {
			t.Fatalf("event = %+v, want suppressed with no fallback and no notify IDs", events[0])
		}
		var decision model.NotificationDecision
		if err := db.Where("signal_kind = ?", "handoff").First(&decision).Error; err != nil {
			t.Fatal(err)
		}
		if decision.Outcome != model.DecisionOutcomeSuppressed || decision.SuppressReason != "assignee_overlap" {
			t.Fatalf("decision = %+v", decision)
		}
	})
}

func TestHandoffWatcherFullOverlapRefireIsIdempotent(t *testing.T) {
	db := newForumDB(t)
	migrateWatcherTables(t, db)
	seedWatcherSettings(t, db)
	seedNoAssigneeConfig(t, db, model.HandoffFallbackAdmin)
	if err := db.Create(&model.UserMap{KitsuID: "person-shared", DiscordID: "discord-shared"}).Error; err != nil {
		t.Fatal(err)
	}
	insertTransition(t, db, "task-lay-1", "s-wip", "s-done")

	payloads := []kitsu.MessagePayload{
		watcherPayload("task-lay-1", "tt-layout", "Layout", "s-done", "Done", "person-shared"),
		watcherPayload("task-comp-1", "tt-comp", "Compositing", "s-wip", "Work In Progress", "person-shared"),
	}
	watcher := HandoffWatcher{DB: db}
	res1, err := watcher.WatchHandoffs(payloads, 0)
	if err != nil || res1.Fired != 0 || res1.Suppressed != 1 {
		t.Fatalf("first watch = %+v err=%v", res1, err)
	}
	res2, err := watcher.WatchHandoffs(payloads, 0)
	if err != nil || res2.Fired != 0 || res2.Suppressed != 0 {
		t.Fatalf("second watch = %+v err=%v, want Fired=0 Suppressed=0", res2, err)
	}
	events := episodeEvents(t, db)
	if len(events) != 1 || events[0].State != model.HandoffEventSuppressed {
		t.Fatalf("events = %+v, want single suppressed event", events)
	}
}

func TestHandoffWatcherEmptySourceAssigneesNoSuppression(t *testing.T) {
	db := newForumDB(t)
	migrateWatcherTables(t, db)
	seedWatcherSettings(t, db)
	seedNoAssigneeConfig(t, db, model.HandoffFallbackAdmin)
	if err := db.Create(&model.UserMap{KitsuID: "person-comp", DiscordID: "discord-comp"}).Error; err != nil {
		t.Fatal(err)
	}
	insertTransition(t, db, "task-lay-1", "s-wip", "s-done")

	payloads := []kitsu.MessagePayload{
		watcherPayload("task-lay-1", "tt-layout", "Layout", "s-done", "Done"),
		watcherPayload("task-comp-1", "tt-comp", "Compositing", "s-wip", "Work In Progress", "person-comp"),
	}
	result, err := (HandoffWatcher{DB: db}).WatchHandoffs(payloads, 0)
	if err != nil || result.Fired != 1 || result.Suppressed != 0 {
		t.Fatalf("result = %+v err=%v", result, err)
	}
	events := episodeEvents(t, db)
	if len(events) != 1 {
		t.Fatalf("events = %+v", events)
	}
	if events[0].State != model.HandoffEventPending || events[0].FallbackUsed != model.HandoffFallbackNone || events[0].NotifyPersonIDs != "person-comp" {
		t.Fatalf("event = %+v, want legacy pending event for person-comp", events[0])
	}
}

func TestHandoffWatcherBotOnlyReceiverUsesLegacyFallback(t *testing.T) {
	db := newForumDB(t)
	migrateWatcherTables(t, db)
	seedWatcherSettings(t, db)
	seedNoAssigneeConfig(t, db, model.HandoffFallbackAdmin)
	insertTransition(t, db, "task-lay-1", "s-wip", "s-done")

	receiver := watcherPayload("task-comp-1", "tt-comp", "Compositing", "s-wip", "Work In Progress")
	receiver.Assignees = []kitsu.Person{{ID: "bot-1", IsBot: true}}
	payloads := []kitsu.MessagePayload{
		watcherPayload("task-lay-1", "tt-layout", "Layout", "s-done", "Done", "person-shared"),
		receiver,
	}
	result, err := (HandoffWatcher{DB: db}).WatchHandoffs(payloads, 0)
	if err != nil || result.Fired != 1 || result.Suppressed != 0 {
		t.Fatalf("result = %+v err=%v", result, err)
	}
	events := episodeEvents(t, db)
	if len(events) != 1 {
		t.Fatalf("events = %+v", events)
	}
	if events[0].State != model.HandoffEventPending || events[0].FallbackUsed != model.HandoffFallbackAdmin || events[0].NotifyPersonIDs != "" {
		t.Fatalf("event = %+v, want legacy admin fallback", events[0])
	}
}

// The production failure of 2026-12-20: the persisted watermark outlived the
// transition rows (pruned and recreated with lower ids), so id > watermark
// matched nothing and a task entering Done wrote no handoff decision at all.
// InitHandoffTransitionWatermark must clamp the stale watermark and the next
// Done entry must fire through the normal watcher path.
func TestHandoffWatcherFiresAfterStaleWatermarkIsClamped(t *testing.T) {
	db := newForumDB(t)
	migrateWatcherTables(t, db)
	if err := db.AutoMigrate(&model.Setting{}); err != nil {
		t.Fatalf("migrate setting: %v", err)
	}
	seedWatcherSettings(t, db)
	if err := db.Create(&model.UserMap{KitsuID: "person-comp", DiscordID: "discord-comp"}).Error; err != nil {
		t.Fatal(err)
	}
	// The only surviving transition row, and a watermark far above it.
	insertTransition(t, db, "task-gone", "s-wip", "s-done")
	if err := model.SaveHandoffTransitionWatermark(db, 41); err != nil {
		t.Fatalf("seed stale watermark: %v", err)
	}

	wm, err := model.InitHandoffTransitionWatermark(db)
	if err != nil {
		t.Fatalf("init watermark: %v", err)
	}
	if wm >= 41 {
		t.Fatalf("watermark = %d, want it clamped below the stale 41", wm)
	}

	// A new done-nature entry after the clamp, as the planner writes it.
	transition := insertTransition(t, db, "task-lay-1", "s-wip", "s-done")
	if transition.ID <= wm {
		t.Fatalf("new transition id %d is not above the clamped watermark %d", transition.ID, wm)
	}
	result, err := (HandoffWatcher{DB: db}).WatchHandoffs(watcherPayloads("s-wip"), wm)
	if err != nil {
		t.Fatalf("watch: %v", err)
	}
	if result.Fired != 1 {
		t.Fatalf("fired = %d, want 1 (watermark %d)", result.Fired, wm)
	}
	if events := episodeEvents(t, db); len(events) != 1 {
		t.Fatalf("events = %+v, want 1", events)
	}
	var decisions int64
	if err := db.Model(&model.NotificationDecision{}).Where("signal_kind = ?", "handoff").Count(&decisions).Error; err != nil {
		t.Fatalf("count decisions: %v", err)
	}
	if decisions == 0 {
		t.Fatal("no handoff decision row written")
	}
}
