package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"app/src/api/kitsu"
	"app/src/model"
	"app/src/setup"
	"app/src/utils/config"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestParseKitsuTimestampAcceptsFractionalSecondsAndPlainLayout(t *testing.T) {
	want := time.Date(2026, 11, 30, 9, 15, 30, 0, time.UTC)
	for _, raw := range []string{
		"2026-11-30T09:15:30",
		"2026-11-30T09:15:30Z",
		"2026-11-30T09:15:30.000000",
		"2026-11-30T09:15:30.000000Z",
		"2026-11-30T18:15:30+09:00",
		" 2026-11-30T09:15:30 ",
	} {
		got, err := parseKitsuTimestamp(raw)
		if err != nil || !got.Equal(want) {
			t.Errorf("parseKitsuTimestamp(%q) = %v, %v; want %v", raw, got, err, want)
		}
	}
	got, err := parseKitsuTimestamp("2026-11-30T09:15:30.123456")
	if err != nil || got.Nanosecond() != 123456000 {
		t.Errorf("fractional seconds lost: %v, %v", got, err)
	}
	for _, raw := range []string{"", "yesterday", "2026-11-30"} {
		if _, err := parseKitsuTimestamp(raw); err == nil {
			t.Errorf("parseKitsuTimestamp(%q) accepted garbage", raw)
		}
	}
}

// A task whose UpdatedAt cannot be read stays eligible for notification: it
// must not turn into a zero time that looks years old and is dropped into the
// baseline.
func TestTaskTooOldToNotify(t *testing.T) {
	start := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name      string
		updatedAt string
		limit     int
		want      bool
		wantErr   bool
	}{
		{name: "recent", updatedAt: "2026-11-29T12:00:00", limit: 7},
		{name: "old", updatedAt: "2026-11-01T12:00:00", limit: 7, want: true},
		{name: "old with fractional seconds", updatedAt: "2026-11-01T12:00:00.250000", limit: 7, want: true},
		{name: "recent with fractional seconds", updatedAt: "2026-11-29T12:00:00.250000", limit: 7},
		{name: "limit disabled", updatedAt: "2020-01-01T00:00:00", limit: 0},
		{name: "unparseable stays eligible", updatedAt: "not-a-date", limit: 7, wantErr: true},
		{name: "empty stays eligible", updatedAt: "", limit: 7, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := taskTooOldToNotify(start, tc.updatedAt, tc.limit)
			if got != tc.want || (err != nil) != tc.wantErr {
				t.Fatalf("taskTooOldToNotify(%q, %d) = %v, %v; want %v (err=%v)", tc.updatedAt, tc.limit, got, err, tc.want, tc.wantErr)
			}
		})
	}
}

func TestApplicationHTTPServerHasBoundedResourceTimeouts(t *testing.T) {
	server := newApplicationHTTPServer(http.NotFoundHandler())
	if server.ReadHeaderTimeout != 10*time.Second ||
		server.ReadTimeout != 30*time.Second ||
		server.WriteTimeout != 90*time.Second ||
		server.IdleTimeout != 120*time.Second ||
		server.MaxHeaderBytes != 32<<10 {
		t.Fatalf("unexpected HTTP resource limits: %+v", server)
	}
}

func TestRunOnePollRecordsFailureAndRecoversOnSuccessfulEmptyPoll(t *testing.T) {
	oldFactory := makeKitsuResponse
	oldStats := setup.Stats
	defer func() {
		makeKitsuResponse = oldFactory
		setup.Stats = oldStats
	}()

	setup.Stats = &setup.RuntimeStats{}
	call := 0
	makeKitsuResponse = func(context.Context, config.Config) ([]kitsu.MessagePayload, []kitsu.MessagePayload, error) {
		call++
		if call == 1 {
			return nil, nil, errors.New("Kitsu unavailable")
		}
		return []kitsu.MessagePayload{}, nil, nil
	}

	runOnePoll(config.Config{}, nil)
	if got := setup.Stats.LastPollError(); got == "" {
		t.Fatal("failed Kitsu poll was not recorded")
	}

	runOnePoll(config.Config{}, nil)
	if got := setup.Stats.LastPollError(); got != "" {
		t.Fatalf("successful empty poll retained failure: %q", got)
	}
}

func TestRunOnePollCountsLegitimateEmptyPollAsSuccess(t *testing.T) {
	oldFactory := makeKitsuResponse
	oldStats := setup.Stats
	defer func() {
		makeKitsuResponse = oldFactory
		setup.Stats = oldStats
	}()

	setup.Stats = &setup.RuntimeStats{}
	makeKitsuResponse = func(context.Context, config.Config) ([]kitsu.MessagePayload, []kitsu.MessagePayload, error) {
		return []kitsu.MessagePayload{}, nil, nil
	}

	runOnePoll(config.Config{}, nil)
	if got := setup.Stats.LastPollError(); got != "" {
		t.Fatalf("empty successful poll recorded failure: %q", got)
	}
}

// Shutdown must be observable as "no poll is running" before SQLite is closed.
func TestShutdownWaitsForRunningPollBeforeClosingDatabase(t *testing.T) {
	oldFactory := makeKitsuResponse
	oldStats := setup.Stats
	defer func() {
		makeKitsuResponse = oldFactory
		setup.Stats = oldStats
	}()
	setup.Stats = &setup.RuntimeStats{}

	answered := make(chan struct{})
	release := make(chan struct{})
	makeKitsuResponse = func(context.Context, config.Config) ([]kitsu.MessagePayload, []kitsu.MessagePayload, error) {
		close(answered)
		<-release
		return []kitsu.MessagePayload{}, nil, nil
	}

	var pollDone atomic.Bool
	trackPoll(func() {
		runOnePoll(config.Config{}, nil)
		pollDone.Store(true)
	})

	select {
	case <-answered:
	case <-time.After(5 * time.Second):
		t.Fatal("poll never started")
	}

	// The shutdown sequence: wait for poll work, then close the database.
	waited := make(chan struct{})
	go func() {
		pollWork.Wait()
		close(waited)
	}()

	select {
	case <-waited:
		t.Fatal("shutdown stopped waiting while a poll was still running")
	case <-time.After(200 * time.Millisecond):
	}

	close(release)
	select {
	case <-waited:
	case <-time.After(5 * time.Second):
		t.Fatal("shutdown did not finish waiting after the poll returned")
	}
	if !pollDone.Load() {
		t.Fatal("poll goroutine was not finished when the wait returned")
	}
}

func TestRunOnePollContextAbortsWhenShutdownCancelsTheRoot(t *testing.T) {
	oldFactory := makeKitsuResponse
	oldStats := setup.Stats
	defer func() {
		makeKitsuResponse = oldFactory
		setup.Stats = oldStats
	}()
	setup.Stats = &setup.RuntimeStats{}

	seen := make(chan error, 1)
	makeKitsuResponse = func(ctx context.Context, _ config.Config) ([]kitsu.MessagePayload, []kitsu.MessagePayload, error) {
		seen <- ctx.Err()
		return nil, nil, ctx.Err()
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	runOnePollContext(ctx, config.Config{}, nil)

	select {
	case err := <-seen:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("poll did not receive the cancelled root context: %v", err)
		}
	default:
		t.Fatal("poll ran without a cancelled root context")
	}
	if got := setup.Stats.LastPollError(); got == "" {
		t.Fatal("cancelled poll was not recorded as a failure")
	}
}

func TestGetAdminKitsuHostCachesWarmDiscoveryWhileGetKitsuCredsStaysLive(t *testing.T) {
	t.Setenv("KITSU_HOSTNAME", "")
	t.Setenv("KITSU_API_BASE_URL", "")
	t.Setenv("KitsuJWTToken", "")

	var probeRootCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/":
			probeRootCalls.Add(1)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"version":"0.19.0"}`))
		case "/api/auth/authenticated", "/api/data/projects/":
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"unauthorized"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)

	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "admin-host-cache.sqlite")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Setting{}); err != nil {
		t.Fatal(err)
	}
	model.SetSetting(db, "kitsu.hostname", server.URL+"/")

	// First call populates the admin readiness cache.
	if got := getAdminKitsuHost(db, config.Config{}); got != server.URL+"/" {
		t.Fatalf("cold getAdminKitsuHost = %q, want %q", got, server.URL+"/")
	}
	if got := probeRootCalls.Load(); got != 1 {
		t.Fatalf("cold getAdminKitsuHost performed %d probe sets, want 1", got)
	}

	// Second call within TTL must hit the cache and perform zero Kitsu HTTP calls.
	if got := getAdminKitsuHost(db, config.Config{}); got != server.URL+"/" {
		t.Fatalf("warm getAdminKitsuHost = %q, want %q", got, server.URL+"/")
	}
	if got := probeRootCalls.Load(); got != 1 {
		t.Fatalf("warm getAdminKitsuHost performed %d total probe sets, want 1", got)
	}

	// Setup/runtime getKitsuCreds must remain live even while the admin cache is warm.
	if got, _, _ := getKitsuCreds(db, config.Config{}); got != server.URL+"/" {
		t.Fatalf("getKitsuCreds = %q, want %q", got, server.URL+"/")
	}
	if got := probeRootCalls.Load(); got != 2 {
		t.Fatalf("getKitsuCreds should probe live: got %d total probe sets, want 2", got)
	}
}
