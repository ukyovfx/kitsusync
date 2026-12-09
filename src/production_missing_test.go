package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"app/src/api/discord"
	"app/src/model"
	"app/src/setup"
	"app/src/utils/config"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestProductionMissingInKitsuDetectionAndFailSafes(t *testing.T) {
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
	if err := model.CreateProject(db, "p-open", "Open Prod", "", "guild-1", "", "ja"); err != nil {
		t.Fatal(err)
	}
	if err := model.CreateProject(db, "p-missing", "Deleted Prod", "", "guild-1", "", "en"); err != nil {
		t.Fatal(err)
	}
	if err := model.CreateProject(db, "p-closed", "Closed Prod", "", "guild-1", "", "ja"); err != nil {
		t.Fatal(err)
	}

	oldStats := setup.Stats
	setup.Stats = &setup.RuntimeStats{}
	t.Cleanup(func() { setup.Stats = oldStats })

	oldFailed := lastPollFailedProjects
	oldOpen := lastPollOpenProjects
	oldMissing := lastPollMissingProjects
	oldCounts := lastPollProductionTaskCounts
	oldStatuses := lastPollTaskStatuses
	oldSend := sendOpsWebhookMessage
	t.Cleanup(func() {
		lastPollFailedProjects = oldFailed
		lastPollOpenProjects = oldOpen
		lastPollMissingProjects = oldMissing
		lastPollProductionTaskCounts = oldCounts
		lastPollTaskStatuses = oldStatuses
		sendOpsWebhookMessage = oldSend
	})

	mode := "missing_and_closed"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/data/projects/open":
			switch mode {
			case "reappeared":
				_, _ = w.Write([]byte(`[{"id":"p-open","name":"Open Prod"},{"id":"p-missing","name":"Deleted Prod"}]`))
			default:
				_, _ = w.Write([]byte(`[{"id":"p-open","name":"Open Prod"}]`))
			}
		case "/api/data/projects/":
			if mode == "full_list_error" {
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"message":"Internal Server Error"}`))
				return
			}
			_, _ = w.Write([]byte(`[{"id":"p-open","name":"Open Prod"},{"id":"p-closed","name":"Closed Prod"}]`))
		case "/api/data/projects/p-open/tasks":
			_, _ = w.Write([]byte(`[{"id":"t1","project_id":"p-open","entity_id":"e1","task_status_id":"ts1"}]`))
		case "/api/data/projects/p-missing/tasks":
			_, _ = w.Write([]byte(`[]`))
		case "/api/data/task-status/":
			_, _ = w.Write([]byte(`[{"id":"ts1","short_name":"WFA"}]`))
		case "/api/data/entities/":
			_, _ = w.Write([]byte(`[]`))
		case "/api/data/entity-types/":
			_, _ = w.Write([]byte(`[]`))
		case "/api/data/task-types/":
			_, _ = w.Write([]byte(`[]`))
		case "/api/data/persons/":
			_, _ = w.Write([]byte(`[]`))
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)
	t.Setenv("KITSU_API_BASE_URL", server.URL+"/api/")
	t.Setenv("KitsuJWTToken", "test-token")
	configureMainTestOrigin(t, server.URL)

	var deliveries []string
	sendOpsWebhookMessage = func(payload discord.Payload, webhookURL, threadID, threadName string) discord.SendResult {
		deliveries = append(deliveries, payload.Content)
		return discord.SendResult{MessageID: "msg-1"}
	}

	var conf config.Config
	conf.Threads = 1
	conf.SilentUpdateDB = true
	conf.Discord.WebhookURL = "https://discord.com/api/webhooks/123456789/ops-token"

	// 1. Full-list fetch error is fail-safe: nothing marked missing.
	mode = "full_list_error"
	runOnePollContext(context.Background(), conf, db)
	if model.ProductionMissingInKitsu(db, "p-missing") {
		t.Fatal("expected fail-safe: full-list error must not mark production missing")
	}
	if model.ProductionMissingInKitsu(db, "p-closed") {
		t.Fatal("expected fail-safe: full-list error must not mark closed production missing")
	}
	if len(deliveries) != 0 {
		t.Fatalf("expected 0 alerts on full-list error, got %d", len(deliveries))
	}

	// 2. Missing in both lists -> recorded missing, one-shot notice sent; closed in full list -> NOT missing.
	setup.Stats = &setup.RuntimeStats{}
	mode = "missing_and_closed"
	runOnePollContext(context.Background(), conf, db)
	if !model.ProductionMissingInKitsu(db, "p-missing") {
		t.Fatal("expected p-missing to be recorded missing")
	}
	rawTimestamp := model.GetSetting(db, model.ProductionMissingSettingKey("p-missing"))
	if _, err := time.Parse(time.RFC3339, rawTimestamp); err != nil {
		t.Fatalf("expected RFC3339 timestamp in setting, got %q: %v", rawTimestamp, err)
	}
	if model.ProductionMissingInKitsu(db, "p-closed") {
		t.Fatal("closed production present in full list must NOT be marked missing")
	}
	if model.ProductionMissingInKitsu(db, "p-open") {
		t.Fatal("open production must NOT be marked missing")
	}
	if len(deliveries) != 1 {
		t.Fatalf("expected 1 ops alert on missing transition, got %d", len(deliveries))
	}
	if !strings.Contains(deliveries[0], "Deleted Prod") || !strings.Contains(deliveries[0], "p-missing") {
		t.Fatalf("ops alert missing production identity: %q", deliveries[0])
	}

	// 3. Subsequent polls while still missing: no duplicate ops alert, no stall or fetch failure streak.
	for i := 0; i < pollStallThreshold+1; i++ {
		runOnePollContext(context.Background(), conf, db)
	}
	missingDeliveries := 0
	for _, d := range deliveries {
		if strings.Contains(d, "p-missing") {
			missingDeliveries++
		}
	}
	if missingDeliveries != 1 {
		t.Fatalf("expected 1 ops alert for p-missing across all polls, got %d (deliveries=%v)", missingDeliveries, deliveries)
	}
	stat := setup.Stats.ProductionPollStats()["p-missing"]
	if stat.ZeroStreak != 0 || stat.StallNotified || stat.FetchFailureStreak != 0 {
		t.Fatalf("expected stall and fetch-failure handling skipped for missing production, got %+v", stat)
	}

	// 4. Production reappears in open list -> setting cleared.
	mode = "reappeared"
	runOnePollContext(context.Background(), conf, db)
	if model.ProductionMissingInKitsu(db, "p-missing") {
		t.Fatal("expected missing setting to be deleted when production reappears in open list")
	}
}

func TestHandleProductionMissingRetriesUntilDeliverySucceeds(t *testing.T) {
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
	project := model.Project{
		KitsuProjectID: "p-missing-retry",
		Name:           "Missing Retry Prod",
		Language:       "en",
	}

	failWebhook := true
	attempts := 0
	webhookServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts++
		if failWebhook {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(webhookServer.Close)

	oldSend := sendOpsWebhookMessage
	t.Cleanup(func() { sendOpsWebhookMessage = oldSend })
	sendOpsWebhookMessage = func(payload discord.Payload, webhookURL, threadID, threadName string) discord.SendResult {
		resp, err := http.Post(webhookServer.URL, "application/json", strings.NewReader(payload.Content))
		if err != nil {
			return discord.SendResult{FailureCategory: "network_error"}
		}
		_ = resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return discord.SendResult{FailureCategory: "http_error"}
		}
		return discord.SendResult{MessageID: "msg-ok"}
	}

	var conf config.Config
	conf.Discord.WebhookURL = "https://discord.com/api/webhooks/123456789/ops-token"

	// 1. Webhook failure -> key must NOT be set, allowing retry.
	handleProductionMissing(conf, db, project)
	if model.ProductionMissingInKitsu(db, project.KitsuProjectID) {
		t.Fatal("expected missing setting NOT to be set when webhook delivery fails")
	}
	if attempts != 1 {
		t.Fatalf("expected 1 webhook attempt on first failure, got %d", attempts)
	}

	// 1b. An immediate next poll must NOT retry: failed attempts are
	// throttled so a dead webhook is not POSTed to on every poll cycle.
	handleProductionMissing(conf, db, project)
	if attempts != 1 {
		t.Fatalf("expected failed attempt to be throttled, got %d attempts", attempts)
	}

	// 2. After the retry interval has passed, a successful delivery sets
	// the key.
	model.SetSetting(db, model.ProductionMissingSettingKey(project.KitsuProjectID)+".last_attempt",
		time.Now().UTC().Add(-productionMissingRetryInterval-time.Minute).Format(time.RFC3339))
	failWebhook = false
	handleProductionMissing(conf, db, project)
	if !model.ProductionMissingInKitsu(db, project.KitsuProjectID) {
		t.Fatal("expected missing setting to be set after webhook delivery succeeds")
	}
	if attempts != 2 {
		t.Fatalf("expected 2 total webhook attempts after retry success, got %d", attempts)
	}

	// 3. Key already set -> must NOT resend.
	handleProductionMissing(conf, db, project)
	if attempts != 2 {
		t.Fatalf("expected no resend when missing setting is already set, got %d attempts", attempts)
	}
}
