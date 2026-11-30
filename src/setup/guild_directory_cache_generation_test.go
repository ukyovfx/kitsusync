package setup

import (
	"net/http"
	"testing"
	"time"
)

func waitForSignal(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
	}
}

// A fetch that started before an invalidation must not write its result back:
// the snapshot it carries predates the change that triggered the invalidation.
func TestGuildDirectoryCacheDiscardsAFetchStartedBeforeInvalidation(t *testing.T) {
	cache, _, _ := stubGuildDirectoryCache(t, true)
	started := make(chan struct{})
	release := make(chan struct{})
	cache.fetch = func(guildID, botToken string) ([]byte, int, error) {
		close(started)
		<-release
		return []byte(testGuildMemberListBody), http.StatusOK, nil
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _, _ = cache.refresh("g1", "tok")
	}()
	waitForSignal(t, started, "the fetch to start")
	cache.invalidate("g1")
	close(release)
	waitForSignal(t, done, "the fetch to finish")

	cache.mu.Lock()
	entry := cache.entries["g1"]
	loads := len(cache.loads)
	cache.mu.Unlock()
	if entry != nil && len(entry.body) > 0 {
		t.Fatalf("a fetch started before the invalidation wrote its result back: %s", entry.body)
	}
	if loads != 0 {
		t.Fatalf("finished load was left registered: %d", loads)
	}

	// The next fetch starts under the new generation and is kept.
	cache.fetch = func(guildID, botToken string) ([]byte, int, error) {
		return []byte(testGuildMemberListBody), http.StatusOK, nil
	}
	if _, _, err := cache.refresh("g1", "tok"); err != nil {
		t.Fatalf("refresh after invalidation: %v", err)
	}
	if view := cache.view("g1", "tok"); !view.hasData() || !view.fresh {
		t.Fatalf("a fetch started after the invalidation was not kept: %+v", view)
	}
}

// invalidateAll discards the fetches already running as well.
func TestGuildDirectoryCacheInvalidateAllDiscardsRunningFetch(t *testing.T) {
	cache, _, _ := stubGuildDirectoryCache(t, false)
	started := make(chan struct{})
	release := make(chan struct{})
	cache.fetch = func(guildID, botToken string) ([]byte, int, error) {
		close(started)
		<-release
		return []byte(testGuildRoleListBody), http.StatusOK, nil
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _, _ = cache.refresh("g1", "tok")
	}()
	waitForSignal(t, started, "the fetch to start")
	cache.invalidateAll()
	close(release)
	waitForSignal(t, done, "the fetch to finish")

	cache.mu.Lock()
	entry := cache.entries["g1"]
	cache.mu.Unlock()
	if entry != nil && len(entry.body) > 0 {
		t.Fatalf("a fetch started before invalidateAll wrote its result back: %s", entry.body)
	}
}

// A snapshot fetched with one bot token is never shown for another: after the
// token is replaced the old bot's members and roles are gone from view at once.
func TestGuildDirectoryCacheDoesNotServeAnotherBotsSnapshot(t *testing.T) {
	cache, calls, _ := stubGuildDirectoryCache(t, true)
	if _, _, err := cache.refresh("g1", "old-token"); err != nil {
		t.Fatalf("initial refresh: %v", err)
	}
	if view := cache.view("g1", "old-token"); !view.hasData() || !view.fresh {
		t.Fatalf("same token should be served from cache: %+v", view)
	}

	view := cache.view("g1", "new-token")
	if view.hasData() {
		t.Fatalf("the old bot's snapshot was served for the new token: %s", view.body)
	}
	// The miss starts a background fetch with the new token.
	cache.inflight.Wait()
	if got := calls.Load(); got != 2 {
		t.Fatalf("fetch calls = %d, want 2 (initial + new-token refetch)", got)
	}
	if view := cache.view("g1", "new-token"); !view.hasData() || !view.fresh {
		t.Fatalf("new token should be served once fetched: %+v", view)
	}
	// And the old token no longer matches the stored snapshot.
	if view := cache.view("g1", "old-token"); view.hasData() {
		t.Fatal("the replaced token still matched the snapshot")
	}
	cache.inflight.Wait()
}

// getOrRefresh (cold-cache path) honours the token binding too.
func TestGuildDirectoryCacheGetOrRefreshRefetchesForANewToken(t *testing.T) {
	cache, calls, _ := stubGuildDirectoryCache(t, true)
	if _, _, err := cache.getOrRefresh("g1", "old-token"); err != nil {
		t.Fatalf("initial: %v", err)
	}
	if _, _, err := cache.getOrRefresh("g1", "old-token"); err != nil {
		t.Fatalf("warm: %v", err)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("warm read refetched: %d calls", got)
	}
	if _, _, err := cache.getOrRefresh("g1", "new-token"); err != nil {
		t.Fatalf("new token: %v", err)
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("new token must trigger a synchronous refetch, calls = %d", got)
	}
}
