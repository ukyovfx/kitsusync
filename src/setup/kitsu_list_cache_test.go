package setup

import (
	"app/src/model"
	"app/src/utils/request"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestAdminGetSkipsTaskTypesFetchForUnconnectedProjects(t *testing.T) {
	invalidateKitsuListCaches()
	t.Cleanup(invalidateKitsuListCaches)

	var projectFetches atomic.Int32
	var taskTypeFetches atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/data/projects/" || r.URL.Path == "/api/data/projects":
			projectFetches.Add(1)
			_, _ = w.Write([]byte(`[{"id":"unconnected-1","name":"Unconnected Alpha"},{"id":"unconnected-2","name":"Unconnected Beta"}]`))
		case strings.Contains(r.URL.Path, "/task-types"):
			taskTypeFetches.Add(1)
			_, _ = w.Write([]byte(`[{"id":"tt-1","name":"Animation"}]`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	if err := request.ConfigureVerifiedOrigin(request.VerifiedOrigin{
		BaseURL:   server.URL,
		PinnedIPs: []netip.Addr{netip.MustParseAddr("127.0.0.1")},
	}); err != nil {
		t.Fatal(err)
	}

	db := newIAViewDB(t)
	t.Setenv(RuntimeSecretKeyFileEnv, filepath.Join(t.TempDir(), "runtime-secret.key"))
	model.SetSetting(db, KitsuAPIBaseURLSettingKey, server.URL+"/api")
	if err := setRuntimeKitsuToken(db, "runtime-kitsu-token"); err != nil {
		t.Fatal(err)
	}

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/bot/admin/projects?lang=en", nil)
	renderIAProductionList(w, req, db, "")
	body := w.Body.String()

	if !strings.Contains(body, "Unconnected Alpha") || !strings.Contains(body, "Unconnected Beta") {
		t.Fatalf("projects list omitted unconnected Kitsu projects: %s", body)
	}
	if got := taskTypeFetches.Load(); got != 0 {
		t.Fatalf("admin projects GET performed %d synchronous task-types fetches for unconnected projects, want 0", got)
	}
	if got := projectFetches.Load(); got != 1 {
		t.Fatalf("expected 1 projects list fetch, got %d", got)
	}
}

func TestKitsuListCacheReturnsCachedWithinTTLAndRefreshesAfterInvalidation(t *testing.T) {
	invalidateKitsuListCaches()
	t.Cleanup(invalidateKitsuListCaches)

	var fetches atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/data/projects/" && r.URL.Path != "/api/data/projects" {
			http.NotFound(w, r)
			return
		}
		n := fetches.Add(1)
		w.Header().Set("Content-Type", "application/json")
		if n == 1 {
			_, _ = w.Write([]byte(`[{"id":"p1","name":"Project V1"}]`))
			return
		}
		_, _ = w.Write([]byte(`[{"id":"p1","name":"Project V2"}]`))
	}))
	t.Cleanup(server.Close)
	if err := request.ConfigureVerifiedOrigin(request.VerifiedOrigin{
		BaseURL:   server.URL,
		PinnedIPs: []netip.Addr{netip.MustParseAddr("127.0.0.1")},
	}); err != nil {
		t.Fatal(err)
	}

	first, err := cachedKitsuProjects(server.URL, "token-cache-test")
	if err != nil {
		t.Fatalf("first fetch failed: %v", err)
	}
	if len(first) != 1 || first[0].Name != "Project V1" {
		t.Fatalf("first fetch = %+v, want Project V1", first)
	}

	second, err := cachedKitsuProjects(server.URL, "token-cache-test")
	if err != nil {
		t.Fatalf("second fetch failed: %v", err)
	}
	if len(second) != 1 || second[0].Name != "Project V1" {
		t.Fatalf("second fetch = %+v, want cached Project V1", second)
	}
	if got := fetches.Load(); got != 1 {
		t.Fatalf("second call within TTL made %d HTTP requests, want 1", got)
	}

	invalidateKitsuListCaches()

	third, err := cachedKitsuProjects(server.URL, "token-cache-test")
	if err != nil {
		t.Fatalf("third fetch after invalidation failed: %v", err)
	}
	if len(third) != 1 || third[0].Name != "Project V2" {
		t.Fatalf("third fetch = %+v, want refreshed Project V2", third)
	}
	if got := fetches.Load(); got != 2 {
		t.Fatalf("call after invalidation made %d total HTTP requests, want 2", got)
	}
}

func TestKitsuListCachePreservesColdFailureWithoutCachingEmpty(t *testing.T) {
	invalidateKitsuListCaches()
	t.Cleanup(invalidateKitsuListCaches)

	var fetches atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := fetches.Add(1)
		w.Header().Set("Content-Type", "application/json")
		if n == 1 {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"unauthorized"}`))
			return
		}
		_, _ = w.Write([]byte(`[{"id":"p1","name":"Recovered"}]`))
	}))
	t.Cleanup(server.Close)
	if err := request.ConfigureVerifiedOrigin(request.VerifiedOrigin{
		BaseURL:   server.URL,
		PinnedIPs: []netip.Addr{netip.MustParseAddr("127.0.0.1")},
	}); err != nil {
		t.Fatal(err)
	}

	if _, err := cachedKitsuProjects(server.URL, "token-err-test"); err == nil {
		t.Fatal("cold failure must return an error, not a silent empty slice")
	}
	got, err := cachedKitsuProjects(server.URL, "token-err-test")
	if err != nil {
		t.Fatalf("retry after cold failure returned error: %v", err)
	}
	if len(got) != 1 || got[0].Name != "Recovered" {
		t.Fatalf("retry after cold failure = %+v, want Recovered", got)
	}
	if count := fetches.Load(); count != 2 {
		t.Fatalf("expected 2 fetches (failed + recovered), got %d", count)
	}
}

func TestDashboardDiscordStatusUsesProbeWithoutSyncCall(t *testing.T) {
	oldStats := Stats
	Stats = &RuntimeStats{}
	t.Cleanup(func() { Stats = oldStats })

	Stats.RecordAPIObservationBatch(map[string]APIObservation{
		"discord": {At: time.Now(), Duration: 5 * time.Millisecond, Success: true, Classification: "success"},
	})

	var discordCalls atomic.Int32
	oldTransport := http.DefaultTransport
	http.DefaultTransport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host == "discord.com" {
			discordCalls.Add(1)
			return &http.Response{
				StatusCode: http.StatusInternalServerError,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(`{}`)),
				Request:    req,
			}, nil
		}
		return oldTransport.RoundTrip(req)
	})
	t.Cleanup(func() { http.DefaultTransport = oldTransport })

	db := newIAViewDB(t)
	t.Setenv(RuntimeSecretKeyFileEnv, filepath.Join(t.TempDir(), "runtime-secret.key"))
	if err := setRuntimeDiscordBotToken(db, "probe-test-discord-token"); err != nil {
		t.Fatal(err)
	}
	readiness := SharedBotRuntimeReadiness{KitsuConfigured: true, DiscordConfigured: true}
	_, discordStatus := canonicalConnectionStatuses("en", db, readiness, func() bool { return true })
	if discordStatus.Class != "ok" {
		t.Fatalf("discordStatus = %+v, want ok from probe", discordStatus)
	}
	if got := discordCalls.Load(); got != 0 {
		t.Fatalf("dashboard Discord status made %d synchronous Discord HTTP calls, want 0", got)
	}
}
