package setup

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func resetDiscordBotRateGateForTest(t *testing.T) {
	t.Helper()
	discordBotGateMu.Lock()
	discordBotGateUntil = time.Time{}
	discordBotGateMu.Unlock()
	t.Cleanup(func() {
		discordBotGateMu.Lock()
		discordBotGateUntil = time.Time{}
		discordBotGateMu.Unlock()
	})
}

func TestBotDoRateLimitRetrySucceeds(t *testing.T) {
	resetDiscordBotRateGateForTest(t)

	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := attempts.Add(1)
		if n == 1 {
			w.Header().Set("Retry-After", "0.02")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"retry_after":0.02}`))
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	body, status, err := botDo(http.MethodGet, srv.URL+"/test", nil, "bot-token")
	if err != nil {
		t.Fatalf("expected retry to succeed, got err: %v", err)
	}
	if status != http.StatusOK || string(body) != `{"ok":true}` {
		t.Fatalf("unexpected response: status=%d body=%s", status, string(body))
	}
	if got := attempts.Load(); got != 2 {
		t.Fatalf("expected 2 attempts, got %d", got)
	}
}

func TestBotDoRateLimitExhaustedReturnsSentinelAndSharesGate(t *testing.T) {
	resetDiscordBotRateGateForTest(t)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "0.05")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"retry_after":0.05}`))
	}))
	defer srv.Close()

	_, status, err := botDo(http.MethodGet, srv.URL+"/exhaust", nil, "bot-token")
	if err == nil {
		t.Fatal("expected error when 429 retries are exhausted")
	}
	if status != http.StatusTooManyRequests {
		t.Fatalf("expected status 429, got %d", status)
	}
	if !errors.Is(err, ErrDiscordRateLimited) {
		t.Fatalf("expected errors.Is(err, ErrDiscordRateLimited), got %v", err)
	}

	// Subsequent caller should observe the shared rate-limit gate before hitting the server.
	discordBotGateMu.Lock()
	until := discordBotGateUntil
	discordBotGateMu.Unlock()
	if time.Until(until) <= 0 {
		t.Fatalf("expected shared discordBotGateUntil to be in the future, got %v", until)
	}
}
