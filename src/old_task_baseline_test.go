package main

import (
	"net/http"
	"testing"
	"time"

	"app/src/forum"
	"app/src/model"
)

// oldBaselineTasksFixture is one Layout task (routed as a handoff source) and one
// Compositing task (the forum-routed receiver), both older than the 5-day
// notification window the tests configure.
const oldBaselineTasksFixture = `[{"id":"task-lay-old","updated_at":"2020-01-01T00:00:00","entity_id":"entity-1","task_type_id":"tt-lay","task_status_id":"ts1","project_id":"p1","assignees":[],"last_comment_date":"2020-01-01T00:00:00"},{"id":"task-comp-old","updated_at":"2020-01-01T00:00:00","entity_id":"entity-1","task_type_id":"tt-comp","task_status_id":"ts1","project_id":"p1","assignees":["person-1"],"last_comment_date":"2020-01-01T00:00:00"}]`

// An old task must reach the forum baseline through MakeKitsuResponse and the
// forum poll. Before the fix its payload carried no Project and no TaskType, so
// PollProjects dropped it and the Compositing type was never baselined.
func TestOldTaskReachesForumBaselineThroughPoll(t *testing.T) {
	db := handoffNotifyDB(t, model.HandoffTimingMixed)
	reads := 0
	forumBKitsuMock(t, map[string]string{"p1": oldBaselineTasksFixture}, func(string) (int, string) {
		return http.StatusOK, `[]`
	}, &reads)
	conf := forumBConfig()
	conf.IgnoreMessagesDaysOld = 5

	_, baseline, err := MakeKitsuResponse(conf)
	if err != nil {
		t.Fatalf("poll: %v", err)
	}
	result, err := forum.Poller{DB: db}.PollProjects(baseline)
	if err != nil {
		t.Fatalf("forum poll: %v", err)
	}
	if result.Baselined != 1 {
		t.Fatalf("baselined = %d, want 1 (the routed Compositing type)", result.Baselined)
	}
	seeded, err := model.ForumBaselineExists(db, "p1", "tt-comp")
	if err != nil {
		t.Fatal(err)
	}
	if !seeded {
		t.Fatal("an old Compositing task must be recorded in the forum baseline")
	}
}

// The handoff watcher finds an old receiving task from a MakeKitsuResponse
// payload. Before the fix the receiver had no TaskType and no Entity, so the
// receiver grouping never matched it and the handoff was never recorded.
func TestOldReceiverIsFoundByHandoffWatcher(t *testing.T) {
	db := handoffNotifyDB(t, model.HandoffTimingMixed)
	// The watcher resolves "done" through the studio status policies and records
	// decisions; neither table is in the shared handoff fixture.
	if err := db.AutoMigrate(&model.StudioStatusPolicy{}, &model.NotificationDecision{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.StudioStatusPolicy{StatusID: "s-done", StatusName: "Done", Nature: model.StatusNatureDone}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.StudioTaskRoute{FromTaskTypeID: "tt-lay", FromTaskTypeName: "Layout", NotifyTaskTypeIDs: "tt-comp"}).Error; err != nil {
		t.Fatal(err)
	}
	reads := 0
	forumBKitsuMock(t, map[string]string{"p1": oldBaselineTasksFixture}, func(string) (int, string) {
		return http.StatusOK, `[]`
	}, &reads)
	conf := forumBConfig()
	conf.IgnoreMessagesDaysOld = 5

	_, baseline, err := MakeKitsuResponse(conf)
	if err != nil {
		t.Fatalf("poll: %v", err)
	}
	// The Layout task entered Done in this poll.
	if err := db.Create(&model.ForumTransition{TaskID: "task-lay-old", At: time.Now(), ToStatusID: "s-done"}).Error; err != nil {
		t.Fatal(err)
	}
	result, err := forum.HandoffWatcher{DB: db}.WatchHandoffs(baseline, 0)
	if err != nil {
		t.Fatalf("watch handoffs: %v", err)
	}
	if result.Fired != 1 {
		t.Fatalf("fired = %d, want 1: an old receiving task must be found", result.Fired)
	}
	var count int64
	if err := db.Model(&model.HandoffEvent{}).Where("notify_task_id = ?", "task-comp-old").Count(&count).Error; err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("handoff events for the old receiver = %d, want 1", count)
	}
}
