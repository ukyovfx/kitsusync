package setup

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"app/src/model"
)

func bannerTestForumSettings() model.ProductionForumSettings {
	return model.ProductionForumSettings{
		Config: model.ProductionForumConfig{ProductionID: "p1", GuildID: bannerTestGuildID},
		Routes: []model.ProductionForumRoute{{ProductionID: "p1", TaskTypeID: "tt-anim", TaskTypeName: "Animation", ForumChannelID: "444000111222333444"}},
	}
}

// TestCurrentProblemCardWeakensTransientForumPermissionFailure covers the
// owner report that a Discord rate limit filled the banner with what looks like
// a persistent permission fault: a check that could not run must read as a
// temporary state, and the raw Discord detail stays out of the banner.
func TestCurrentProblemCardWeakensTransientForumPermissionFailure(t *testing.T) {
	db := newRoutingGapDB(t)
	t.Setenv("DISCORD_BOT_TOKEN", "test-bot-token")
	stubTaskTypeLister(t)
	stubTeamAndMembers(t, nil, []DiscordGuildMember{}, nil)

	oldGetter := forumPermissionGetter
	t.Cleanup(func() { forumPermissionGetter = oldGetter })
	settings := bannerTestForumSettings()

	// botDo's shape once its 429 retries run out.
	forumPermissionGetter = func(string, string, string) (int64, error) {
		return 0, fmt.Errorf("%w after 3 retries: https://discord.com/api/v10/guilds/1/roles", ErrDiscordRateLimited)
	}
	if lines := RefreshForumPermissionProblems(db, "p1", "Production One", settings, "test-bot-token"); len(lines) != 1 || !strings.Contains(lines[0], "一時的に確認できませんでした") {
		t.Fatalf("expected a temporary-check line, got %v", lines)
	}
	problems := LoadAllForumPermissionProblems(db)
	if len(problems) != 1 || !problems[0].CheckFailed || !problems[0].Transient {
		t.Fatalf("expected one transient CheckFailed problem, got %+v", problems)
	}

	card := bannerTestProblemCard(t, db)
	if !strings.Contains(card, "Production One（Animation）のフォーラム権限を一時的に確認できませんでした") {
		t.Fatalf("expected the temporary wording in the banner, got: %s", card)
	}
	if !strings.Contains(card, `class="current-problem-row is-transient"`) {
		t.Fatalf("expected the transient row style, got: %s", card)
	}
	for _, leaked := range []string{"discord.com", "after 3 retries"} {
		if strings.Contains(card, leaked) {
			t.Fatalf("transient row must not repeat the raw Discord detail %q: %s", leaked, card)
		}
	}

	// A real permission fault keeps the existing wording and its detail.
	forumPermissionGetter = func(string, string, string) (int64, error) {
		return 0, errors.New("Discord Bot roles could not be verified")
	}
	RefreshForumPermissionProblems(db, "p1", "Production One", settings, "test-bot-token")
	card = bannerTestProblemCard(t, db)
	if strings.Contains(card, "一時的に確認できませんでした") {
		t.Fatalf("a persistent fault must not be shown as temporary: %s", card)
	}
	if !strings.Contains(card, "Production One（Animation）のフォーラム権限を確認できませんでした (Discord Bot roles could not be verified)") {
		t.Fatalf("expected the persistent wording with its detail, got: %s", card)
	}
	if strings.Contains(card, "is-transient") {
		t.Fatalf("a persistent fault must not use the transient row style: %s", card)
	}
}

// TestForumPermissionReadErrorClassifiesTransientFailures covers which Discord
// read failures a later check clears: an exhausted 429, a request that never
// completed, and a server-side error. Permission and not-found replies stay
// persistent so a real fault is not played down.
func TestForumPermissionReadErrorClassifiesTransientFailures(t *testing.T) {
	const message = "Discord Bot roles could not be verified"
	cases := []struct {
		name      string
		status    int
		err       error
		transient bool
	}{
		{"rate limit exhausted", http.StatusTooManyRequests, ErrDiscordRateLimited, true},
		{"request never completed", 0, errors.New("dial tcp: i/o timeout"), true},
		{"discord server error", http.StatusBadGateway, nil, true},
		{"missing permission", http.StatusForbidden, nil, false},
		{"unauthenticated", http.StatusUnauthorized, nil, false},
		{"not found", http.StatusNotFound, nil, false},
	}
	for _, tc := range cases {
		got := forumPermissionReadError(message, tc.status, tc.err)
		if got.Error() != message {
			t.Fatalf("%s: message changed to %q", tc.name, got.Error())
		}
		if isTransientForumPermissionFailure(got) != tc.transient {
			t.Fatalf("%s: transient = %v, want %v", tc.name, !tc.transient, tc.transient)
		}
	}

	// A getter that returns the rate-limit sentinel itself is transient too.
	if !isTransientForumPermissionFailure(fmt.Errorf("read roles: %w", ErrDiscordRateLimited)) {
		t.Fatal("expected a wrapped rate-limit sentinel to be transient")
	}
	if isTransientForumPermissionFailure(errors.New("Discord Bot roles could not be verified")) {
		t.Fatal("expected a plain permission error to stay persistent")
	}
}
