package main

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"app/src/api/discord"
	"app/src/model"
	"app/src/setup"
	"app/src/utils/config"

	gookitslog "github.com/gookit/slog"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func opsAlertTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.AutoMigrate(&model.Project{}, &model.Setting{}); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestOpsAlertDeliveryRouting(t *testing.T) {
	t.Setenv("DISCORD_WEBHOOK_URL", "")
	db := opsAlertTestDB(t)
	project := model.Project{KitsuProjectID: "p1", Name: "Test Prod", Language: "en"}

	oldChannel := sendOpsChannelMessage
	oldWebhook := sendOpsWebhookMessage
	t.Cleanup(func() {
		sendOpsChannelMessage = oldChannel
		sendOpsWebhookMessage = oldWebhook
	})

	var channelCalls, webhookCalls int
	var lastChannelToken, lastChannelID string
	sendOpsChannelMessage = func(botToken, channelID string, payload discord.Payload) discord.SendResult {
		channelCalls++
		lastChannelToken = botToken
		lastChannelID = channelID
		return discord.SendResult{MessageID: "chan-msg-1"}
	}
	sendOpsWebhookMessage = func(payload discord.Payload, webhookURL, threadID, threadName string) discord.SendResult {
		webhookCalls++
		return discord.SendResult{MessageID: "wh-msg-1"}
	}

	var conf config.Config
	conf.Discord.BotToken = "bot-tok-1"

	// 1. Channel set, webhook unset -> channel only.
	if err := model.SetSettingWithError(db, setup.AppOpsAlertChannelIDSettingKey, "111222333444555666"); err != nil {
		t.Fatal(err)
	}
	notifyProductionStall(conf, db, project, 3)
	if channelCalls != 1 || webhookCalls != 0 {
		t.Fatalf("channel-only: channelCalls=%d webhookCalls=%d, want 1/0", channelCalls, webhookCalls)
	}
	if lastChannelToken != "bot-tok-1" || lastChannelID != "111222333444555666" {
		t.Fatalf("channel args = (%q, %q)", lastChannelToken, lastChannelID)
	}

	// 2. Channel set AND webhook set -> both receive alert.
	conf.Discord.WebhookURL = "https://discord.com/api/webhooks/123456789/ops-token"
	notifyProductionFetchFailure(conf, db, project, 3)
	if channelCalls != 2 || webhookCalls != 1 {
		t.Fatalf("both configured: channelCalls=%d webhookCalls=%d, want 2/1", channelCalls, webhookCalls)
	}

	// 3. Channel unset, webhook set -> webhook-only fallback.
	if err := model.DeleteSettingWithError(db, setup.AppOpsAlertChannelIDSettingKey); err != nil {
		t.Fatal(err)
	}
	notifyProductionMissing(conf, db, project)
	if channelCalls != 2 || webhookCalls != 2 {
		t.Fatalf("webhook-only: channelCalls=%d webhookCalls=%d, want 2/2", channelCalls, webhookCalls)
	}

	// 4. Channel send failure logs error without crashing and still delivers webhook.
	if err := model.SetSettingWithError(db, setup.AppOpsAlertChannelIDSettingKey, "111222333444555666"); err != nil {
		t.Fatal(err)
	}
	sendOpsChannelMessage = func(botToken, channelID string, payload discord.Payload) discord.SendResult {
		channelCalls++
		return discord.SendResult{FailureCategory: "permission_denied"}
	}
	var logs bytes.Buffer
	prevOut := gookitslog.Std().Output
	gookitslog.Std().Output = &logs
	t.Cleanup(func() { gookitslog.Std().Output = prevOut })

	notifyProductionStall(conf, db, project, 3)
	if channelCalls != 3 || webhookCalls != 3 {
		t.Fatalf("channel-failure + webhook: channelCalls=%d webhookCalls=%d, want 3/3", channelCalls, webhookCalls)
	}
	if !strings.Contains(logs.String(), "production_stall_notify_failed") || !strings.Contains(logs.String(), "destination channel") {
		t.Fatalf("expected channel failure log, got: %s", logs.String())
	}
}

func TestOpsAlertNoDestinationDoesNotRearmAcrossPolls(t *testing.T) {
	t.Setenv("DISCORD_WEBHOOK_URL", "")
	db := opsAlertTestDB(t)
	project := model.Project{KitsuProjectID: "p1", Name: "Test Prod", Language: "en"}

	oldFailed := lastPollFailedProjects
	t.Cleanup(func() { lastPollFailedProjects = oldFailed })
	lastPollFailedProjects = map[string]struct{}{"p1": {}}

	stats := &setup.RuntimeStats{}
	oldStats := setup.Stats
	setup.Stats = stats
	t.Cleanup(func() { setup.Stats = oldStats })

	var logs bytes.Buffer
	prevOut := gookitslog.Std().Output
	gookitslog.Std().Output = &logs
	t.Cleanup(func() { gookitslog.Std().Output = prevOut })

	var conf config.Config
	for i := 0; i < 8; i++ {
		recordProductionFetchFailureIfFailed(conf, db, project)
	}
	if n := strings.Count(logs.String(), "production_fetch_failure_no_ops_channel"); n != 1 {
		t.Fatalf("no-destination warning logged %d times over 8 polls, want 1; logs: %s", n, logs.String())
	}
	if !stats.ProductionPollStats()["p1"].FetchFailureNotified {
		t.Fatal("fetch-failure flag was re-armed although no destination is configured")
	}
}

func TestOpsAlertFailedSendRetriesAreBounded(t *testing.T) {
	t.Setenv("DISCORD_WEBHOOK_URL", "")
	db := opsAlertTestDB(t)
	project := model.Project{KitsuProjectID: "p1", Name: "Test Prod", Language: "en"}
	if err := model.SetSettingWithError(db, setup.AppOpsAlertChannelIDSettingKey, "111222333444555666"); err != nil {
		t.Fatal(err)
	}

	oldChannel := sendOpsChannelMessage
	t.Cleanup(func() { sendOpsChannelMessage = oldChannel })
	calls := 0
	sendOpsChannelMessage = func(botToken, channelID string, payload discord.Payload) discord.SendResult {
		calls++
		return discord.SendResult{FailureCategory: "permission_denied"}
	}

	oldFailed := lastPollFailedProjects
	t.Cleanup(func() { lastPollFailedProjects = oldFailed })
	lastPollFailedProjects = map[string]struct{}{"p1": {}}

	stats := &setup.RuntimeStats{}
	oldStats := setup.Stats
	setup.Stats = stats
	t.Cleanup(func() { setup.Stats = oldStats })

	var conf config.Config
	for i := 0; i < setup.MaxOpsAlertRetries+10; i++ {
		recordProductionFetchFailureIfFailed(conf, db, project)
	}
	if calls != setup.MaxOpsAlertRetries {
		t.Fatalf("send attempts = %d, want %d", calls, setup.MaxOpsAlertRetries)
	}
}

func TestOpsAlertDeliveryRoutingDM(t *testing.T) {
	t.Setenv("DISCORD_WEBHOOK_URL", "")
	db := opsAlertTestDB(t)
	project := model.Project{KitsuProjectID: "p1", Name: "Test Prod", Language: "en"}

	oldChannel := sendOpsChannelMessage
	oldWebhook := sendOpsWebhookMessage
	oldOpenDM := openOpsDMChannel
	oldSendDM := sendOpsDMMessage
	t.Cleanup(func() {
		sendOpsChannelMessage = oldChannel
		sendOpsWebhookMessage = oldWebhook
		openOpsDMChannel = oldOpenDM
		sendOpsDMMessage = oldSendDM
	})

	var dmOpenCalls, dmSendCalls int
	var lastDMToken, lastDMUserID, lastDMChannelID string
	sendOpsChannelMessage = func(botToken, channelID string, payload discord.Payload) discord.SendResult {
		return discord.SendResult{MessageID: "chan-msg-1"}
	}
	sendOpsWebhookMessage = func(payload discord.Payload, webhookURL, threadID, threadName string) discord.SendResult {
		return discord.SendResult{MessageID: "wh-msg-1"}
	}
	openOpsDMChannel = func(botToken, recipientID string) (string, error) {
		dmOpenCalls++
		lastDMToken = botToken
		lastDMUserID = recipientID
		return "dm-chan-1", nil
	}
	sendOpsDMMessage = func(botToken, dmChannelID string, payload discord.Payload) discord.SendResult {
		dmSendCalls++
		lastDMChannelID = dmChannelID
		return discord.SendResult{MessageID: "dm-msg-1"}
	}

	var conf config.Config
	conf.Discord.BotToken = "bot-tok-1"

	// 1. No destination configured -> returns false, no DM calls.
	var logs bytes.Buffer
	prevOut := gookitslog.Std().Output
	gookitslog.Std().Output = &logs
	t.Cleanup(func() { gookitslog.Std().Output = prevOut })

	spec := opsAlertSpec{
		noDestErrClass: "ops_alert_destination_missing",
		noDestMsg:      "ops_alert_no_dest",
		failErrClass:   "ops_alert_send_failed",
		failMsg:        "ops_alert_send_failed",
		okErrClass:     "ops_alert_sent",
		okMsg:          "ops_alert_sent",
		extraKey:       "extra",
		extraVal:       1,
	}
	if ok := sendOpsAlert(conf, db, project, func(lang string) discord.Payload { return discord.Payload{Content: "alert"} }, spec); ok {
		t.Fatal("expected sendOpsAlert = false when no destination is configured")
	}
	if dmOpenCalls != 0 || dmSendCalls != 0 {
		t.Fatalf("no-dest: dmOpenCalls=%d dmSendCalls=%d, want 0/0", dmOpenCalls, dmSendCalls)
	}
	if !strings.Contains(logs.String(), "ops_alert_no_dest") {
		t.Fatalf("expected no-dest log, got: %s", logs.String())
	}

	// 2. DM user set, channel & webhook unset -> DM succeeds.
	if err := model.SetSettingWithError(db, setup.AppOpsAlertDMUserIDSettingKey, "777888999000111222"); err != nil {
		t.Fatal(err)
	}
	logs.Reset()
	if ok := sendOpsAlert(conf, db, project, func(lang string) discord.Payload { return discord.Payload{Content: "alert"} }, spec); !ok {
		t.Fatal("expected sendOpsAlert = true when DM succeeds")
	}
	if dmOpenCalls != 1 || dmSendCalls != 1 {
		t.Fatalf("dm-only: dmOpenCalls=%d dmSendCalls=%d, want 1/1", dmOpenCalls, dmSendCalls)
	}
	if lastDMToken != "bot-tok-1" || lastDMUserID != "777888999000111222" || lastDMChannelID != "dm-chan-1" {
		t.Fatalf("dm args = (%q, %q, %q)", lastDMToken, lastDMUserID, lastDMChannelID)
	}

	// 3. DM send fails with other destinations absent -> logs destination=dm and returns false.
	sendOpsDMMessage = func(botToken, dmChannelID string, payload discord.Payload) discord.SendResult {
		dmSendCalls++
		return discord.SendResult{FailureCategory: "permission_denied"}
	}
	logs.Reset()
	if ok := sendOpsAlert(conf, db, project, func(lang string) discord.Payload { return discord.Payload{Content: "alert"} }, spec); ok {
		t.Fatal("expected sendOpsAlert = false when DM send fails and no other destination is set")
	}
	if !strings.Contains(logs.String(), "ops_alert_send_failed") || !strings.Contains(logs.String(), "destination dm") {
		t.Fatalf("expected dm failure log, got: %s", logs.String())
	}

	// 4. Opening the DM channel fails -> logged as dm failure, returns false.
	openOpsDMChannel = func(botToken, recipientID string) (string, error) {
		dmOpenCalls++
		return "", errors.New("dm_channel_unavailable")
	}
	logs.Reset()
	if ok := sendOpsAlert(conf, db, project, func(lang string) discord.Payload { return discord.Payload{Content: "alert"} }, spec); ok {
		t.Fatal("expected sendOpsAlert = false when opening the DM channel fails")
	}
	if !strings.Contains(logs.String(), "destination dm") {
		t.Fatalf("expected dm failure log on open failure, got: %s", logs.String())
	}

	// 5. DM fails but the channel succeeds -> delivered.
	if err := model.SetSettingWithError(db, setup.AppOpsAlertChannelIDSettingKey, "111222333444555666"); err != nil {
		t.Fatal(err)
	}
	logs.Reset()
	if ok := sendOpsAlert(conf, db, project, func(lang string) discord.Payload { return discord.Payload{Content: "alert"} }, spec); !ok {
		t.Fatal("expected sendOpsAlert = true when the channel succeeds despite DM failure")
	}
}
