package forum

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"app/src/api/discord"
	"app/src/model"
)

const (
	testReviewerDiscordID = "222222222222222222"
	testReviewerRoleID    = "333333333333333333"
	testAssigneeDiscordID = "444444444444444444"
)

// creationRecipients resolves mentions the way production does: WFA names the
// reviewer chain (one user and one role here), RETAKE/DONE name the assignees,
// and a Kitsu person ID maps to a fixed Discord ID so the exclusion of a
// task's own assignees is observable.
func creationRecipients(db *gorm.DB, reviewers []discord.ReviewerTarget) Recipients {
	return Recipients{
		DB: db,
		ResolveAssignees: func(projectID string, kitsuPersonIDs []string) []string {
			ids := make([]string, 0, len(kitsuPersonIDs))
			for _, id := range kitsuPersonIDs {
				if id == "person-2" {
					ids = append(ids, testReviewerDiscordID)
					continue
				}
				ids = append(ids, testAssigneeDiscordID)
			}
			return ids
		},
		ResolveReviewers: func(projectID, taskTypeID, taskTypeName string) ([]discord.ReviewerTarget, error) {
			return reviewers, nil
		},
	}
}

func reviewerChain() []discord.ReviewerTarget {
	return []discord.ReviewerTarget{
		{Kind: model.ReviewerTargetUser, ID: testReviewerDiscordID},
		{Kind: model.ReviewerTargetRole, ID: testReviewerRoleID},
	}
}

func creationExecutor(t *testing.T, db *gorm.DB, recipients Recipients) (Executor, *fakeDiscord) {
	t.Helper()
	executor, fake := newExecutor(t, db)
	executor.Recipients = nil
	executor.RecipientsWithSuppress = func(taskID string, payload model.ForumPostMessagePayload) ([]string, []string, bool, error) {
		return recipients.ForTaskSignal(taskID, payload)
	}
	return executor, fake
}

// planWFAThread baselines a task in WIP and then moves it to WFA, so the
// planner queues a thread creation and the status signal that follows it.
func planWFAThread(t *testing.T, db *gorm.DB, now time.Time) Planner {
	t.Helper()
	planner := testPlanner(db, now)
	if _, err := planner.PlanTask(taskInput("s-wip", model.ForumRoleWIP), stubCard()); err != nil {
		t.Fatalf("baseline: %v", err)
	}
	planner.Now = now.Add(time.Minute)
	if _, err := planner.PlanTask(taskInput("s-wfa", model.ForumRoleWFA, "person-1"), stubCard()); err != nil {
		t.Fatalf("transition: %v", err)
	}
	return planner
}

func createThreadPayload(t *testing.T, db *gorm.DB) model.ForumCreateThreadPayload {
	t.Helper()
	var row model.ForumOutbox
	if err := db.Where("kind = ?", model.ForumOutboxCreateThread).First(&row).Error; err != nil {
		t.Fatalf("load create row: %v", err)
	}
	var payload model.ForumCreateThreadPayload
	if err := json.Unmarshal([]byte(row.Payload), &payload); err != nil {
		t.Fatalf("decode create payload: %v", err)
	}
	return payload
}

func messageBody(t *testing.T, request recordedRequest) map[string]any {
	t.Helper()
	message, ok := request.Body["message"].(map[string]any)
	if !ok {
		t.Fatalf("request %s carries no message body: %+v", request.Path, request.Body)
	}
	return message
}

func bodyString(body map[string]any, key string) string {
	value, _ := body[key].(string)
	return value
}

func allowedIDs(body map[string]any, key string) []string {
	allowed, _ := body["allowed_mentions"].(map[string]any)
	list, _ := allowed[key].([]any)
	ids := make([]string, 0, len(list))
	for _, entry := range list {
		if id, ok := entry.(string); ok {
			ids = append(ids, id)
		}
	}
	return ids
}

// The card that opens a thread for a WFA transition names the resolved
// reviewers, so the ping is not left to a signal that a status flip inside the
// 30s window can re-derive away.
func TestExecutorCreationCardMentionsWFAReviewers(t *testing.T) {
	db := newForumDB(t)
	seedForumSettings(t, db)
	now := time.Date(2026, 11, 15, 9, 0, 0, 0, time.UTC)
	planner := planWFAThread(t, db, now)
	executor, fake := creationExecutor(t, db, creationRecipients(db, reviewerChain()))
	executor.Now = func() time.Time { return planner.Now.Add(model.ForumMentionWindow) }

	if _, err := executor.Drain(10); err != nil {
		t.Fatalf("Drain: %v", err)
	}
	requests := fake.snapshot()
	if len(requests) != 2 {
		t.Fatalf("requests = %d, want the thread create and the signal: %+v", len(requests), requests)
	}
	message := messageBody(t, requests[0])
	want := "<@" + testReviewerDiscordID + "> <@&" + testReviewerRoleID + ">"
	if content := bodyString(message, "content"); content != want {
		t.Errorf("creation card content = %q, want %q", content, want)
	}
	if got := allowedIDs(message, "users"); !sameIDs(got, []string{testReviewerDiscordID}) {
		t.Errorf("allowed users = %v, want only the reviewer", got)
	}
	if got := allowedIDs(message, "roles"); !sameIDs(got, []string{testReviewerRoleID}) {
		t.Errorf("allowed roles = %v, want only the reviewer role", got)
	}
	if got := allowedIDs(message, "parse"); len(got) != 0 {
		t.Errorf("allowed parse = %v, want no parse entry that could ping @everyone", got)
	}
	payload := createThreadPayload(t, db)
	if !sameIDs(payload.MentionUsers, []string{testReviewerDiscordID}) || !sameIDs(payload.MentionRoles, []string{testReviewerRoleID}) {
		t.Errorf("recorded creation mentions = %v / %v", payload.MentionUsers, payload.MentionRoles)
	}
}

// A reviewer who is also the task's own assignee is excluded from the creation
// card exactly like it is excluded from the status signal.
func TestExecutorCreationCardExcludesOwnAssignees(t *testing.T) {
	db := newForumDB(t)
	seedForumSettings(t, db)
	now := time.Date(2026, 11, 15, 9, 0, 0, 0, time.UTC)
	planner := testPlanner(db, now)
	if _, err := planner.PlanTask(taskInput("s-wip", model.ForumRoleWIP), stubCard()); err != nil {
		t.Fatalf("baseline: %v", err)
	}
	planner.Now = now.Add(time.Minute)
	// person-2 maps to the reviewer's Discord ID, so the only reviewer is the
	// task's own assignee.
	if _, err := planner.PlanTask(taskInput("s-wfa", model.ForumRoleWFA, "person-2"), stubCard()); err != nil {
		t.Fatalf("transition: %v", err)
	}
	executor, fake := creationExecutor(t, db, creationRecipients(db, []discord.ReviewerTarget{
		{Kind: model.ReviewerTargetUser, ID: testReviewerDiscordID},
	}))
	executor.Now = func() time.Time { return planner.Now.Add(model.ForumMentionWindow) }

	if _, err := executor.Drain(10); err != nil {
		t.Fatalf("Drain: %v", err)
	}
	requests := fake.snapshot()
	message := messageBody(t, requests[0])
	if content := bodyString(message, "content"); content != "" {
		t.Errorf("creation card content = %q, want no mention of the task's own assignee", content)
	}
	if got := allowedIDs(message, "users"); len(got) != 0 {
		t.Errorf("allowed users = %v, want none", got)
	}
	if payload := createThreadPayload(t, db); len(payload.MentionUsers)+len(payload.MentionRoles) != 0 {
		t.Errorf("recorded creation mentions = %v / %v, want none", payload.MentionUsers, payload.MentionRoles)
	}
}

// The status signal of the transition that opened the thread still records the
// state, but it does not ping the people the creation card already named.
func TestExecutorStatusSignalDoesNotRepeatCreationCardMentions(t *testing.T) {
	db := newForumDB(t)
	seedForumSettings(t, db)
	now := time.Date(2026, 11, 15, 9, 0, 0, 0, time.UTC)
	planner := planWFAThread(t, db, now)
	executor, fake := creationExecutor(t, db, creationRecipients(db, reviewerChain()))
	executor.Now = func() time.Time { return planner.Now.Add(model.ForumMentionWindow) }

	if _, err := executor.Drain(10); err != nil {
		t.Fatalf("Drain: %v", err)
	}
	requests := fake.snapshot()
	var signal *recordedRequest
	for i := range requests {
		if requests[i].Method == http.MethodPost && strings.HasSuffix(requests[i].Path, "/messages") {
			signal = &requests[i]
		}
	}
	if signal == nil {
		t.Fatalf("no signal posted: %+v", requests)
	}
	if content := bodyString(signal.Body, "content"); content != "" {
		t.Errorf("signal content = %q, want no repeated ping", content)
	}
	if got := allowedIDs(signal.Body, "users"); len(got) != 0 {
		t.Errorf("signal allowed users = %v, want none", got)
	}
	var pending int64
	if err := db.Model(&model.ForumOutbox{}).Where("state = ?", model.ForumOutboxPending).Count(&pending).Error; err != nil {
		t.Fatalf("count pending rows: %v", err)
	}
	if pending != 0 {
		t.Errorf("pending rows = %d, want the signal finished", pending)
	}
}

// A status flip inside the aggregation window is not a duplicate: the later
// signal announces the new status and pings its own recipients (the assignees
// of a RETAKE), even though the creation card named the reviewers.
func TestExecutorStatusFlipInsideWindowStillSignalsNewStatus(t *testing.T) {
	db := newForumDB(t)
	seedForumSettings(t, db)
	now := time.Date(2026, 11, 15, 9, 0, 0, 0, time.UTC)
	planner := planWFAThread(t, db, now)
	executor, fake := creationExecutor(t, db, creationRecipients(db, reviewerChain()))
	executor.Now = func() time.Time { return planner.Now.Add(model.ForumMentionWindow) }
	if _, err := executor.Drain(10); err != nil {
		t.Fatalf("Drain creation: %v", err)
	}

	// WFA -> RETAKE 21s into the 30s window.
	planner.Now = now.Add(time.Minute + 21*time.Second)
	if _, err := planner.PlanTask(taskInput("s-retake", model.ForumRoleRetake, "person-1"), stubCard()); err != nil {
		t.Fatalf("retake: %v", err)
	}
	executor.Now = func() time.Time { return planner.Now.Add(model.ForumMentionWindow) }
	if _, err := executor.Drain(10); err != nil {
		t.Fatalf("Drain signal: %v", err)
	}

	var last map[string]any
	for _, request := range fake.snapshot() {
		if request.Method == http.MethodPost && strings.HasSuffix(request.Path, "/messages") {
			last = request.Body
		}
	}
	if last == nil {
		t.Fatalf("no signal posted after the flip")
	}
	if content := bodyString(last, "content"); content != "<@"+testAssigneeDiscordID+">" {
		t.Errorf("signal content = %q, want the assignee ping of the new status", content)
	}
}

// A recipient resolution failure must not block the thread: the card is posted
// without mentions and the queued signal still delivers the ping once
// resolution recovers.
func TestExecutorCreationCardPostsWithoutMentionsWhenResolutionFails(t *testing.T) {
	db := newForumDB(t)
	seedForumSettings(t, db)
	now := time.Date(2026, 11, 15, 9, 0, 0, 0, time.UTC)
	planner := planWFAThread(t, db, now)
	executor, fake := newExecutor(t, db)
	executor.RecipientsWithSuppress = func(taskID string, payload model.ForumPostMessagePayload) ([]string, []string, bool, error) {
		return nil, nil, false, errors.New("kitsu unavailable")
	}
	executor.Now = func() time.Time { return planner.Now.Add(model.ForumMentionWindow) }

	if _, err := executor.Drain(10); err != nil {
		t.Fatalf("Drain: %v", err)
	}
	task, err := model.FindForumTaskWithError(db, "task-1")
	if err != nil {
		t.Fatalf("load task: %v", err)
	}
	if task.ThreadID == nil || *task.ThreadID != "thread-1" {
		t.Fatalf("thread id = %v, want the thread created despite the failed resolution", task.ThreadID)
	}
	message := messageBody(t, fake.snapshot()[0])
	if content := bodyString(message, "content"); content != "" {
		t.Errorf("creation card content = %q, want no mentions on resolution failure", content)
	}
	if payload := createThreadPayload(t, db); len(payload.MentionUsers)+len(payload.MentionRoles) != 0 {
		t.Errorf("recorded creation mentions = %v / %v, want none", payload.MentionUsers, payload.MentionRoles)
	}

	// The signal retries resolution on its own schedule and pings after all.
	executor.RecipientsWithSuppress = func(taskID string, payload model.ForumPostMessagePayload) ([]string, []string, bool, error) {
		return creationRecipients(db, reviewerChain()).ForTaskSignal(taskID, payload)
	}
	executor.Now = func() time.Time { return planner.Now.Add(model.ForumMentionWindow + time.Minute) }
	if _, err := executor.Drain(10); err != nil {
		t.Fatalf("Drain retry: %v", err)
	}
	var signal map[string]any
	for _, request := range fake.snapshot() {
		if request.Method == http.MethodPost && strings.HasSuffix(request.Path, "/messages") {
			signal = request.Body
		}
	}
	if signal == nil {
		t.Fatalf("the signal never delivered the lost mention")
	}
	if content := bodyString(signal, "content"); !strings.Contains(content, "<@"+testReviewerDiscordID+">") {
		t.Errorf("signal content = %q, want the reviewer ping once resolution recovers", content)
	}
}

// A thread first opened by a RETAKE names the assignees, the same set the
// RETAKE status signal would name: the resolution is shared, not special-cased
// for WFA.
func TestExecutorCreationCardNamesAssigneesForRetake(t *testing.T) {
	db := newForumDB(t)
	seedForumSettings(t, db)
	now := time.Date(2026, 11, 15, 9, 0, 0, 0, time.UTC)
	planner := testPlanner(db, now)
	if _, err := planner.PlanTask(taskInput("s-wip", model.ForumRoleWIP), stubCard()); err != nil {
		t.Fatalf("baseline: %v", err)
	}
	planner.Now = now.Add(time.Minute)
	if _, err := planner.PlanTask(taskInput("s-retake", model.ForumRoleRetake, "person-1"), stubCard()); err != nil {
		t.Fatalf("transition: %v", err)
	}
	executor, fake := creationExecutor(t, db, creationRecipients(db, reviewerChain()))
	executor.Now = func() time.Time { return planner.Now.Add(model.ForumMentionWindow) }

	if _, err := executor.Drain(10); err != nil {
		t.Fatalf("Drain: %v", err)
	}
	requests := fake.snapshot()
	if len(requests) == 0 {
		t.Fatalf("no request sent")
	}
	message := messageBody(t, requests[0])
	if content := bodyString(message, "content"); content != "<@"+testAssigneeDiscordID+">" {
		t.Errorf("creation card content = %q, want the assignee ping", content)
	}
	if got := allowedIDs(message, "users"); !sameIDs(got, []string{testAssigneeDiscordID}) {
		t.Errorf("allowed users = %v, want only the assignee", got)
	}
	if got := allowedIDs(message, "roles"); len(got) != 0 {
		t.Errorf("allowed roles = %v, want none for a RETAKE", got)
	}
}
