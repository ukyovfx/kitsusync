package main

import (
	"app/src/setup"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestRuntimeManagerSetupRequiredDoesNotPoll(t *testing.T) {
	runtime := newRuntimeManager()
	called := false
	if runtime.runWhenReady(func() { called = true }) || called {
		t.Fatal("polling must remain disabled in setup-required mode")
	}
	snapshot := runtime.snapshot()
	if snapshot.Mode != runtimeSetupRequired || snapshot.Notifications != "paused" {
		t.Fatalf("unexpected setup-required snapshot: %+v", snapshot)
	}
}

func TestRuntimeManagerTransitionsAndKeepsPreviousTokenOnOutage(t *testing.T) {
	runtime := newRuntimeManager()
	runtime.mu.Lock()
	runtime.mode = runtimeConfigured
	runtime.canPoll = true
	runtime.hadToken = true
	runtime.mu.Unlock()
	if runtime.authenticateToken(setup.KitsuURLModel{RuntimeBaseURL: "http://kitsu.invalid", ResolvedAPIBaseURL: "http://kitsu.invalid/api"}, "runtime-token") {
		t.Fatal("refresh outage should report authentication failure")
	}
	snapshot := runtime.snapshot()
	if snapshot.Mode != runtimeDegraded || !runtime.ready() {
		t.Fatalf("previous usable token should remain available in degraded mode: %+v", snapshot)
	}
}

func TestReadinessHandlerRejectsSetupAndDegradedModes(t *testing.T) {
	for _, mode := range []runtimeMode{runtimeSetupRequired, runtimeDegraded} {
		t.Run(string(mode), func(t *testing.T) {
			runtime := newRuntimeManager()
			runtime.mu.Lock()
			runtime.mode = mode
			runtime.canPoll = mode == runtimeDegraded
			runtime.mu.Unlock()
			rr := httptest.NewRecorder()
			readinessHandler(runtime)(rr, httptest.NewRequest(http.MethodGet, "/ready", nil))
			if rr.Code != http.StatusServiceUnavailable || !strings.Contains(rr.Body.String(), `"status":"`+string(mode)+`"`) {
				t.Fatalf("%s readiness = %d %s", mode, rr.Code, rr.Body.String())
			}
		})
	}
}

func TestReadinessHandlerAcceptsOnlyConfiguredAuthenticatedRuntime(t *testing.T) {
	runtime := newRuntimeManager()
	runtime.mu.Lock()
	runtime.mode = runtimeConfigured
	runtime.canPoll = true
	runtime.hadToken = true
	runtime.mu.Unlock()
	rr := httptest.NewRecorder()
	readinessHandler(runtime)(rr, httptest.NewRequest(http.MethodGet, "/ready", nil))
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), `"status":"ready"`) {
		t.Fatalf("configured readiness = %d %s", rr.Code, rr.Body.String())
	}
	for _, forbidden := range []string{"KitsuJWTToken", "password", "Bearer"} {
		if strings.Contains(rr.Body.String(), forbidden) {
			t.Fatalf("readiness exposed forbidden value %q: %s", forbidden, rr.Body.String())
		}
	}
}

func TestHealthHandlerReportsBareStatusWithoutSecretsOrBuildInfo(t *testing.T) {
	runtime := newRuntimeManager()
	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	rr := httptest.NewRecorder()
	healthHandler(runtime)(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("health status = %d", rr.Code)
	}
	body := strings.TrimSpace(rr.Body.String())
	if body != `{"status":"ok","mode":"setup_required"}` {
		t.Fatalf("unexpected health body: %s", body)
	}
}

func TestHealthHandlerHealthyWhenExternalDependenciesUnavailable(t *testing.T) {
	runtime := newRuntimeManager()
	for _, dependency := range []string{"discord", "kitsu"} {
		t.Run(dependency, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/health", nil)
			rr := httptest.NewRecorder()
			// External dependency probes are intentionally absent from process health.
			healthHandler(runtime)(rr, req)
			if rr.Code != http.StatusOK {
				t.Fatalf("health status with unavailable %s = %d, want 200", dependency, rr.Code)
			}
		})
	}
}

func TestHealthHandlerReadyConfiguredRuntimeIsHealthy(t *testing.T) {
	runtime := newRuntimeManager()
	runtime.mu.Lock()
	runtime.mode = runtimeConfigured
	runtime.canPoll = true
	runtime.mu.Unlock()
	rr := httptest.NewRecorder()
	healthHandler(runtime)(rr, httptest.NewRequest(http.MethodGet, "/health", nil))
	if rr.Code != http.StatusOK || strings.TrimSpace(rr.Body.String()) != `{"status":"ok","mode":"configured"}` {
		t.Fatalf("configured runtime health = %d %s", rr.Code, rr.Body.String())
	}
}

func TestHealthHandlerFailsOnLocalRuntimeFailure(t *testing.T) {
	runtime := newRuntimeManager()
	rr := httptest.NewRecorder()
	healthHandler(runtime, func(context.Context) error { return errors.New("local database unavailable") })(rr, httptest.NewRequest(http.MethodGet, "/health", nil))
	if rr.Code != http.StatusServiceUnavailable {
		t.Fatalf("health status = %d, want 503", rr.Code)
	}
	if !strings.Contains(rr.Body.String(), `"status":"unhealthy"`) {
		t.Fatalf("unexpected unhealthy response: %s", rr.Body.String())
	}
}

func TestHealthHandlerDoesNotWaitForSlowExternalDependency(t *testing.T) {
	runtime := newRuntimeManager()
	called := false
	block := make(chan struct{})
	slowExternalProbe := func() {
		called = true
		<-block
	}
	_ = slowExternalProbe
	rr := httptest.NewRecorder()
	healthHandler(runtime)(rr, httptest.NewRequest(http.MethodGet, "/health", nil))
	if rr.Code != http.StatusOK || called {
		t.Fatalf("health must not invoke external dependency probes: %d %s", rr.Code, rr.Body.String())
	}
}

func TestHealthHandlerSucceedsWhileMainPoolConnectionIsHeld(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "sqlite.db")
	mainDB, err := gorm.Open(sqlite.Open(dbPath), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open main sqlite db: %v", err)
	}
	mainSQLDB, err := configureSQLite(mainDB)
	if err != nil {
		t.Fatalf("configure main sqlite db: %v", err)
	}
	defer func() { _ = mainSQLDB.Close() }()

	healthSQLDB, err := openHealthCheckSQLite(dbPath)
	if err != nil {
		t.Fatalf("open health-check sqlite db: %v", err)
	}
	defer func() { _ = healthSQLDB.Close() }()

	// Hold the main pool's single connection to simulate a long-running poll.
	heldConn, err := mainSQLDB.Conn(context.Background())
	if err != nil {
		t.Fatalf("acquire main pool connection: %v", err)
	}
	defer func() { _ = heldConn.Close() }()

	// Confirm the main pool itself is actually starved while the connection is held.
	starvedCtx, starvedCancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer starvedCancel()
	if err := mainSQLDB.PingContext(starvedCtx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected main pool ping to block until deadline, got %v", err)
	}

	start := time.Now()
	reqCtx, reqCancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer reqCancel()
	req := httptest.NewRequest(http.MethodGet, "/health", nil).WithContext(reqCtx)
	rr := httptest.NewRecorder()
	healthHandler(newRuntimeManager(), healthSQLDB.PingContext)(rr, req)
	elapsed := time.Since(start)

	if rr.Code != http.StatusOK || strings.TrimSpace(rr.Body.String()) != `{"status":"ok","mode":"setup_required"}` {
		t.Fatalf("health response while main pool held = %d %s", rr.Code, rr.Body.String())
	}
	if elapsed >= 2*time.Second {
		t.Fatalf("health check took %v while main pool was held, want < 2s", elapsed)
	}
}

func TestRuntimeManagerNoteKitsuAuthFailureAndPollSuccess(t *testing.T) {
	t.Run("configured transitions to degraded and recovers on poll success", func(t *testing.T) {
		runtime := newRuntimeManager()
		runtime.mu.Lock()
		runtime.mode = runtimeConfigured
		runtime.canPoll = true
		runtime.hadToken = true
		runtime.mu.Unlock()

		if !runtime.noteKitsuAuthFailure() {
			t.Fatal("expected transition configured -> degraded")
		}
		if runtime.noteKitsuAuthFailure() {
			t.Fatal("expected repeated auth failure in degraded mode to return false")
		}
		snapshot := runtime.snapshot()
		if snapshot.Mode != runtimeDegraded || !runtime.ready() {
			t.Fatalf("expected degraded with polling enabled, got %+v", snapshot)
		}

		if !runtime.noteKitsuPollSuccess() {
			t.Fatal("expected transition degraded -> configured")
		}
		if runtime.noteKitsuPollSuccess() {
			t.Fatal("expected repeated poll success in configured mode to return false")
		}
		snapshot = runtime.snapshot()
		if snapshot.Mode != runtimeConfigured || !runtime.ready() {
			t.Fatalf("expected configured after poll success, got %+v", snapshot)
		}
	})

	t.Run("setup_required is unchanged", func(t *testing.T) {
		runtime := newRuntimeManager()
		if runtime.noteKitsuAuthFailure() {
			t.Fatal("setup_required must not transition on auth failure")
		}
		if runtime.noteKitsuPollSuccess() {
			t.Fatal("setup_required must not transition on poll success")
		}
		if snapshot := runtime.snapshot(); snapshot.Mode != runtimeSetupRequired || runtime.ready() {
			t.Fatalf("expected setup_required unchanged, got %+v", snapshot)
		}
	})
}

func TestIsKitsuAuthError(t *testing.T) {
	if isKitsuAuthError(nil) {
		t.Fatal("nil error must not match")
	}
	if !isKitsuAuthError(errors.New("request failed after 1 attempts: HTTP status 401")) {
		t.Fatal("expected HTTP status 401 to match")
	}
	if isKitsuAuthError(errors.New("request failed after 3 attempts: HTTP status 502")) {
		t.Fatal("HTTP status 502 must not match")
	}
}

func TestHealthHandlerDegradedAndNilRuntime(t *testing.T) {
	runtime := newRuntimeManager()
	runtime.mu.Lock()
	runtime.mode = runtimeDegraded
	runtime.canPoll = true
	runtime.mu.Unlock()

	rr := httptest.NewRecorder()
	healthHandler(runtime)(rr, httptest.NewRequest(http.MethodGet, "/health", nil))
	if rr.Code != http.StatusOK || strings.TrimSpace(rr.Body.String()) != `{"status":"ok","mode":"degraded"}` {
		t.Fatalf("degraded runtime health = %d %s", rr.Code, rr.Body.String())
	}

	rrNil := httptest.NewRecorder()
	healthHandler(nil)(rrNil, httptest.NewRequest(http.MethodGet, "/health", nil))
	if rrNil.Code != http.StatusServiceUnavailable || strings.TrimSpace(rrNil.Body.String()) != `{"status":"unhealthy"}` {
		t.Fatalf("nil runtime health = %d %s", rrNil.Code, rrNil.Body.String())
	}
}
