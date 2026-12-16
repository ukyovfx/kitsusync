package setup

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestDiscordChannelReplyIsMissing covers the Discord replies that prove a
// routed forum was deleted. Only HTTP 404 with error code 10003 (Unknown
// Channel) proves it; a 403 is a permission fault and other bodies leave the
// channel unverified, so the classification never rests on message text.
func TestDiscordChannelReplyIsMissing(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		want   bool
	}{
		{"unknown channel", http.StatusNotFound, `{"message":"Unknown Channel","code":10003}`, true},
		{"unknown channel with other message text", http.StatusNotFound, `{"message":"gone","code":10003}`, true},
		{"unknown channel code without message text", http.StatusNotFound, `{"code":10003}`, true},
		{"unknown guild", http.StatusNotFound, `{"message":"Unknown Guild","code":10004}`, false},
		{"unknown channel message but no code", http.StatusNotFound, `{"message":"Unknown Channel","code":0}`, false},
		{"empty not found body", http.StatusNotFound, "", false},
		{"bot cannot see the channel", http.StatusForbidden, `{"message":"Missing Access","code":50001}`, false},
		{"ok", http.StatusOK, `{"id":"444000111222333444","type":15}`, false},
		{"rate limited", http.StatusTooManyRequests, `{"message":"You are being rate limited.","retry_after":2.5}`, false},
		{"discord server error", http.StatusBadGateway, `{"message":"bad gateway"}`, false},
		{"unknown channel code on a non-404 status", http.StatusBadRequest, `{"message":"Unknown Channel","code":10003}`, false},
	}
	for _, tc := range cases {
		if got := discordChannelReplyIsMissing(tc.status, []byte(tc.body)); got != tc.want {
			t.Fatalf("%s: discordChannelReplyIsMissing(%d, %q) = %v, want %v", tc.name, tc.status, tc.body, got, tc.want)
		}
	}
}

// TestForumChannelMissingBannerReportsDeletedForum covers the owner report that
// a deleted Discord forum read as a permission problem. The banner must name
// the deletion and keep it apart from a permission fault and from a check that
// only failed this time.
func TestForumChannelMissingBannerReportsDeletedForum(t *testing.T) {
	db := newRoutingGapDB(t)
	t.Setenv("DISCORD_BOT_TOKEN", "test-bot-token")
	stubTaskTypeLister(t)
	stubTeamAndMembers(t, nil, []DiscordGuildMember{}, nil)

	oldGetter := forumPermissionGetter
	t.Cleanup(func() { forumPermissionGetter = oldGetter })
	settings := bannerTestForumSettings()

	// The shape verifyForumChannelExists returns after a 404 Unknown Channel,
	// wrapped the way the guild-wide scan wraps it.
	forumPermissionGetter = func(string, string, string) (int64, error) {
		return 0, fmt.Errorf("read forum channel: %w", &forumChannelMissingError{message: "Discord forum channel was not found"})
	}
	if lines := RefreshForumPermissionProblems(db, "p1", "Production One", settings, "test-bot-token"); len(lines) != 1 || lines[0] != "フォーラム Animation が見つかりません（削除された可能性があります）" {
		t.Fatalf("expected a missing-forum line, got %v", lines)
	}
	problems := LoadAllForumPermissionProblems(db)
	if len(problems) != 1 || !problems[0].CheckFailed || !problems[0].ChannelMissing || problems[0].Transient {
		t.Fatalf("expected one non-transient ChannelMissing problem, got %+v", problems)
	}
	if problems[0].ErrorDetail != "" {
		t.Fatalf("the missing-forum problem must not store a redundant detail, got %q", problems[0].ErrorDetail)
	}

	card := bannerTestProblemCard(t, db)
	if !strings.Contains(card, "Production One（Animation）のフォーラムが見つかりません（削除された可能性があります）") {
		t.Fatalf("expected the missing-forum wording in the banner, got: %s", card)
	}
	for _, unwanted := range []string{"権限を確認できませんでした", "権限が不足", "is-transient", "forum channel was not found"} {
		if strings.Contains(card, unwanted) {
			t.Fatalf("the missing-forum row must not contain %q: %s", unwanted, card)
		}
	}
	enCard := currentProblemCard("en", httptest.NewRequest(http.MethodGet, "/bot/admin/health?lang=en", nil), db, nil)
	if !strings.Contains(enCard, "The forum for Production One (Animation) was not found in Discord") {
		t.Fatalf("expected the English missing-forum wording, got: %s", enCard)
	}

	// A permission fault keeps its own wording, so the two stay distinguishable.
	forumPermissionGetter = func(string, string, string) (int64, error) {
		return 0, errors.New("Discord Bot roles could not be verified")
	}
	RefreshForumPermissionProblems(db, "p1", "Production One", settings, "test-bot-token")
	card = bannerTestProblemCard(t, db)
	if !strings.Contains(card, "Production One（Animation）のフォーラム権限を確認できませんでした") {
		t.Fatalf("expected the permission wording, got: %s", card)
	}
	if strings.Contains(card, "見つかりません") {
		t.Fatalf("a permission fault must not claim the forum is missing: %s", card)
	}
	problems = LoadAllForumPermissionProblems(db)
	if len(problems) != 1 || problems[0].ChannelMissing || !problems[0].CheckFailed {
		t.Fatalf("a permission fault must not be stored as ChannelMissing, got %+v", problems)
	}

	// A rate-limited check stays temporary, as it did before.
	forumPermissionGetter = func(string, string, string) (int64, error) {
		return 0, fmt.Errorf("%w after 3 retries", ErrDiscordRateLimited)
	}
	if lines := RefreshForumPermissionProblems(db, "p1", "Production One", settings, "test-bot-token"); len(lines) != 1 || !strings.Contains(lines[0], "一時的に確認できませんでした") {
		t.Fatalf("expected the temporary wording, got %v", lines)
	}
	problems = LoadAllForumPermissionProblems(db)
	if len(problems) != 1 || !problems[0].Transient || problems[0].ChannelMissing {
		t.Fatalf("a rate limit must stay transient, got %+v", problems)
	}
}

// TestCheckForumPermissionsReportsDeletedForum covers the legacy Japanese
// problem list, which must name the deletion too.
func TestCheckForumPermissionsReportsDeletedForum(t *testing.T) {
	oldGetter := forumPermissionGetter
	t.Cleanup(func() { forumPermissionGetter = oldGetter })
	forumPermissionGetter = func(string, string, string) (int64, error) {
		return 0, &forumChannelMissingError{message: "Discord forum channel was not found"}
	}

	lines := checkForumPermissions(bannerTestForumSettings(), "test-bot-token")
	if len(lines) != 1 || lines[0] != "フォーラム Animation が見つかりません（削除された可能性があります）" {
		t.Fatalf("expected a missing-forum line, got %v", lines)
	}
}
