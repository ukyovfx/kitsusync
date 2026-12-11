package forum

import (
	"testing"

	"gorm.io/gorm"

	"app/src/api/discord"
	"app/src/model"
)

// commentRecipients builds a Recipients with fixed resolvers so the comment
// intent can be checked without the Discord wiring.
func commentRecipients(db *gorm.DB) Recipients {
	return Recipients{
		DB: db,
		ResolveAssignees: func(projectID string, kitsuPersonIDs []string) []string {
			ids := make([]string, 0, len(kitsuPersonIDs))
			for _, id := range kitsuPersonIDs {
				ids = append(ids, "d-"+id)
			}
			return ids
		},
		ResolveReviewers: func(projectID, taskTypeID, taskTypeName string) ([]discord.ReviewerTarget, error) {
			return []discord.ReviewerTarget{{Kind: model.ReviewerTargetUser, ID: "d-reviewer"}}, nil
		},
	}
}

func seedRecipientTask(t *testing.T, db *gorm.DB, assignees ...string) {
	t.Helper()
	threadID := "thread-1"
	row := model.ForumTask{
		TaskID:      "task-1",
		ProjectID:   "prod-1",
		TaskTypeID:  "tt-comp",
		StatusID:    "s-wfa",
		AssigneeIDs: encodeIDs(model.NormalizeForumAssigneeIDs(assignees)),
		ThreadID:    &threadID,
		ForumID:     "forum-1",
	}
	if err := db.Create(&row).Error; err != nil {
		t.Fatalf("seed task: %v", err)
	}
}

func TestRecipientsCommentIntentMentionsOnly(t *testing.T) {
	db := newForumDB(t)
	seedRecipientTask(t, db, "person-1", "person-2")

	users, roles, err := commentRecipients(db).ForTask("task-1", model.ForumPostMessagePayload{
		Intent:   model.ForumIntentComment,
		Mentions: []string{"person-9"},
	})
	if err != nil {
		t.Fatalf("ForTask: %v", err)
	}
	if len(roles) != 0 {
		t.Errorf("comment intent must not mention roles: %v", roles)
	}
	want := []string{"d-person-9"}
	if len(users) != len(want) {
		t.Fatalf("users = %v, want %v", users, want)
	}
	for i := range want {
		if users[i] != want[i] {
			t.Fatalf("users = %v, want %v", users, want)
		}
	}
}

func TestRecipientsCommentIntentSkipsAssigneesWhenDisabled(t *testing.T) {
	db := newForumDB(t)
	seedRecipientTask(t, db, "person-1")

	users, _, err := commentRecipients(db).ForTask("task-1", model.ForumPostMessagePayload{
		Intent:   model.ForumIntentComment,
		Mentions: []string{"person-9"},
	})
	if err != nil {
		t.Fatalf("ForTask: %v", err)
	}
	if len(users) != 1 || users[0] != "d-person-9" {
		t.Fatalf("users = %v, want only the mentioned person", users)
	}
}

func TestRecipientsCommentIntentDeduplicatesOverlap(t *testing.T) {
	db := newForumDB(t)
	seedRecipientTask(t, db, "person-9")

	users, _, err := commentRecipients(db).ForTask("task-1", model.ForumPostMessagePayload{
		Intent:   model.ForumIntentComment,
		Mentions: []string{"person-9"},
	})
	if err != nil {
		t.Fatalf("ForTask: %v", err)
	}
	if len(users) != 1 {
		t.Fatalf("users = %v, want one entry for the overlapping person", users)
	}
}

// wfaRecipients builds a Recipients whose reviewer chain is empty, so the
// WFA admin fallback decides the outcome.
func wfaRecipients(db *gorm.DB, admins []string, adminCalls *int) Recipients {
	return Recipients{
		DB: db,
		ResolveReviewers: func(projectID, taskTypeID, taskTypeName string) ([]discord.ReviewerTarget, error) {
			return nil, nil
		},
		ResolveAdmins: func(projectID string) ([]string, error) {
			if adminCalls != nil {
				*adminCalls++
			}
			return admins, nil
		},
		TaskTypeName: func(taskTypeID string) string { return "Compositing" },
	}
}

// Core v2 §8.3 condition 1: a WFA signal whose reviewer chain (reviewer,
// then department supervisor) resolves to nobody is delivered to the
// guild administrators instead of being dropped, and the miss lands in
// the exception queue as recipient_unresolved.
func TestRecipientsWFAFallsBackToAdminsWhenReviewerChainEmpty(t *testing.T) {
	db := newForumDB(t)
	seedRecipientTask(t, db, "person-1")

	users, roles, err := wfaRecipients(db, []string{"d-admin-1", "d-admin-2"}, nil).
		ForTask("task-1", model.ForumPostMessagePayload{Intent: model.ForumIntentStatusWFA})
	if err != nil {
		t.Fatalf("ForTask: %v", err)
	}
	if len(users) != 2 || users[0] != "d-admin-1" || users[1] != "d-admin-2" {
		t.Fatalf("users = %v, want the guild administrators", users)
	}
	if len(roles) != 0 {
		t.Fatalf("roles = %v, want none", roles)
	}
	var decisions []model.NotificationDecision
	if err := db.Find(&decisions).Error; err != nil {
		t.Fatalf("decisions: %v", err)
	}
	if len(decisions) != 1 || decisions[0].RuleID != "status.review.admin_fallback" {
		t.Fatalf("decisions = %+v, want the admin fallback recorded", decisions)
	}
}

// A resolved reviewer chain never touches the admin fallback.
func TestRecipientsWFAUsesReviewersWithoutFallback(t *testing.T) {
	db := newForumDB(t)
	seedRecipientTask(t, db, "person-1")
	adminCalls := 0
	recipients := wfaRecipients(db, []string{"d-admin-1"}, &adminCalls)
	recipients.ResolveAssignees = func(projectID string, ids []string) []string {
		out := make([]string, len(ids))
		for i, id := range ids {
			out[i] = "d-" + id
		}
		return out
	}
	recipients.ResolveReviewers = func(projectID, taskTypeID, taskTypeName string) ([]discord.ReviewerTarget, error) {
		return []discord.ReviewerTarget{{Kind: model.ReviewerTargetUser, ID: "d-reviewer"}}, nil
	}

	users, _, err := recipients.ForTask("task-1", model.ForumPostMessagePayload{Intent: model.ForumIntentStatusWFA})
	if err != nil {
		t.Fatalf("ForTask: %v", err)
	}
	if len(users) != 1 || users[0] != "d-reviewer" {
		t.Fatalf("users = %v, want the reviewer", users)
	}
	if adminCalls != 0 {
		t.Errorf("admin resolver called %d times, want 0", adminCalls)
	}
}

// When no administrator can be resolved either, the signal stays
// recipient-less (the executor cancels it as before).
func TestRecipientsWFAFallbackWithoutAdmins(t *testing.T) {
	db := newForumDB(t)
	seedRecipientTask(t, db, "person-1")

	users, roles, err := wfaRecipients(db, nil, nil).
		ForTask("task-1", model.ForumPostMessagePayload{Intent: model.ForumIntentStatusWFA})
	if err != nil {
		t.Fatalf("ForTask: %v", err)
	}
	if len(users) != 0 || len(roles) != 0 {
		t.Fatalf("users=%v roles=%v, want both empty", users, roles)
	}
}

// N1: WFA reviewer targets must exclude the task's own assignees, and if no
// reviewer remains the signal is recorded without mentions (no admin fallback).
func TestRecipientsWFAExcludesTaskAssigneesWithoutAdminFallback(t *testing.T) {
	db := newForumDB(t)
	seedRecipientTask(t, db, "person-1")
	adminCalls := 0
	recipients := wfaRecipients(db, []string{"d-admin-1"}, &adminCalls)
	recipients.ResolveAssignees = func(projectID string, ids []string) []string {
		out := make([]string, len(ids))
		for i, id := range ids {
			out[i] = "d-" + id
		}
		return out
	}

	// 1. Mixed reviewers: assignee d-person-1 is excluded, d-reviewer stays.
	recipients.ResolveReviewers = func(projectID, taskTypeID, taskTypeName string) ([]discord.ReviewerTarget, error) {
		return []discord.ReviewerTarget{
			{Kind: model.ReviewerTargetUser, ID: "d-person-1"},
			{Kind: model.ReviewerTargetUser, ID: "d-reviewer"},
		}, nil
	}
	users, roles, suppress, err := recipients.ForTaskSignal("task-1", model.ForumPostMessagePayload{Intent: model.ForumIntentStatusWFA})
	if err != nil {
		t.Fatalf("ForTaskSignal (mixed): %v", err)
	}
	if suppress || len(roles) != 0 || len(users) != 1 || users[0] != "d-reviewer" {
		t.Fatalf("mixed: users=%v roles=%v suppress=%v, want [d-reviewer] false", users, roles, suppress)
	}
	if adminCalls != 0 {
		t.Errorf("adminCalls = %d, want 0", adminCalls)
	}

	// 2. Sole reviewer is the task's assignee: no reviewer remains, suppress=true, no admin fallback.
	recipients.ResolveReviewers = func(projectID, taskTypeID, taskTypeName string) ([]discord.ReviewerTarget, error) {
		return []discord.ReviewerTarget{
			{Kind: model.ReviewerTargetUser, ID: "d-person-1"},
		}, nil
	}
	users, roles, suppress, err = recipients.ForTaskSignal("task-1", model.ForumPostMessagePayload{Intent: model.ForumIntentStatusWFA})
	if err != nil {
		t.Fatalf("ForTaskSignal (sole self): %v", err)
	}
	if !suppress || len(users) != 0 || len(roles) != 0 {
		t.Fatalf("sole self: users=%v roles=%v suppress=%v, want empty + suppress=true", users, roles, suppress)
	}
	if adminCalls != 0 {
		t.Errorf("adminCalls = %d, want 0 (no admin fallback substitution)", adminCalls)
	}
}
