package main

import (
	"context"
	"net/http"
	"net/http/httptest"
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

// A failed alert delivery must not consume the one-shot flag: the next poll
// retries the same alert instead of staying silent until the episode resets
// (audit report 3, finding 4).
func TestProductionFetchFailureAlertRetriesAfterFailedDelivery(t *testing.T) {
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
	if err := model.CreateProject(db, "p1", "Broken Prod", "", "guild-1", "", "ja"); err != nil {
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

	makeKitsuResponse = func(ctx context.Context, conf config.Config) ([]kitsu.MessagePayload, []kitsu.MessagePayload, error) {
		lastPollTaskStatuses = []kitsu.TaskStatus{}
		lastPollProductionTaskCounts = map[string]int{}
		lastPollFailedProjects = map[string]struct{}{"p1": {}}
		return nil, nil, nil
	}

	delivered := false
	var attempts, successes int
	sendOpsWebhookMessage = func(payload discord.Payload, webhookURL, threadID, threadName string) discord.SendResult {
		attempts++
		if !delivered {
			return discord.SendResult{FailureCategory: "permission_denied"}
		}
		successes++
		return discord.SendResult{MessageID: "msg-1"}
	}

	var conf config.Config
	conf.SilentUpdateDB = true
	conf.Discord.WebhookURL = "https://discord.com/api/webhooks/123456789/ops-token"

	// Polls 1-2: below the threshold, no alert.
	runOnePollContext(context.Background(), conf, db)
	runOnePollContext(context.Background(), conf, db)
	// Poll 3: threshold reached, delivery fails.
	runOnePollContext(context.Background(), conf, db)
	if attempts != 1 || successes != 0 {
		t.Fatalf("attempts=%d successes=%d, want 1/0 at the threshold", attempts, successes)
	}
	if setup.Stats.ProductionPollStats()["p1"].FetchFailureNotified {
		t.Fatal("a failed delivery must re-arm the one-shot alert")
	}

	// Poll 4: the operations destination works again, the alert is resent.
	delivered = true
	runOnePollContext(context.Background(), conf, db)
	if attempts != 2 || successes != 1 {
		t.Fatalf("attempts=%d successes=%d, want 2/1 after the delivery recovered", attempts, successes)
	}
	if !setup.Stats.ProductionPollStats()["p1"].FetchFailureNotified {
		t.Fatal("a delivered alert must stay consumed for the rest of the episode")
	}

	// Poll 5: delivered already, no duplicate.
	runOnePollContext(context.Background(), conf, db)
	if attempts != 2 {
		t.Fatalf("attempts=%d, want 2 (no duplicate alert once delivered)", attempts)
	}
}

func TestProductionFetchFailureAlertFiresWhenAllProductionsFail(t *testing.T) {
	cases := []struct {
		name           string
		failEntities   bool
		wantStreak     int
		wantAlertCount int
	}{
		{name: "tasks_all_failed", failEntities: false, wantStreak: 3, wantAlertCount: 1},
		{name: "entities_all_failed", failEntities: true, wantStreak: 3, wantAlertCount: 1},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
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
			if err := model.CreateProject(db, "p1", "Solo Prod", "", "guild-1", "", "ja"); err != nil {
				t.Fatal(err)
			}

			oldStats := setup.Stats
			setup.Stats = &setup.RuntimeStats{}
			t.Cleanup(func() { setup.Stats = oldStats })

			oldFailed := lastPollFailedProjects
			oldCounts := lastPollProductionTaskCounts
			oldStatuses := lastPollTaskStatuses
			oldSend := sendOpsWebhookMessage
			t.Cleanup(func() {
				lastPollFailedProjects = oldFailed
				lastPollProductionTaskCounts = oldCounts
				lastPollTaskStatuses = oldStatuses
				sendOpsWebhookMessage = oldSend
			})

			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/api/data/projects/open", "/api/data/projects/":
					_, _ = w.Write([]byte(`[{"id":"p1","name":"Solo Prod"}]`))
				case "/api/data/projects/p1/tasks":
					if !tc.failEntities {
						w.WriteHeader(http.StatusForbidden)
						_, _ = w.Write([]byte(`{"message":"Forbidden"}`))
						return
					}
					_, _ = w.Write([]byte(`[]`))
				case "/api/data/task-status/":
					_, _ = w.Write([]byte(`[{"id":"ts1","short_name":"WFA"}]`))
				case "/api/data/entities/":
					if tc.failEntities {
						w.WriteHeader(http.StatusForbidden)
						_, _ = w.Write([]byte(`{"message":"Forbidden"}`))
						return
					}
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

			// Polls 1 and 2: streak builds, no alert yet.
			runOnePollContext(context.Background(), conf, db)
			runOnePollContext(context.Background(), conf, db)
			if len(deliveries) != 0 {
				t.Fatalf("expected 0 alerts before threshold, got %d", len(deliveries))
			}
			if got := setup.Stats.ProductionPollStats()["p1"].FetchFailureStreak; got != 2 {
				t.Fatalf("expected FetchFailureStreak=2, got %d", got)
			}

			// Poll 3: crosses threshold and sends one-shot ops alert.
			runOnePollContext(context.Background(), conf, db)
			if got := setup.Stats.ProductionPollStats()["p1"].FetchFailureStreak; got != tc.wantStreak {
				t.Fatalf("expected FetchFailureStreak=%d, got %d", tc.wantStreak, got)
			}
			if len(deliveries) != tc.wantAlertCount {
				t.Fatalf("expected %d alert at threshold, got %d", tc.wantAlertCount, len(deliveries))
			}
			if !strings.Contains(deliveries[0], "Solo Prod") || !strings.Contains(deliveries[0], "p1") {
				t.Fatalf("alert content missing production identity: %q", deliveries[0])
			}

			// Poll 4: still failing, must not spam.
			runOnePollContext(context.Background(), conf, db)
			if len(deliveries) != tc.wantAlertCount {
				t.Fatalf("expected no duplicate alert on 4th failure, got %d", len(deliveries))
			}
		})
	}
}

func TestRunOnePollContextResetsFailedProjectsBeforePreProjectError(t *testing.T) {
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
	if err := model.CreateProject(db, "p1", "Solo Prod", "", "guild-1", "", "ja"); err != nil {
		t.Fatal(err)
	}

	oldStats := setup.Stats
	setup.Stats = &setup.RuntimeStats{}
	t.Cleanup(func() { setup.Stats = oldStats })

	oldFailed := lastPollFailedProjects
	oldStatuses := lastPollTaskStatuses
	t.Cleanup(func() {
		lastPollFailedProjects = oldFailed
		lastPollTaskStatuses = oldStatuses
	})

	// Simulate a stale failed-project set from an earlier poll.
	lastPollFailedProjects = map[string]struct{}{"p1": {}}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"message":"upstream down"}`))
	}))
	t.Cleanup(server.Close)
	t.Setenv("KITSU_API_BASE_URL", server.URL+"/api/")
	t.Setenv("KitsuJWTToken", "test-token")
	configureMainTestOrigin(t, server.URL)

	var conf config.Config
	conf.Threads = 1
	conf.SilentUpdateDB = true

	runOnePollContext(context.Background(), conf, db)
	if got := setup.Stats.ProductionPollStats()["p1"].FetchFailureStreak; got != 0 {
		t.Fatalf("expected FetchFailureStreak=0 after pre-project error, got %d", got)
	}
}
