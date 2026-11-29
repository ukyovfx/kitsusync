package setup

import (
	"app/src/api/kitsu"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"
)

// Admin GET handlers read Kitsu lists (projects, per-project task types,
// project team, task statuses, persons) through these short-TTL in-process
// caches. A warm entry is returned immediately; an expired entry is returned
// immediately while a background goroutine refreshes it (matching
// guildDirectoryCache). On a cold cache (no snapshot yet), the read runs
// synchronously so errors stay distinct from empty responses.
//
// Setup wizard endpoints (/bot/setup, /api/setup/*) do not use these caches
// and remain live. Any admin POST that saves Kitsu connection settings calls
// invalidateKitsuListCaches so changes take effect immediately.

const kitsuListCacheTTL = 60 * time.Second

type kitsuCacheEntry[T any] struct {
	value     T
	hasValue  bool
	fetchedAt time.Time
	lastErr   error
}

type kitsuCacheLoad[T any] struct {
	done  chan struct{}
	value T
	err   error
}

type kitsuTTLCache[T any] struct {
	mu       sync.Mutex
	ttl      time.Duration
	entries  map[string]*kitsuCacheEntry[T]
	loads    map[string]*kitsuCacheLoad[T]
	now      func() time.Time
	inflight sync.WaitGroup
}

func newKitsuTTLCache[T any](ttl time.Duration) *kitsuTTLCache[T] {
	return &kitsuTTLCache[T]{
		ttl:     ttl,
		entries: map[string]*kitsuCacheEntry[T]{},
		loads:   map[string]*kitsuCacheLoad[T]{},
		now:     time.Now,
	}
}

func (c *kitsuTTLCache[T]) refresh(key string, fetch func() (T, error)) (T, error) {
	c.mu.Lock()
	if load := c.loads[key]; load != nil {
		c.mu.Unlock()
		<-load.done
		return load.value, load.err
	}
	load := &kitsuCacheLoad[T]{done: make(chan struct{})}
	c.loads[key] = load
	c.mu.Unlock()

	value, err := fetch()
	load.value, load.err = value, err

	c.mu.Lock()
	delete(c.loads, key)
	entry := c.entries[key]
	if entry == nil {
		entry = &kitsuCacheEntry[T]{}
		c.entries[key] = entry
	}
	if err == nil {
		entry.value = value
		entry.hasValue = true
		entry.fetchedAt = c.now()
		entry.lastErr = nil
	} else {
		entry.lastErr = err
	}
	c.mu.Unlock()
	close(load.done)
	return value, err
}

func (c *kitsuTTLCache[T]) get(key string, fetch func() (T, error)) (T, error) {
	c.mu.Lock()
	entry := c.entries[key]
	if entry != nil && entry.hasValue {
		value := entry.value
		fresh := !entry.fetchedAt.Before(c.now().Add(-c.ttl))
		if !fresh && c.loads[key] == nil {
			c.inflight.Add(1)
			go func() {
				defer c.inflight.Done()
				_, _ = c.refresh(key, fetch)
			}()
		}
		c.mu.Unlock()
		return value, nil
	}
	c.mu.Unlock()
	return c.refresh(key, fetch)
}

func (c *kitsuTTLCache[T]) invalidateAll() {
	c.mu.Lock()
	c.entries = map[string]*kitsuCacheEntry[T]{}
	c.mu.Unlock()
}

var (
	kitsuProjectsCache     = newKitsuTTLCache[[]KitsuProject](kitsuListCacheTTL)
	kitsuTaskTypesCache    = newKitsuTTLCache[[]kitsu.TaskType](kitsuListCacheTTL)
	kitsuProjectTeamCache  = newKitsuTTLCache[[]kitsu.Person](kitsuListCacheTTL)
	kitsuTaskStatusesCache = newKitsuTTLCache[[]kitsu.TaskStatus](kitsuListCacheTTL)
	kitsuPersonsCache      = newKitsuTTLCache[[]KitsuPerson](kitsuListCacheTTL)
)

func invalidateKitsuListCaches() {
	kitsuProjectsCache.invalidateAll()
	kitsuTaskTypesCache.invalidateAll()
	kitsuProjectTeamCache.invalidateAll()
	kitsuTaskStatusesCache.invalidateAll()
	kitsuPersonsCache.invalidateAll()
	invalidateAdminReadinessCaches()
}

func kitsuCacheKey(parts ...string) string {
	h := sha256.New()
	for i, part := range parts {
		if i > 0 {
			_, _ = h.Write([]byte{0})
		}
		_, _ = h.Write([]byte(strings.TrimSpace(part)))
	}
	return hex.EncodeToString(h.Sum(nil))
}

func cachedKitsuProjects(baseURL, token string) ([]KitsuProject, error) {
	key := kitsuCacheKey(baseURL, token)
	return kitsuProjectsCache.get(key, func() ([]KitsuProject, error) {
		return ListKitsuProjectsWithCredentials(baseURL, token)
	})
}

func cachedSetupKitsuTaskTypes(db *gorm.DB, productionID string) []kitsu.TaskType {
	productionID = strings.TrimSpace(productionID)
	baseURL, token, ok := adminRuntimeKitsuDataSource(db)
	if !ok || productionID == "" {
		return nil
	}
	key := kitsuCacheKey(baseURL, token, productionID)
	taskTypes, err := kitsuTaskTypesCache.get(key, func() ([]kitsu.TaskType, error) {
		raw, fetchErr := kitsu.GetProjectTaskTypesWithCredentialsAndError(baseURL, token, productionID)
		if fetchErr != nil {
			return nil, fetchErr
		}
		return filterActiveTaskTypes(raw.Each), nil
	})
	if err != nil {
		return nil
	}
	return taskTypes
}

func cachedKitsuProjectTeam(baseURL, token, projectID string) ([]kitsu.Person, error) {
	projectID = strings.TrimSpace(projectID)
	key := kitsuCacheKey(baseURL, token, projectID)
	return kitsuProjectTeamCache.get(key, func() ([]kitsu.Person, error) {
		return kitsu.GetProjectTeamWithCredentialsAndError(baseURL, token, projectID)
	})
}

func cachedKitsuProjectParticipantsCount(db *gorm.DB, projectID string) int {
	projectID = strings.TrimSpace(projectID)
	if projectID == "" {
		return 0
	}
	if baseURL, token, ok := adminRuntimeKitsuDataSource(db); ok {
		team, err := cachedKitsuProjectTeam(baseURL, token, projectID)
		if err != nil {
			return 0
		}
		return len(team)
	}
	if strings.TrimSpace(os.Getenv("KitsuJWTToken")) == "" {
		return 0
	}
	key := kitsuCacheKey("env", kitsu.ConnectionKey(), projectID)
	team, err := kitsuProjectTeamCache.get(key, func() ([]kitsu.Person, error) {
		return kitsu.GetProjectTeam(projectID), nil
	})
	if err != nil {
		return 0
	}
	return len(team)
}

func cachedKitsuTaskStatuses() ([]kitsu.TaskStatus, error) {
	key := kitsuCacheKey("statuses", kitsu.ConnectionKey())
	return kitsuTaskStatusesCache.get(key, func() ([]kitsu.TaskStatus, error) {
		statuses, err := kitsu.GetTaskStatusesWithError()
		if err != nil {
			return nil, err
		}
		return statuses.Each, nil
	})
}

func cachedKitsuPersons(baseURL, token string) ([]KitsuPerson, error) {
	key := kitsuCacheKey(baseURL, token)
	return kitsuPersonsCache.get(key, func() ([]KitsuPerson, error) {
		return ListKitsuPersonsWithCredentials(baseURL, token)
	})
}
