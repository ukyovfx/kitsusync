package model

import (
	"encoding/json"
	"testing"
	"time"
)

func TestSaveProductionForumSettingsRequeuesFailedCreationsAndCountClears(t *testing.T) {
	db := newForumSettingsTestDB(t)
	if err := db.AutoMigrate(&ForumTask{}, &ForumOutbox{}); err != nil {
		t.Fatalf("migrate forum ledger: %v", err)
	}

	settings := completeForumSettings()
	if err := SaveProductionForumSettings(db, settings); err != nil {
		t.Fatalf("initial save: %v", err)
	}

	task := ForumTask{
		TaskID:           "task-failed-1",
		ProjectID:        settings.Config.ProductionID,
		TaskTypeID:       settings.Routes[0].TaskTypeID,
		Title:            "SH010 Animation",
		StatusID:         "s-wfa",
		ThreadGeneration: 0,
	}
	if err := db.Create(&task).Error; err != nil {
		t.Fatalf("create task: %v", err)
	}
	origPayload, _ := json.Marshal(ForumCreateThreadPayload{
		ForumID: "old-broken-forum",
		Name:    task.Title,
		Role:    ForumRoleWFA,
	})
	finished := time.Now().UTC()
	outbox := ForumOutbox{
		TaskID:         task.TaskID,
		Kind:           ForumOutboxCreateThread,
		DedupeKey:      ForumCreateThreadDedupeKey(task.TaskID, 0),
		Payload:        string(origPayload),
		State:          ForumOutboxFailed,
		Attempts:       3,
		LastErrorClass: "invalid_request",
		Note:           "400 Bad Request",
		FinishedAt:     &finished,
	}
	if err := db.Create(&outbox).Error; err != nil {
		t.Fatalf("create failed outbox: %v", err)
	}

	count, err := CountFailedForumThreadCreations(db)
	if err != nil || count != 1 {
		t.Fatalf("CountFailedForumThreadCreations before save = %d (err=%v), want 1", count, err)
	}

	// Update route forum channel and save settings -> failed creation is re-queued.
	oldForumID := settings.Routes[0].ForumChannelID
	settings.Routes[0].ForumChannelID = "forum-fixed-99"
	for i := range settings.Tags {
		if settings.Tags[i].ForumChannelID == oldForumID {
			settings.Tags[i].ForumChannelID = "forum-fixed-99"
		}
	}
	if err := SaveProductionForumSettings(db, settings); err != nil {
		t.Fatalf("resave forum settings: %v", err)
	}

	countAfter, err := CountFailedForumThreadCreations(db)
	if err != nil || countAfter != 0 {
		t.Fatalf("CountFailedForumThreadCreations after save = %d (err=%v), want 0", countAfter, err)
	}

	var refreshed ForumOutbox
	if err := db.First(&refreshed, outbox.ID).Error; err != nil {
		t.Fatalf("load refreshed outbox: %v", err)
	}
	if refreshed.State != ForumOutboxPending || refreshed.Attempts != 0 {
		t.Fatalf("refreshed outbox = state:%q attempts:%d, want pending/0", refreshed.State, refreshed.Attempts)
	}
	var refreshedPayload ForumCreateThreadPayload
	if err := json.Unmarshal([]byte(refreshed.Payload), &refreshedPayload); err != nil {
		t.Fatalf("unmarshal refreshed payload: %v", err)
	}
	if refreshedPayload.ForumID != "forum-fixed-99" {
		t.Fatalf("refreshed ForumID = %q, want forum-fixed-99", refreshedPayload.ForumID)
	}
}
