package setup

import (
	"app/src/model"
	"os"
	"sync"
	"time"

	"gorm.io/gorm"
)

// Admin GET handlers resolve the reachable Kitsu host (DiscoverKitsuHost ->
// probeKitsu) and fallback Kitsu status (checkKitsuStatus) through these
// short-TTL in-process caches so a single page render probes Kitsu at most
// once and subsequent renders within the TTL perform zero Kitsu HTTP calls.
//
// Unlike kitsuTTLCache (which serves stale-while-revalidate for lists),
// readiness caches refresh synchronously on expiry so outages are never masked
// behind a stale "ok". Failures are cached with a much shorter TTL (5 s) so
// intra-request duplicates still coalesce without hiding a recovery.
//
// Setup wizard (/bot/setup, /api/setup/*), login, and runtime startup paths do
// not use these caches and remain live. Any admin POST that saves Kitsu or
// Discord connection settings calls invalidateAdminReadinessCaches.

const (
	adminReadinessSuccessTTL = 20 * time.Second
	adminReadinessFailureTTL = 5 * time.Second
)

type adminReadinessEntry[T any] struct {
	value     T
	ok        bool
	expiresAt time.Time
}

type adminReadinessLoad[T any] struct {
	done  chan struct{}
	value T
}

type adminReadinessCache[T any] struct {
	mu         sync.Mutex
	successTTL time.Duration
	failureTTL time.Duration
	generation uint64
	entries    map[string]*adminReadinessEntry[T]
	loads      map[string]*adminReadinessLoad[T]
	now        func() time.Time
}

func newAdminReadinessCache[T any](successTTL, failureTTL time.Duration) *adminReadinessCache[T] {
	return &adminReadinessCache[T]{
		successTTL: successTTL,
		failureTTL: failureTTL,
		entries:    map[string]*adminReadinessEntry[T]{},
		loads:      map[string]*adminReadinessLoad[T]{},
		now:        time.Now,
	}
}

func (c *adminReadinessCache[T]) get(key string, fetch func() (T, bool)) T {
	c.mu.Lock()
	if entry := c.entries[key]; entry != nil && c.now().Before(entry.expiresAt) {
		val := entry.value
		c.mu.Unlock()
		return val
	}
	if load := c.loads[key]; load != nil {
		c.mu.Unlock()
		<-load.done
		return load.value
	}
	gen := c.generation
	load := &adminReadinessLoad[T]{done: make(chan struct{})}
	c.loads[key] = load
	c.mu.Unlock()

	value, ok := fetch()
	load.value = value

	c.mu.Lock()
	delete(c.loads, key)
	if c.generation == gen {
		ttl := c.successTTL
		if !ok {
			ttl = c.failureTTL
		}
		if ttl > 0 {
			c.entries[key] = &adminReadinessEntry[T]{
				value:     value,
				ok:        ok,
				expiresAt: c.now().Add(ttl),
			}
		}
	}
	c.mu.Unlock()
	close(load.done)
	return value
}

func (c *adminReadinessCache[T]) invalidateAll() {
	c.mu.Lock()
	c.generation++
	c.entries = map[string]*adminReadinessEntry[T]{}
	c.mu.Unlock()
}

var (
	adminKitsuHostCache   = newAdminReadinessCache[KitsuHostDiscoveryResult](adminReadinessSuccessTTL, adminReadinessFailureTTL)
	adminKitsuStatusCache = newAdminReadinessCache[KitsuStatusInfo](adminReadinessSuccessTTL, adminReadinessFailureTTL)
)

func invalidateAdminReadinessCaches() {
	adminKitsuHostCache.invalidateAll()
	adminKitsuStatusCache.invalidateAll()
}

func adminKitsuHostCacheKey(db *gorm.DB) string {
	var savedHost, savedAPI, kitsuToken, discordToken string
	if db != nil {
		savedHost = model.GetSetting(db, "kitsu.hostname")
		savedAPI = model.GetSetting(db, KitsuAPIBaseURLSettingKey)
		kitsuToken = model.GetSetting(db, RuntimeKitsuTokenSettingKey)
		discordToken = model.GetSetting(db, RuntimeDiscordBotTokenSettingKey)
	}
	return kitsuCacheKey(
		"admin-host",
		osKitsuHostname(),
		os.Getenv("KITSU_API_BASE_URL"),
		os.Getenv("KitsuJWTToken"),
		os.Getenv(localProfileEnv),
		os.Getenv("KITSUSYNC_LOCAL_KITSU_HOST"),
		savedHost,
		savedAPI,
		kitsuToken,
		discordToken,
	)
}

func adminDiscoverKitsuHost(db *gorm.DB) KitsuHostDiscoveryResult {
	key := adminKitsuHostCacheKey(db)
	return adminKitsuHostCache.get(key, func() (KitsuHostDiscoveryResult, bool) {
		res := DiscoverKitsuHost(db)
		return res, res.RuntimeHost != ""
	})
}

func adminKitsuHostForUI(db *gorm.DB) string {
	if discovered := adminDiscoverKitsuHost(db); discovered.RuntimeHost != "" {
		return discovered.RuntimeHost
	}
	return ""
}

// AdminKitsuHostForUI returns the cached reachable Kitsu host for admin GET
// route wrappers so warm admin page loads perform zero live discovery probes.
func AdminKitsuHostForUI(db *gorm.DB) string {
	return adminKitsuHostForUI(db)
}

func cachedAdminKitsuStatus(kitsuHost string) KitsuStatusInfo {
	key := kitsuCacheKey("admin-status", normalizeKitsuHostname(kitsuHost), os.Getenv("KitsuJWTToken"))
	return adminKitsuStatusCache.get(key, func() (KitsuStatusInfo, bool) {
		info := checkKitsuStatus(kitsuHost)
		return info, info.Authenticated
	})
}
