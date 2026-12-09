package main

import (
	"bytes"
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
