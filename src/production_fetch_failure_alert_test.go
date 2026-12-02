package main

import (
	"context"
	"strings"
	"testing"

	"app/src/api/discord"
	"app/src/api/kitsu"
	"app/src/model"
	"app/src/setup"
	"app/src/utils/config"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestProductionFetchFailureAlertThresholdNoSpamAndReset(t *testing.T) {
	t.Setenv("KITSUSYNC_DISABLE_POLL", "")
	t.Setenv("DISCORD_WEBHOOK_URL", "")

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
	if err := model.CreateProject(db, "p1", "Healthy Prod", "", "guild-1", "", "ja"); err != nil {
		t.Fatal(err)
	}
	if err := model.CreateProject(db, "p2", "Broken Prod", "", "guild-1", "", "en"); err != nil {
		t.Fatal(err)
	}

	oldStats := setup.Stats
	setup.Stats = &setup.RuntimeStats{}
	t.Cleanup(func() { setup.Stats = oldStats })

	oldMake := makeKitsuResponse
	oldFailed := lastPollFailedProjects
	oldCounts := lastPollProductionTaskCounts
	oldStatuses := lastPollTaskStatuses
	oldSend := sendOpsWebhookMessage
	t.Cleanup(func() {
		makeKitsuResponse = oldMake
		lastPollFailedProjects = oldFailed
		lastPollProductionTaskCounts = oldCounts
		lastPollTaskStatuses = oldStatuses
		sendOpsWebhookMessage = oldSend
	})

	p2Failing := true
	makeKitsuResponse = func(ctx context.Context, conf config.Config) ([]kitsu.MessagePayload, []kitsu.MessagePayload, error) {
		lastPollTaskStatuses = []kitsu.TaskStatus{}
		lastPollProductionTaskCounts = map[string]int{"p1": 2}
		if p2Failing {
			lastPollFailedProjects = map[string]struct{}{"p2": {}}
		} else {
			lastPollFailedProjects = map[string]struct{}{}
			lastPollProductionTaskCounts["p2"] = 1
		}
		return nil, nil, nil
	}

	type delivery struct {
		webhookURL string
		content    string
	}
	var deliveries []delivery
	sendOpsWebhookMessage = func(payload discord.Payload, webhookURL, threadID, threadName string) discord.SendResult {
		deliveries = append(deliveries, delivery{webhookURL: webhookURL, content: payload.Content})
		return discord.SendResult{MessageID: "msg-1"}
	}

	var conf config.Config
	conf.SilentUpdateDB = true
	conf.Discord.WebhookURL = "https://discord.com/api/webhooks/123456789/ops-token"

	// Polls 1 and 2: below threshold (3), no alert yet.
	runOnePollContext(context.Background(), conf, db)
	runOnePollContext(context.Background(), conf, db)
	if len(deliveries) != 0 {
		t.Fatalf("expected 0 alerts before threshold, got %d", len(deliveries))
	}
	if got := setup.Stats.ProductionPollStats()["p2"].FetchFailureStreak; got != 2 {
		t.Fatalf("expected FetchFailureStreak=2, got %d", got)
	}

	// Poll 3: crosses threshold, surfaces exactly once to the ops channel.
	runOnePollContext(context.Background(), conf, db)
	if len(deliveries) != 1 {
		t.Fatalf("expected 1 alert at threshold, got %d", len(deliveries))
	}
	if deliveries[0].webhookURL != conf.Discord.WebhookURL {
		t.Fatalf("unexpected webhook URL: %q", deliveries[0].webhookURL)
	}
	if !strings.Contains(deliveries[0].content, "Broken Prod") || !strings.Contains(deliveries[0].content, "p2") {
		t.Fatalf("alert content missing production identity: %q", deliveries[0].content)
	}

	// Poll 4: still failing, must NOT spam.
	runOnePollContext(context.Background(), conf, db)
	if len(deliveries) != 1 {
		t.Fatalf("expected no duplicate alert on 4th failure, got %d deliveries", len(deliveries))
	}

	// Poll 5: p2 succeeds -> resets counter and re-arms alert.
	p2Failing = false
	runOnePollContext(context.Background(), conf, db)
	stat := setup.Stats.ProductionPollStats()["p2"]
	if stat.FetchFailureStreak != 0 || stat.FetchFailureNotified {
		t.Fatalf("expected failure state reset on success, got %+v", stat)
	}

	// Polls 6-8: 3 new failures trigger exactly one new alert.
	p2Failing = true
	runOnePollContext(context.Background(), conf, db)
	runOnePollContext(context.Background(), conf, db)
	if len(deliveries) != 1 {
		t.Fatalf("expected no alert before threshold after reset, got %d", len(deliveries))
	}
	runOnePollContext(context.Background(), conf, db)
	if len(deliveries) != 2 {
		t.Fatalf("expected 2nd alert after reset + 3 failures, got %d", len(deliveries))
	}
}
