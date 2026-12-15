package main

import (
	"bytes"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"app/src/api/discord"
	"app/src/model"
	"app/src/setup"
)

// PR #283 の指摘: WFA digest items must be routed to the reviewers of the item's
// own Task Type, including the automatic supervisors the runtime resolver adds.
func TestForumDigestResolvesReviewersPerTaskType(t *testing.T) {
	db := forumDigestDB(t)
	defer closeForumDigestDB(t, db)

	// A second routed Task Type with its own automatic supervisor.
	settings, ok, err := model.LoadProductionForumSettings(db, "p1")
	if err != nil || !ok {
		t.Fatalf("settings: ok=%v err=%v", ok, err)
	}
	settings.Routes = append(settings.Routes, model.ProductionForumRoute{
		ProductionID: "p1", TaskTypeID: "tt-anim", TaskTypeName: "Animation",
		ForumChannelID: "forum-2", ForumChannelName: "Animation",
	})
	settings.Tags = append(settings.Tags,
		model.ProductionForumTag{ProductionID: "p1", ForumChannelID: "forum-2", Role: model.ForumRoleWFA, TagID: "tag-anim-wfa"},
		model.ProductionForumTag{ProductionID: "p1", ForumChannelID: "forum-2", Role: model.ForumRoleRetake, TagID: "tag-anim-retake"},
		model.ProductionForumTag{ProductionID: "p1", ForumChannelID: "forum-2", Role: model.ForumRoleDone, TagID: "tag-anim-done"},
	)
	if err := model.SaveProductionForumSettings(db, settings); err != nil {
		t.Fatalf("save settings: %v", err)
	}

	original := forumDigestReviewerResolver
	t.Cleanup(func() { forumDigestReviewerResolver = original })
	forumDigestReviewerResolver = func(db *gorm.DB, kitsuBaseURL, kitsuToken, discordToken, kitsuProjectID, taskTypeID string) ([]model.ProjectReviewerTarget, error) {
		if taskTypeID == "tt-anim" {
			return []model.ProjectReviewerTarget{{TargetKind: model.ReviewerTargetUser, DiscordID: "333333333333333333"}}, nil
		}
		return []model.ProjectReviewerTarget{{TargetKind: model.ReviewerTargetUser, DiscordID: "111111111111111111"}}, nil
	}

	now := time.Date(2026, 11, 16, 9, 0, 0, 0, jst)
	yesterday := now.AddDate(0, 0, -1)
	seedForumDigestTask(t, db, "task-comp", "s-wfa", yesterday)
	seedForumDigestTask(t, db, "task-anim", "s-wfa", yesterday)
	if err := db.Model(&model.ForumTask{}).Where("task_id = ?", "task-anim").Updates(map[string]interface{}{
		"task_type_id": "tt-anim", "forum_id": "forum-2",
	}).Error; err != nil {
		t.Fatal(err)
	}

	project := model.ListProjects(db)[0]
	recipients, err := forumDigestRecipients(db, project, settings, now)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]forumDigestRecipient{}
	for _, recipient := range recipients {
		byID[recipient.DiscordID] = recipient
	}
	if len(byID["111111111111111111"].Waiting) != 1 || byID["111111111111111111"].Waiting[0].TaskID != "task-comp" {
		t.Fatalf("compositing reviewer queue = %#v", byID["111111111111111111"].Waiting)
	}
	if len(byID["333333333333333333"].Waiting) != 1 || byID["333333333333333333"].Waiting[0].TaskID != "task-anim" {
		t.Fatalf("animation reviewer queue = %#v", byID["333333333333333333"].Waiting)
	}
}

// The digest follows the WFA tiers: a lookup that succeeds with no reviewers
// does not fall back to the project-wide explicit user list (which belongs to
// other Task Types); it goes to the Guild administrators, as the WFA post does.
func TestForumDigestEmptyResolutionDoesNotUseProjectWideExplicitTargets(t *testing.T) {
	db := forumDigestDB(t)
	defer closeForumDigestDB(t, db)
	settings, ok, err := model.LoadProductionForumSettings(db, "p1")
	if err != nil || !ok {
		t.Fatalf("settings: ok=%v err=%v", ok, err)
	}
	original := forumDigestReviewerResolver
	t.Cleanup(func() { forumDigestReviewerResolver = original })
	forumDigestReviewerResolver = func(*gorm.DB, string, string, string, string, string) ([]model.ProjectReviewerTarget, error) {
		return nil, nil
	}
	now := time.Date(2026, 11, 16, 9, 0, 0, 0, jst)
	seedForumDigestTask(t, db, "task-comp", "s-wfa", now.AddDate(0, 0, -1))
	project := model.ListProjects(db)[0]
	recipients, err := forumDigestRecipients(db, project, settings, now)
	if err != nil {
		t.Fatal(err)
	}
	for _, recipient := range recipients {
		if recipient.DiscordID == "111111111111111111" && len(recipient.Waiting) != 0 {
			t.Fatalf("project-wide explicit user received WFA item after empty resolution: %#v", recipient.Waiting)
		}
	}
}

// N1: morning digest WFA section excludes the task's own assignees.
func TestForumDigestWFAExcludesTaskAssignees(t *testing.T) {
	db := forumDigestDB(t)
	defer closeForumDigestDB(t, db)
	settings, ok, err := model.LoadProductionForumSettings(db, "p1")
	if err != nil || !ok {
		t.Fatalf("settings: ok=%v err=%v", ok, err)
	}
	original := forumDigestReviewerResolver
	t.Cleanup(func() { forumDigestReviewerResolver = original })
	forumDigestReviewerResolver = func(db *gorm.DB, kitsuBaseURL, kitsuToken, discordToken, kitsuProjectID, taskTypeID string) ([]model.ProjectReviewerTarget, error) {
		return []model.ProjectReviewerTarget{
			{TargetKind: model.ReviewerTargetUser, DiscordID: "111111111111111111"},
			{TargetKind: model.ReviewerTargetUser, DiscordID: "222222222222222222"},
		}, nil
	}
	oldResolver := discord.UserMapResolver
	discord.UserMapResolver = func(projectID, kitsuPersonID, kitsuName, kitsuEmail string) string {
		if kitsuPersonID == "kitsu-self" {
			return "111111111111111111"
		}
		return ""
	}
	t.Cleanup(func() { discord.UserMapResolver = oldResolver })
	now := time.Date(2026, 11, 16, 9, 0, 0, 0, jst)
	yesterday := now.AddDate(0, 0, -1)
	seedForumDigestTask(t, db, "task-self-wfa", "s-wfa", yesterday, "kitsu-self")

	project := model.ListProjects(db)[0]
	recipients, err := forumDigestRecipients(db, project, settings, now)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]forumDigestRecipient{}
	for _, recipient := range recipients {
		byID[recipient.DiscordID] = recipient
	}
	if len(byID["111111111111111111"].Waiting) != 0 {
		t.Fatalf("self-assigned reviewer got WFA item in digest: %#v", byID["111111111111111111"].Waiting)
	}
	if len(byID["222222222222222222"].Waiting) != 1 || byID["222222222222222222"].Waiting[0].TaskID != "task-self-wfa" {
		t.Fatalf("other reviewer queue = %#v, want task-self-wfa", byID["222222222222222222"].Waiting)
	}
}

// A Task Type reviewed only by a Discord role has no user to DM. The digest
// must take the tier-3 fallback (Guild administrators) instead of reaching
// nobody, the way the WFA post does.
func TestForumDigestRoleOnlyReviewersFallBackToGuildAdmins(t *testing.T) {
	db := forumDigestDB(t)
	defer closeForumDigestDB(t, db)
	settings, ok, err := model.LoadProductionForumSettings(db, "p1")
	if err != nil || !ok {
		t.Fatalf("settings: ok=%v err=%v", ok, err)
	}
	original := forumDigestReviewerResolver
	t.Cleanup(func() { forumDigestReviewerResolver = original })
	forumDigestReviewerResolver = func(*gorm.DB, string, string, string, string, string) ([]model.ProjectReviewerTarget, error) {
		return []model.ProjectReviewerTarget{{TargetKind: model.ReviewerTargetRole, DiscordID: "444444444444444444"}}, nil
	}
	originalAdmins := forumDigestAdminResolver
	t.Cleanup(func() { forumDigestAdminResolver = originalAdmins })
	adminLookups := 0
	forumDigestAdminResolver = func(*gorm.DB, string, string) ([]string, error) {
		adminLookups++
		return []string{"555555555555555555"}, nil
	}

	now := time.Date(2026, 11, 16, 9, 0, 0, 0, jst)
	seedForumDigestTask(t, db, "task-comp", "s-wfa", now.AddDate(0, 0, -1))
	project := model.ListProjects(db)[0]
	recipients, err := forumDigestRecipients(db, project, settings, now)
	if err != nil {
		t.Fatal(err)
	}
	if adminLookups != 1 {
		t.Fatalf("Guild administrator lookups = %d, want 1 for a role-only Task Type", adminLookups)
	}
	byID := map[string]forumDigestRecipient{}
	for _, recipient := range recipients {
		byID[recipient.DiscordID] = recipient
	}
	if len(byID["555555555555555555"].Waiting) != 1 || byID["555555555555555555"].Waiting[0].TaskID != "task-comp" {
		t.Fatalf("Guild administrator queue = %#v, want task-comp", byID["555555555555555555"].Waiting)
	}
	// The role is not a person: it must not become a recipient of its own, and
	// the project-wide explicit user list stays unused after a successful lookup.
	if waiting := byID["444444444444444444"].Waiting; len(waiting) != 0 {
		t.Fatalf("role target became a digest recipient: %#v", waiting)
	}
	if waiting := byID["111111111111111111"].Waiting; len(waiting) != 0 {
		t.Fatalf("project-wide explicit user received the item after a role-only resolution: %#v", waiting)
	}
}

// A failed administrator lookup is the only tier left, so the digest says so
// instead of silently dropping the WFA items.
func TestForumDigestLogsGuildAdminLookupFailure(t *testing.T) {
	db := forumDigestDB(t)
	defer closeForumDigestDB(t, db)
	settings, ok, err := model.LoadProductionForumSettings(db, "p1")
	if err != nil || !ok {
		t.Fatalf("settings: ok=%v err=%v", ok, err)
	}
	original := forumDigestReviewerResolver
	t.Cleanup(func() { forumDigestReviewerResolver = original })
	forumDigestReviewerResolver = func(*gorm.DB, string, string, string, string, string) ([]model.ProjectReviewerTarget, error) {
		return []model.ProjectReviewerTarget{{TargetKind: model.ReviewerTargetRole, DiscordID: "444444444444444444"}}, nil
	}
	originalAdmins := forumDigestAdminResolver
	t.Cleanup(func() { forumDigestAdminResolver = originalAdmins })
	forumDigestAdminResolver = func(*gorm.DB, string, string) ([]string, error) {
		return nil, errors.New("guild directory unavailable")
	}
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })

	now := time.Date(2026, 11, 16, 9, 0, 0, 0, jst)
	seedForumDigestTask(t, db, "task-comp", "s-wfa", now.AddDate(0, 0, -1))
	project := model.ListProjects(db)[0]
	if _, err := forumDigestRecipients(db, project, settings, now); err != nil {
		t.Fatal(err)
	}
	out := logs.String()
	if !strings.Contains(out, "forum_digest_admin_lookup_failed") {
		t.Fatalf("expected the administrator lookup failure in the log, got:\n%s", out)
	}
	for _, want := range []string{"taskTypeID=tt-comp", "productionID=p1"} {
		if !strings.Contains(out, want) {
			t.Fatalf("log line missing %q:\n%s", want, out)
		}
	}
}

var _ = setup.ResolveForumWFAReviewerTargets
