package main

import (
	"testing"

	"app/src/api/discord"
	"app/src/model"
	"app/src/utils/config"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func openForumRecipientsTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(
		&model.ProductionForumConfig{},
		&model.ProductionForumRoute{},
		&model.ProductionForumStatusRole{},
		&model.ProductionForumTag{},
		&model.ForumBaseline{},
		&model.ForumTask{},
		&model.NotificationDecision{},
	); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		sqlDB, err := db.DB()
		if err == nil {
			_ = sqlDB.Close()
		}
	})
	return db
}

func TestForumAdminDiscordIDs(t *testing.T) {
	db := openForumRecipientsTestDB(t)

	// Missing forum settings -> nil, nil.
	admins, err := forumAdminDiscordIDs(db, "bot-token", "p-missing")
	if err != nil || len(admins) != 0 {
		t.Fatalf("missing settings: got (%v, %v), want (nil, nil)", admins, err)
	}

	// Settings present with empty guild ID -> nil, nil.
	if err := db.Create(&model.ProductionForumConfig{
		ProductionID: "p-empty-guild",
		GuildID:      "",
	}).Error; err != nil {
		t.Fatal(err)
	}
	admins, err = forumAdminDiscordIDs(db, "bot-token", "p-empty-guild")
	if err != nil || len(admins) != 0 {
		t.Fatalf("empty guild ID: got (%v, %v), want (nil, nil)", admins, err)
	}

	// Settings present with valid guild ID, cold guild directory cache -> nil, nil.
	if err := db.Create(&model.ProductionForumConfig{
		ProductionID: "p-cold-cache",
		GuildID:      "987654321098765432",
	}).Error; err != nil {
		t.Fatal(err)
	}
	admins, err = forumAdminDiscordIDs(db, "bot-token", "p-cold-cache")
	if err != nil || len(admins) != 0 {
		t.Fatalf("cold guild cache: got (%v, %v), want (nil, nil)", admins, err)
	}
}

func TestForumTaskTypeName(t *testing.T) {
	db := openForumRecipientsTestDB(t)

	if got := forumTaskTypeName(db, "tt-unknown"); got != "" {
		t.Fatalf("unknown task type: got %q, want empty", got)
	}

	if err := db.Create(&model.ProductionForumRoute{
		ProductionID:   "p1",
		TaskTypeID:     "tt-comp",
		TaskTypeName:   "Compositing",
		ForumChannelID: "forum-1",
	}).Error; err != nil {
		t.Fatal(err)
	}

	if got := forumTaskTypeName(db, "tt-comp"); got != "Compositing" {
		t.Fatalf("known task type: got %q, want %q", got, "Compositing")
	}
}

func TestForumRecipientsWiresAdminFallbackAndTaskTypeName(t *testing.T) {
	db := openForumRecipientsTestDB(t)
	if err := model.SaveProductionForumSettings(db, model.ProductionForumSettings{
		Config: model.ProductionForumConfig{ProductionID: "p1", GuildID: "987654321098765432"},
		Routes: []model.ProductionForumRoute{{
			ProductionID:   "p1",
			TaskTypeID:     "tt-comp",
			TaskTypeName:   "Compositing",
			ForumChannelID: "forum-1",
		}},
		StatusRoles: []model.ProductionForumStatusRole{
			{ProductionID: "p1", StatusID: "s-wfa", StatusName: "WFA", Role: model.ForumRoleWFA},
			{ProductionID: "p1", StatusID: "s-retake", StatusName: "Retake", Role: model.ForumRoleRetake},
			{ProductionID: "p1", StatusID: "s-done", StatusName: "Done", Role: model.ForumRoleDone},
		},
		Tags: []model.ProductionForumTag{
			{ProductionID: "p1", ForumChannelID: "forum-1", Role: model.ForumRoleWFA, TagID: "tag-wfa"},
			{ProductionID: "p1", ForumChannelID: "forum-1", Role: model.ForumRoleRetake, TagID: "tag-retake"},
			{ProductionID: "p1", ForumChannelID: "forum-1", Role: model.ForumRoleDone, TagID: "tag-done"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.ForumTask{
		TaskID:     "task-1",
		ProjectID:  "p1",
		TaskTypeID: "tt-comp",
		Title:      "sh001 / Comp",
		StatusID:   "s-wfa",
	}).Error; err != nil {
		t.Fatal(err)
	}

	recipients := forumRecipients(db, config.Config{}, "bot-token")
	if recipients.ResolveAdmins == nil {
		t.Fatal("ResolveAdmins is nil; WFA admin fallback is unwired")
	}
	if recipients.TaskTypeName == nil {
		t.Fatal("TaskTypeName is nil; decision log task type name is unwired")
	}
	if got := recipients.TaskTypeName("tt-comp"); got != "Compositing" {
		t.Fatalf("TaskTypeName(tt-comp) = %q, want %q", got, "Compositing")
	}

	// Isolate the fallback path by returning no reviewers; ForTask must enter
	// adminFallback and record the status.review.admin_fallback decision.
	recipients.ResolveReviewers = func(projectID, taskTypeID, taskTypeName string) ([]discord.ReviewerTarget, error) {
		return nil, nil
	}
	users, roles, err := recipients.ForTask("task-1", model.ForumPostMessagePayload{
		Intent: model.ForumIntentStatusWFA,
	})
	if err != nil || len(users) != 0 || len(roles) != 0 {
		t.Fatalf("ForTask cold cache: got (%v, %v, %v), want (nil, nil, nil)", users, roles, err)
	}

	var decision model.NotificationDecision
	if err := db.Where("task_id = ? AND rule_id = ?", "task-1", "status.review.admin_fallback").First(&decision).Error; err != nil {
		t.Fatalf("expected status.review.admin_fallback decision to be recorded: %v", err)
	}
	if decision.TaskTypeName != "Compositing" {
		t.Fatalf("decision.TaskTypeName = %q, want %q", decision.TaskTypeName, "Compositing")
	}
}
