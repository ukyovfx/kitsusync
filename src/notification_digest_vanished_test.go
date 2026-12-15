package main

import (
	"testing"
	"time"

	"app/src/api/kitsu"
	"app/src/forum"
	"app/src/model"

	"gorm.io/gorm"
)

func forumDigestPayload(projectID, taskID, taskTypeID, statusID string) kitsu.MessagePayload {
	var p kitsu.MessagePayload
	p.Project.Project = kitsu.Project{ID: projectID, Name: "Production"}
	p.Task.Task = kitsu.Task{ID: taskID, ProjectID: projectID, TaskTypeID: taskTypeID, TaskStatusID: statusID}
	p.TaskType.TaskType = kitsu.TaskType{ID: taskTypeID, Name: "Compositing"}
	p.TaskStatus.TaskStatus = kitsu.TaskStatus{ID: statusID, Name: "WFA"}
	p.Entity.Entity = kitsu.Entity{ID: "ent-" + taskID, Name: taskID, ProjectID: projectID}
	p.EntityType.EntityType = kitsu.EntityType{ID: "et-shot", Name: "Shot"}
	p.Parent.Entity = kitsu.Entity{ID: "seq-1", Name: "sq010"}
	return p
}

func TestForumDigestExcludesVanishedTasksAfterSuccessfulFetch(t *testing.T) {
	db := forumDigestDB(t)
	defer closeForumDigestDB(t, db)

	oldResolver := forumDigestReviewerResolver
	// Resolve to the seeded explicit reviewer: an empty resolution now goes
	// to the Guild administrators (three-tier fallback), not the
	// project-wide explicit list this test used to rely on.
	forumDigestReviewerResolver = func(_ *gorm.DB, _, _, _, _, _ string) ([]model.ProjectReviewerTarget, error) {
		return []model.ProjectReviewerTarget{{TargetKind: model.ReviewerTargetUser, DiscordID: "111111111111111111"}}, nil
	}
	t.Cleanup(func() { forumDigestReviewerResolver = oldResolver })

	digestTime := time.Date(2026, 11, 16, 9, 0, 0, 0, jst)
	yesterday := digestTime.AddDate(0, 0, -1)
	project := model.ListProjects(db)[0]
	settings, ok, err := model.LoadProductionForumSettings(db, "p1")
	if err != nil || !ok {
		t.Fatalf("settings: ok=%v err=%v", ok, err)
	}

	// Mark tt-comp baselined and seed two WFA tasks with existing forum posts.
	if err := db.Create(&model.ForumBaseline{ProjectID: "p1", TaskTypeID: "tt-comp", CompletedAt: yesterday, TaskCount: 2}).Error; err != nil {
		t.Fatal(err)
	}
	seedForumDigestTask(t, db, "task-seen", "s-wfa", yesterday)
	seedForumDigestTask(t, db, "task-deleted", "s-wfa", yesterday)

	// Poll 1: successful fetch sees both tasks -> both stay in the morning digest.
	poll1Time := time.Date(2026, 11, 16, 8, 0, 0, 0, time.UTC)
	poller := forum.Poller{
		DB:                 db,
		Now:                func() time.Time { return poll1Time },
		FetchedProductions: map[string]struct{}{"p1": {}},
	}
	if _, err := poller.PollProjects([]kitsu.MessagePayload{
		forumDigestPayload("p1", "task-seen", "tt-comp", "s-wfa"),
		forumDigestPayload("p1", "task-deleted", "tt-comp", "s-wfa"),
	}); err != nil {
		t.Fatalf("poll 1: %v", err)
	}
	recipients, err := forumDigestRecipients(db, project, settings, digestTime)
	if err != nil {
		t.Fatalf("digest after poll 1: %v", err)
	}
	if len(recipients) != 1 || len(recipients[0].Waiting) != 2 {
		t.Fatalf("expected 2 waiting tasks after poll 1, got %#v", recipients)
	}

	// Poll 2: successful fetch only sees task-seen (task-deleted was deleted/moved in Kitsu).
	poll2Time := poll1Time.Add(5 * time.Minute)
	poller.Now = func() time.Time { return poll2Time }
	if _, err := poller.PollProjects([]kitsu.MessagePayload{
		forumDigestPayload("p1", "task-seen", "tt-comp", "s-wfa"),
	}); err != nil {
		t.Fatalf("poll 2: %v", err)
	}
	recipients, err = forumDigestRecipients(db, project, settings, digestTime)
	if err != nil {
		t.Fatalf("digest after poll 2: %v", err)
	}
	if len(recipients) != 1 || len(recipients[0].Waiting) != 1 || recipients[0].Waiting[0].TaskID != "task-seen" {
		t.Fatalf("expected only task-seen in digest after poll 2, got %#v", recipients)
	}
	// Verify the vanished task's ledger row and thread_id were NOT deleted.
	row, err := model.FindForumTaskWithError(db, "task-deleted")
	if err != nil {
		t.Fatalf("expected vanished task row to remain in ledger: %v", err)
	}
	if row.ThreadID == nil || *row.ThreadID != "thread-task-deleted" {
		t.Fatalf("expected vanished task thread_id to remain intact, got %v", row.ThreadID)
	}

	// Poll 3: failed fetch for p1 (not in FetchedProductions, no payloads) -> changes nothing.
	poll3Time := poll2Time.Add(5 * time.Minute)
	poller.Now = func() time.Time { return poll3Time }
	poller.FetchedProductions = map[string]struct{}{}
	if _, err := poller.PollProjects(nil); err != nil {
		t.Fatalf("poll 3: %v", err)
	}
	recipients, err = forumDigestRecipients(db, project, settings, digestTime)
	if err != nil {
		t.Fatalf("digest after failed poll 3: %v", err)
	}
	if len(recipients) != 1 || len(recipients[0].Waiting) != 1 || recipients[0].Waiting[0].TaskID != "task-seen" {
		t.Fatalf("expected failed fetch to keep task-seen in digest, got %#v", recipients)
	}

	// Poll 4: successful fetch for p1 returning 0 tasks -> remaining task also drops out.
	poll4Time := poll3Time.Add(5 * time.Minute)
	poller.Now = func() time.Time { return poll4Time }
	poller.FetchedProductions = map[string]struct{}{"p1": {}}
	if _, err := poller.PollProjects(nil); err != nil {
		t.Fatalf("poll 4: %v", err)
	}
	recipients, err = forumDigestRecipients(db, project, settings, digestTime)
	if err != nil {
		t.Fatalf("digest after empty successful poll 4: %v", err)
	}
	if len(recipients) != 0 {
		t.Fatalf("expected 0 recipients after all tasks vanished, got %#v", recipients)
	}
}
