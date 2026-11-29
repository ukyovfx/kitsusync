package setup

import (
	"app/src/model"
	"app/src/utils/request"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func newCountingFakeKitsuServer(t *testing.T, probeDelay time.Duration) (*httptest.Server, *atomic.Int32, *atomic.Int32) {
	t.Helper()
	var totalCalls atomic.Int32
	var probeRootCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		totalCalls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		auth := r.Header.Get("Authorization")
		switch r.URL.Path {
		case "/api/":
			if probeDelay > 0 {
				time.Sleep(probeDelay)
			}
			probeRootCalls.Add(1)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"version":"0.19.0"}`))
		case "/api/auth/authenticated":
			if auth == "" {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"error":"unauthorized"}`))
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"authenticated":true,"user":{"id":"bot-1","full_name":"KitsuSync Bot","email":"bot@example.com","role":"bot","active":true}}`))
		case "/api/data/projects/", "/api/data/projects":
			if auth == "" {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"error":"unauthorized"}`))
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`[{"id":"proj-1","name":"Alpha Production"}]`))
		case "/api/data/persons/", "/api/data/persons":
			if auth == "" {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"error":"unauthorized"}`))
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`[{"id":"person-1","full_name":"Alice Artist","email":"alice@example.com","active":true}]`))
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
	return server, &totalCalls, &probeRootCalls
}

func TestAdminDashboardReadinessCachesAcrossHelpersAndRenders(t *testing.T) {
	invalidateKitsuListCaches()
	t.Cleanup(invalidateKitsuListCaches)
	t.Setenv("KITSU_HOSTNAME", "")
	t.Setenv("KITSU_API_BASE_URL", "")
	t.Setenv(RuntimeSecretKeyFileEnv, filepath.Join(t.TempDir(), "runtime-secret.key"))

	server, totalCalls, probeRootCalls := newCountingFakeKitsuServer(t, 0)
	db := newIAViewDB(t)
	model.SetSetting(db, "kitsu.hostname", server.URL+"/")
	if err := setRuntimeKitsuToken(db, "dashboard-kitsu-token"); err != nil {
		t.Fatal(err)
	}

	// First dashboard render (runtimeHealthy nil exercises both availableProjects
	// and canonicalConnectionStatuses fallback).
	w1 := httptest.NewRecorder()
	req1 := httptest.NewRequest(http.MethodGet, "/bot/admin?lang=en", nil)
	renderIADashboardWithRuntime(w1, req1, db, func() bool { return true })
	if w1.Code != http.StatusOK {
		t.Fatalf("first dashboard render status = %d, want 200", w1.Code)
	}
	if got := probeRootCalls.Load(); got != 1 {
		t.Fatalf("first dashboard render performed %d host probe sets, want 1", got)
	}
	callsAfterFirst := totalCalls.Load()

	// Second dashboard render within TTL must perform zero Kitsu HTTP calls.
	w2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodGet, "/bot/admin?lang=en", nil)
	renderIADashboardWithRuntime(w2, req2, db, func() bool { return true })
	if w2.Code != http.StatusOK {
		t.Fatalf("second dashboard render status = %d, want 200", w2.Code)
	}
	if got := totalCalls.Load() - callsAfterFirst; got != 0 {
		t.Fatalf("second dashboard render within TTL made %d Kitsu HTTP calls, want 0", got)
	}

	// Setup wizard path (DiscoverKitsuHost / KitsuHostForUI) must stay live even
	// while the admin cache is warm.
	if host := KitsuHostForUI(db); host != server.URL+"/" {
		t.Fatalf("wizard KitsuHostForUI = %q, want %q", host, server.URL+"/")
	}
	if got := probeRootCalls.Load(); got != 2 {
		t.Fatalf("wizard KitsuHostForUI should probe live: got %d total probe sets, want 2", got)
	}
}

func TestAdminReadinessCacheInvalidatedOnConnectionSave(t *testing.T) {
	invalidateKitsuListCaches()
	t.Cleanup(invalidateKitsuListCaches)
	t.Setenv("KITSU_HOSTNAME", "")
	t.Setenv("KITSU_API_BASE_URL", "")
	t.Setenv(RuntimeSecretKeyFileEnv, filepath.Join(t.TempDir(), "runtime-secret.key"))

	server, totalCalls, probeRootCalls := newCountingFakeKitsuServer(t, 0)
	db := newIAViewDB(t)
	model.SetSetting(db, "kitsu.hostname", server.URL+"/")
	if err := setRuntimeKitsuToken(db, "initial-kitsu-token"); err != nil {
		t.Fatal(err)
	}

	// Warm the admin readiness cache via dashboard render.
	w1 := httptest.NewRecorder()
	req1 := httptest.NewRequest(http.MethodGet, "/bot/admin?lang=en", nil)
	renderIADashboardWithRuntime(w1, req1, db, func() bool { return true })
	if got := probeRootCalls.Load(); got != 1 {
		t.Fatalf("initial render performed %d host probe sets, want 1", got)
	}

	// Save Kitsu connection settings -> must invalidate readiness cache immediately.
	validation := BotTokenValidationResult{
		Classification: BotTokenFullyCompatible,
		Authenticated:  true,
		IdentityID:     "bot-1",
		IdentityName:   "KitsuSync Bot",
		IdentityIsBot:  true,
	}
	if err := persistKitsuConnection(db, "", validation, false, "", server.URL+"/", server.URL+"/", ""); err != nil {
		t.Fatalf("persistKitsuConnection failed: %v", err)
	}

	// Next render must re-evaluate readiness against Kitsu.
	callsBeforeSecond := totalCalls.Load()
	w2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodGet, "/bot/admin?lang=en", nil)
	renderIADashboardWithRuntime(w2, req2, db, func() bool { return true })
	if got := probeRootCalls.Load(); got != 2 {
		t.Fatalf("render after Kitsu connection save performed %d total probe sets, want 2", got)
	}
	if totalCalls.Load() <= callsBeforeSecond {
		t.Fatalf("expected live Kitsu calls after invalidation, got delta %d", totalCalls.Load()-callsBeforeSecond)
	}

	// Saving Discord Bot Token must also invalidate the readiness cache.
	if err := setRuntimeDiscordBotToken(db, "updated-discord-token"); err != nil {
		t.Fatalf("setRuntimeDiscordBotToken failed: %v", err)
	}
	w3 := httptest.NewRecorder()
	req3 := httptest.NewRequest(http.MethodGet, "/bot/admin?lang=en", nil)
	renderIADashboardWithRuntime(w3, req3, db, func() bool { return true })
	if got := probeRootCalls.Load(); got != 3 {
		t.Fatalf("render after Discord token save performed %d total probe sets, want 3", got)
	}
}

func TestAdminReadinessCacheCoalescesConcurrentColdCallsAndUsesShortFailureTTL(t *testing.T) {
	invalidateKitsuListCaches()
	t.Cleanup(invalidateKitsuListCaches)
	t.Setenv("KITSU_HOSTNAME", "")
	t.Setenv("KITSU_API_BASE_URL", "")
	t.Setenv(RuntimeSecretKeyFileEnv, filepath.Join(t.TempDir(), "runtime-secret.key"))

	// 1. Concurrent cold requests must coalesce via singleflight.
	server, _, probeRootCalls := newCountingFakeKitsuServer(t, 40*time.Millisecond)
	db := newIAViewDB(t)
	model.SetSetting(db, "kitsu.hostname", server.URL+"/")
	if err := setRuntimeKitsuToken(db, "concurrent-kitsu-token"); err != nil {
		t.Fatal(err)
	}

	const workers = 6
	var wg sync.WaitGroup
	results := make([]string, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			results[idx] = adminKitsuHostForUI(db)
		}(i)
	}
	wg.Wait()
	for i, got := range results {
		if got != server.URL+"/" {
			t.Fatalf("worker %d got host %q, want %q", i, got, server.URL+"/")
		}
	}
	if got := probeRootCalls.Load(); got != 1 {
		t.Fatalf("concurrent cold calls performed %d probe sets, want 1", got)
	}

	// 2. Cold failure returns empty immediately and expires after failureTTL (5 s),
	//    not successTTL (20 s), so recovery is visible promptly.
	invalidateKitsuListCaches()
	now := time.Now()
	origNow := adminKitsuHostCache.now
	adminKitsuHostCache.now = func() time.Time { return now }
	t.Cleanup(func() { adminKitsuHostCache.now = origNow })

	var allowOK atomic.Bool
	var failureTestProbes atomic.Int32
	origProbe := probeKitsu
	probeKitsu = func(host string) bool {
		failureTestProbes.Add(1)
		return allowOK.Load()
	}
	t.Cleanup(func() { probeKitsu = origProbe })

	if got := adminKitsuHostForUI(db); got != "" {
		t.Fatalf("cold failure returned %q, want empty", got)
	}
	// Within failureTTL (2 s): coalesced failure, no extra probe.
	now = now.Add(2 * time.Second)
	if got := adminKitsuHostForUI(db); got != "" {
		t.Fatalf("cached failure returned %q, want empty", got)
	}
	if got := failureTestProbes.Load(); got != 1 {
		t.Fatalf("expected 1 probe within failureTTL, got %d", got)
	}

	// After failureTTL (6 s total) and server recovers: re-probes and returns host.
	allowOK.Store(true)
	now = now.Add(4 * time.Second)
	if got := adminKitsuHostForUI(db); got != server.URL+"/" {
		t.Fatalf("after failureTTL recovery returned %q, want %q", got, server.URL+"/")
	}
	if got := failureTestProbes.Load(); got != 2 {
		t.Fatalf("expected 2 probes after failureTTL expiry, got %d", got)
	}
}

func TestAdminUsersPageWarmRenderPerformsZeroKitsuCalls(t *testing.T) {
	invalidateKitsuListCaches()
	t.Cleanup(invalidateKitsuListCaches)
	t.Setenv("KITSU_HOSTNAME", "")
	t.Setenv("KITSU_API_BASE_URL", "")
	t.Setenv(RuntimeSecretKeyFileEnv, filepath.Join(t.TempDir(), "runtime-secret.key"))

	server, totalCalls, probeRootCalls := newCountingFakeKitsuServer(t, 0)
	db := newIAViewDB(t)
	// Match production settings: kitsu.hostname is persisted, kitsu.api_base_url is unset.
	model.SetSetting(db, "kitsu.hostname", server.URL+"/")
	if err := setRuntimeKitsuToken(db, "users-page-kitsu-token"); err != nil {
		t.Fatal(err)
	}
	if err := setRuntimeDiscordBotToken(db, "users-page-discord-token"); err != nil {
		t.Fatal(err)
	}
	installPR199DiscordReplies(t, map[string]pr199DiscordReply{
		"/api/v10/users/@me/guilds": {
			body: `[{"id":"111111111111111111","name":"Studio Guild"}]`,
		},
		"/api/v10/guilds/111111111111111111/members": {
			body: `[{"user":{"id":"222222222222222222","username":"alice","global_name":"Alice"}}]`,
		},
	})

	renderUsers := func() *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/bot/admin/users?lang=en", nil)
		// Mirror src/main.go's /admin/users route wrapper.
		h := AdminKitsuHostForUI(db)
		UsersHandler(db, h)(w, req)
		return w
	}

	// 1. Cold load: at most one discovery probe set + one persons lookup.
	w1 := renderUsers()
	if w1.Code != http.StatusOK {
		t.Fatalf("cold users render status = %d, want 200", w1.Code)
	}
	if !strings.Contains(w1.Body.String(), "Alice Artist") {
		t.Fatalf("cold users render missing Kitsu person in body")
	}
	if got := probeRootCalls.Load(); got != 1 {
		t.Fatalf("cold users render performed %d host probe sets, want 1", got)
	}
	callsAfterCold := totalCalls.Load()

	// 2. Warm load within TTL: zero Kitsu HTTP calls.
	w2 := renderUsers()
	if w2.Code != http.StatusOK {
		t.Fatalf("warm users render status = %d, want 200", w2.Code)
	}
	if !strings.Contains(w2.Body.String(), "Alice Artist") {
		t.Fatalf("warm users render missing Kitsu person in body")
	}
	if got := totalCalls.Load() - callsAfterCold; got != 0 {
		t.Fatalf("warm users render made %d Kitsu HTTP calls, want 0", got)
	}

	// 3. Connection save invalidates the cache so the next render probes live.
	validation := BotTokenValidationResult{
		Classification: BotTokenFullyCompatible,
		Authenticated:  true,
		IdentityID:     "bot-1",
		IdentityName:   "KitsuSync Bot",
		IdentityIsBot:  true,
	}
	if err := persistKitsuConnection(db, "", validation, false, "", server.URL+"/", server.URL+"/", ""); err != nil {
		t.Fatalf("persistKitsuConnection failed: %v", err)
	}
	w3 := renderUsers()
	if w3.Code != http.StatusOK {
		t.Fatalf("post-save users render status = %d, want 200", w3.Code)
	}
	if got := probeRootCalls.Load(); got != 2 {
		t.Fatalf("post-save users render performed %d total probe sets, want 2", got)
	}

	// 4. Cold load with Kitsu down must render the Kitsu lookup failure state.
	server.Close()
	invalidateKitsuListCaches()
	w4 := renderUsers()
	if w4.Code != http.StatusOK {
		t.Fatalf("Kitsu-down users render status = %d, want 200", w4.Code)
	}
	if !strings.Contains(w4.Body.String(), "Kitsu users could not be checked") {
		t.Fatalf("Kitsu-down cold users render did not show failure state")
	}
}
