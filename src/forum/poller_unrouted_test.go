package forum

import (
	"encoding/json"
	"testing"
	"time"

	"app/src/api/kitsu"
	"app/src/model"
)

// An unrouted Task Type whose task sits in a notification-worthy status is
// reported once, so the owner can be told the type is in use but has no forum.
func TestPollProjectsReportsUnroutedTaskTypesWithTriggerTasks(t *testing.T) {
	db := newForumDB(t)
	if err := model.SaveProductionForumSettings(db, testSettings()); err != nil {
		t.Fatalf("seed settings: %v", err)
	}
	now := time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)
	poller := Poller{
		DB:         db,
		Now:        func() time.Time { return now },
		Policies:   testPolicies(),
		RenderCard: func(kitsu.MessagePayload) (json.RawMessage, error) { return stubCard()() },
	}

	wfa := payload("task-anim-1", "tt-anim")
	wfa.TaskStatus.ID = "s-wfa"
	done := payload("task-anim-2", "tt-anim")
	done.TaskStatus.ID = "s-done"
	wip := payload("task-sim-1", "tt-sim")
	wip.TaskStatus.ID = "s-wip"
	routed := payload("task-comp-1", "tt-comp")
	routed.TaskStatus.ID = "s-wfa"

	result, err := poller.PollProjects([]kitsu.MessagePayload{wfa, done, wip, routed})
	if err != nil {
		t.Fatalf("poll: %v", err)
	}
	if len(result.UnroutedTaskTypes) != 1 {
		t.Fatalf("unrouted task types = %+v, want only tt-anim", result.UnroutedTaskTypes)
	}
	got := result.UnroutedTaskTypes[0]
	if got.ProductionID != "prod-1" || got.TaskTypeID != "tt-anim" || got.TaskTypeName != "tt-anim" {
		t.Fatalf("sighting = %+v, want prod-1/tt-anim", got)
	}
}

// A Task Type with no tasks at all must stay silent: its absence from the poll
// is not evidence that anyone is working with it.
func TestPollProjectsStaysSilentForUnroutedTaskTypesWithoutTriggerTasks(t *testing.T) {
	db := newForumDB(t)
	if err := model.SaveProductionForumSettings(db, testSettings()); err != nil {
		t.Fatalf("seed settings: %v", err)
	}
	now := time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)
	poller := Poller{
		DB:         db,
		Now:        func() time.Time { return now },
		Policies:   testPolicies(),
		RenderCard: func(kitsu.MessagePayload) (json.RawMessage, error) { return stubCard()() },
	}

	wip := payload("task-anim-1", "tt-anim")
	wip.TaskStatus.ID = "s-wip"

	result, err := poller.PollProjects([]kitsu.MessagePayload{wip})
	if err != nil {
		t.Fatalf("poll: %v", err)
	}
	if len(result.UnroutedTaskTypes) != 0 {
		t.Fatalf("unrouted task types = %+v, want none for a wip-only unrouted type", result.UnroutedTaskTypes)
	}
}
