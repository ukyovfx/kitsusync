package setup

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

// warmGuildDirectoryCache injects the member and role list bodies as fresh
// snapshot entries, so the resolution reads them without any network effort.
// The injection is cleaned up afterwards.
func warmGuildDirectoryCache(t *testing.T, guildID, membersBody, rolesBody string) {
	t.Helper()
	fetchedAt := time.Now()
	guildMemberListCache.mu.Lock()
	guildMemberListCache.entries[guildID] = &guildDirectoryCacheEntry{body: []byte(membersBody), fetchedAt: fetchedAt}
	guildMemberListCache.mu.Unlock()
	guildRoleListCache.mu.Lock()
	guildRoleListCache.entries[guildID] = &guildDirectoryCacheEntry{body: []byte(rolesBody), fetchedAt: fetchedAt}
	guildRoleListCache.mu.Unlock()
	t.Cleanup(func() { invalidateGuildDirectory(guildID) })
}

// TestGuildAdministratorDiscordIDsFilteringAndDegradation filters the Guild's
// administrators out of the cached directory snapshots, so the fallback notify
// resolves through them.
func TestGuildAdministratorDiscordIDsFilteringAndDegradation(t *testing.T) {
	guildID := "123456789012345678"
	linkAdmin := "123456789012345601"
	linkMember := "123456789012345602"
	unknownHolder := "123456789012345603"
	rolelessMember := "123456789012345604"
	memberBody := `[
		{"user":{"id":"` + linkAdmin + `"},"roles":["123456789012345701"]},
		{"user":{"id":"` + linkMember + `"},"roles":["123456789012345702"]},
		{"user":{"id":"` + unknownHolder + `"},"roles":["123456789012345703"]},
		{"user":{"id":"` + rolelessMember + `"},"roles":[]},
		{"user":{"id":"guild-1"},"roles":["123456789012345701"]},
		{"user":{"id":"` + linkAdmin + `"},"roles":["123456789012345701"]}
	]`

	for _, tc := range []struct {
		name        string
		rolesBody   string
		want        string
		description string
	}{
		{
			name:        "only members holding an Administrator role resolve through",
			rolesBody:   `[{"id":"123456789012345701","permissions":"8"},{"id":"123456789012345702","permissions":"1024"}]`,
			want:        linkAdmin,
			description: "linkMember and the unknown-role holder fall off, and duplicate members deduplicate",
		},
		{
			name:        "unreadable permission bits degrade to not judgeable",
			rolesBody:   `[{"id":"123456789012345701","permissions":"8"},{"id":"123456789012345702","permissions":"not-a-number"}]`,
			want:        linkAdmin,
			description: "the unreadable role grants no provable admin, so its holders fall off",
		},
		{
			name:        "Administrator on the Everyone role resolves every linked member",
			rolesBody:   `[{"id":"` + guildID + `","permissions":"8"}]`,
			want:        strings.Join([]string{linkAdmin, linkMember, unknownHolder, rolelessMember}, ","),
			description: "the Everyone role shares the Guild's ID, and the synthetic member ID falls off the snowflake check",
		},
		{
			name:        "zero administrators resolve to no destination without an error",
			rolesBody:   `[{"id":"123456789012345701","permissions":"0"},{"id":"` + guildID + `","permissions":"0"}]`,
			want:        "",
			description: "role-less members judge against the Everyone bits and resolve to no destination",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			warmGuildDirectoryCache(t, guildID, memberBody, tc.rolesBody)

			ids := GuildAdministratorDiscordIDs(guildID, "synthetic-token")
			if got := strings.Join(ids, ","); got != tc.want {
				t.Fatalf("%s: got [%s], want [%s]", tc.description, got, tc.want)
			}
		})
	}
}

func TestGuildAdministratorDiscordIDsColdCacheLiveFetchSuccess(t *testing.T) {
	guildID := "123456789012345678"
	adminID := "123456789012345601"
	memberID := "123456789012345602"
	adminRoleID := "123456789012345701"
	memberRoleID := "123456789012345702"

	memberCache, memberCalls, _ := stubGuildDirectoryCache(t, true)
	roleCache, roleCalls, _ := stubGuildDirectoryCache(t, false)
	memberCache.fetch = func(gotGuildID, gotToken string) ([]byte, int, error) {
		memberCalls.Add(1)
		return []byte(`[
			{"user":{"id":"` + adminID + `"},"roles":["` + adminRoleID + `"]},
			{"user":{"id":"` + memberID + `"},"roles":["` + memberRoleID + `"]}
		]`), http.StatusOK, nil
	}
	roleCache.fetch = func(gotGuildID, gotToken string) ([]byte, int, error) {
		roleCalls.Add(1)
		return []byte(`[
			{"id":"` + adminRoleID + `","permissions":"8"},
			{"id":"` + memberRoleID + `","permissions":"1024"}
		]`), http.StatusOK, nil
	}

	ids := GuildAdministratorDiscordIDs(guildID, "synthetic-token")
	if got := strings.Join(ids, ","); got != adminID {
		t.Fatalf("cold cache live fetch: got [%s], want [%s]", got, adminID)
	}
	if memberCalls.Load() != 1 || roleCalls.Load() != 1 {
		t.Fatalf("expected 1 live fetch per cache, got members=%d roles=%d", memberCalls.Load(), roleCalls.Load())
	}

	// Second call hits the now-warm cache without extra live fetches.
	ids = GuildAdministratorDiscordIDs(guildID, "synthetic-token")
	if got := strings.Join(ids, ","); got != adminID {
		t.Fatalf("warm cache follow-up: got [%s], want [%s]", got, adminID)
	}
	if memberCalls.Load() != 1 || roleCalls.Load() != 1 {
		t.Fatalf("warm cache refetched unexpectedly: members=%d roles=%d", memberCalls.Load(), roleCalls.Load())
	}
}

func TestGuildAdministratorDiscordIDsColdCacheLiveFetchFailureDegradesToNil(t *testing.T) {
	guildID := "123456789012345678"
	adminID := "123456789012345601"
	adminRoleID := "123456789012345701"

	for _, tc := range []struct {
		name        string
		memberFetch func(string, string) ([]byte, int, error)
		roleFetch   func(string, string) ([]byte, int, error)
	}{
		{
			name: "member fetch transport error",
			memberFetch: func(string, string) ([]byte, int, error) {
				return nil, 0, errors.New("synthetic network error")
			},
			roleFetch: func(string, string) ([]byte, int, error) {
				return []byte(`[{"id":"` + adminRoleID + `","permissions":"8"}]`), http.StatusOK, nil
			},
		},
		{
			name: "role fetch HTTP 429 rate limit",
			memberFetch: func(string, string) ([]byte, int, error) {
				return []byte(`[{"user":{"id":"` + adminID + `"},"roles":["` + adminRoleID + `"]}]`), http.StatusOK, nil
			},
			roleFetch: func(string, string) ([]byte, int, error) {
				return []byte(`{"message":"You are being rate limited."}`), http.StatusTooManyRequests, nil
			},
		},
		{
			name: "member fetch HTTP 500",
			memberFetch: func(string, string) ([]byte, int, error) {
				return []byte(`{"message":"internal error"}`), http.StatusInternalServerError, nil
			},
			roleFetch: func(string, string) ([]byte, int, error) {
				return []byte(`[{"id":"` + adminRoleID + `","permissions":"8"}]`), http.StatusOK, nil
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			memberCache, _, _ := stubGuildDirectoryCache(t, true)
			roleCache, _, _ := stubGuildDirectoryCache(t, false)
			memberCache.fetch = tc.memberFetch
			roleCache.fetch = tc.roleFetch

			ids := GuildAdministratorDiscordIDs(guildID, "synthetic-token")
			if ids != nil {
				t.Fatalf("expected nil on failed live fetch, got %v", ids)
			}
		})
	}
}

// TestGuildAdministratorDiscordIDsPreservesRolesThroughLiveFetchRoundTrip
// drives the real guildMemberListBody HTTP -> unmarshal -> re-marshal round-trip
// and verifies that member role IDs survive caching so GuildAdministratorDiscordIDs
// resolves administrators from the cached body.
func TestGuildAdministratorDiscordIDsPreservesRolesThroughLiveFetchRoundTrip(t *testing.T) {
	guildID := "123456789012345678"
	adminID := "123456789012345601"
	memberID := "123456789012345602"
	adminRoleID := "123456789012345701"
	memberRoleID := "123456789012345702"

	invalidateGuildDirectory(guildID)
	t.Cleanup(func() { invalidateGuildDirectory(guildID) })

	oldTransport := http.DefaultTransport
	http.DefaultTransport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host != "discord.com" {
			return nil, fmt.Errorf("unexpected host: %s", req.URL.Host)
		}
		switch req.URL.Path {
		case "/api/v10/guilds/" + guildID + "/members":
			body := `[
				{"user":{"id":"` + adminID + `","username":"admin"},"nick":"Admin","roles":["` + adminRoleID + `"]},
				{"user":{"id":"` + memberID + `","username":"member"},"nick":"Member","roles":["` + memberRoleID + `"]}
			]`
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
		case "/api/v10/guilds/" + guildID + "/roles":
			body := `[
				{"id":"` + guildID + `","permissions":"0"},
				{"id":"` + adminRoleID + `","permissions":"8"},
				{"id":"` + memberRoleID + `","permissions":"1024"}
			]`
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
		default:
			return &http.Response{StatusCode: http.StatusNotFound, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"message":"not found"}`))}, nil
		}
	})
	t.Cleanup(func() { http.DefaultTransport = oldTransport })

	ids := GuildAdministratorDiscordIDs(guildID, "synthetic-token")
	if got := strings.Join(ids, ","); got != adminID {
		t.Fatalf("live fetch round-trip: got [%s], want [%s]", got, adminID)
	}
}
