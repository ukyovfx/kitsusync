package setup

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"app/src/model"
)

// stubGuildChannelCache serves one cached guild channel list so a Connections
// render never reaches Discord.
func stubCachedGuildChannels(t *testing.T, guildID, body string) {
	t.Helper()
	old := guildChannelListCache
	t.Cleanup(func() { guildChannelListCache = old })
	guildChannelListCache = &guildChannelsCache{
		ttl:     guildChannelCacheTTL,
		entries: map[string]*guildChannelCacheEntry{},
		loads:   map[string]*guildChannelLoad{},
		fetch: func(string, string) ([]byte, int, error) {
			return nil, 0, errors.New("Connections render must not fetch the guild channel list")
		},
		now: time.Now,
	}
	if guildID != "" {
		guildChannelListCache.entries[guildID] = &guildChannelCacheEntry{body: []byte(body), fetchedAt: time.Now()}
	}
}

func connectionsValueRow(label, value string) string {
	return `<div class="conn-kvrow"><span class="k">` + esc(label) + `</span><span class="v">` + esc(value) + `</span></div>`
}

// The normal Connections view states the saved alert targets as readable
// values instead of an editable control.
func TestConnectionsDisplayStatesAlertTargetsAsReadableRows(t *testing.T) {
	db := newSetupStateTestDB(t)
	if err := db.AutoMigrate(&model.UserMap{}); err != nil {
		t.Fatal(err)
	}
	if err := setRuntimeDiscordBotToken(db, "MTAxMDEwMTAxMDEwMTAxMDEwMTAxMDEuR2hK"); err != nil {
		t.Fatal(err)
	}
	if err := model.SetSettingWithError(db, "discord.guildID", "999999999999999999"); err != nil {
		t.Fatal(err)
	}
	if err := model.SetSettingWithError(db, AppOpsAlertChannelIDSettingKey, "123456789012345678"); err != nil {
		t.Fatal(err)
	}
	if err := model.SetSettingWithError(db, AppOpsAlertDMUserIDSettingKey, "223456789012345678"); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.UserMap{KitsuName: "Admin User", DiscordID: "223456789012345678", DiscordDisplayName: "admin-handle"}).Error; err != nil {
		t.Fatal(err)
	}
	stubCachedGuildChannels(t, "999999999999999999", `[{"id":"123456789012345678","name":"kitsusync-alerts","type":0}]`)

	body := renderConnectionsDisplayBodyWithHealthRaw("ja", httptest.NewRequest(http.MethodGet, "/bot/admin/bot?lang=ja", nil), db, "", "ok", "接続済み", "https://kitsu.example.test", "discord-bot-token", true, true)

	if !strings.Contains(body, connectionsValueRow(tr("ja", "connections.ops_alert_channel"), "#kitsusync-alerts")) {
		t.Fatalf("normal view did not state the alert channel as #kitsusync-alerts:\n%s", body)
	}
	// The recipient is named by the Kitsu user name, never by the stored
	// Discord server display name.
	if !strings.Contains(body, connectionsValueRow(tr("ja", "connections.ops_alert_dm_user"), "Admin User")) {
		t.Fatalf("normal view did not state the alert DM recipient by user name:\n%s", body)
	}
	if strings.Contains(body, `id="ops-alert-channel-id"`) || strings.Contains(body, `id="ops-alert-dm-user-id"`) {
		t.Fatal("normal view must not render the alert target controls")
	}
}

// An unset alert target says so in the value column instead of showing an
// empty box that could be mistaken for an input.
func TestConnectionsDisplayMarksUnsetAlertTargets(t *testing.T) {
	db := newSetupStateTestDB(t)
	stubCachedGuildChannels(t, "", "")
	body := renderConnectionsDisplayBodyWithHealthRaw("en", httptest.NewRequest(http.MethodGet, "/bot/admin/bot?lang=en", nil), db, "", "warning", "Not configured", "https://kitsu.example.test", "", false, false)

	notConfigured := tr("en", "wizard.not_configured")
	for _, label := range []string{tr("en", "connections.ops_alert_channel"), tr("en", "connections.ops_alert_dm_user")} {
		want := `<div class="conn-kvrow"><span class="k">` + esc(label) + `</span><span class="v is-unset">` + esc(notConfigured) + `</span></div>`
		if !strings.Contains(body, want) {
			t.Fatalf("normal view did not mark %q as unset:\n%s", label, body)
		}
	}
}

// The invite URL is one copyable line and the permission list is a closed
// disclosure that does not repeat its own label.
func TestDiscordInviteBlockIsOneCopyableLine(t *testing.T) {
	inviteURL := "https://discord.com/oauth2/authorize?client_id=987654321098765432&amp;permissions=292057861136&amp;scope=bot"
	for lang, label := range map[string]string{"en": "Required permissions", "ja": "必要な権限"} {
		invite := renderDiscordInviteBlock(lang, "987654321098765432")
		if got := strings.Count(invite, `class="conn-invite-link"`); got != 1 {
			t.Fatalf("%s invite block renders %d links, want one line", lang, got)
		}
		if !strings.Contains(invite, `<div class="conn-invite-line"><a class="conn-invite-link" href="`+inviteURL+`"`) {
			t.Fatalf("%s invite URL is not one linked line:\n%s", lang, invite)
		}
		if got := strings.Count(invite, `class="btn-ghost conn-copy-btn"`); got != 1 {
			t.Fatalf("%s invite block renders %d copy actions, want one", lang, got)
		}
		if !strings.Contains(invite, `data-copy-value="`+inviteURL+`"`) {
			t.Fatalf("%s invite block copy action carries no invite URL:\n%s", lang, invite)
		}
		if !strings.Contains(invite, `<details class="conn-invite-perms"><summary>`+esc(label)) {
			t.Fatalf("%s permission list is not a closed disclosure:\n%s", lang, invite)
		}
		if strings.Contains(invite, `<details class="conn-invite-perms" open`) {
			t.Fatalf("%s permission list must start closed:\n%s", lang, invite)
		}
		if got := strings.Count(invite, esc(label)); got != 1 {
			t.Fatalf("%s permission label appears %d times, want once:\n%s", lang, got, invite)
		}
	}
	ja := renderDiscordInviteBlock("ja", "987654321098765432")
	if !strings.Contains(ja, "チャンネルの管理、チャンネルを見る") || strings.Contains(ja, "必要な権限: チャンネルの管理") {
		t.Fatalf("Japanese permission list kept its own label inside the disclosure body:\n%s", ja)
	}
}

// A saved token is a read-only field-shaped mask: the value never renders and
// the normal view keeps no editable token control.
func TestConnectionsDisplayMasksSavedTokensAsReadOnlyFields(t *testing.T) {
	db := newSetupStateTestDB(t)
	t.Setenv(RuntimeSecretKeyFileEnv, filepath.Join(t.TempDir(), "runtime-secret.key"))
	if err := setRuntimeKitsuToken(db, "stored-kitsu-token"); err != nil {
		t.Fatal(err)
	}
	for lang, label := range map[string][2]string{
		"ja": {"Kitsu Bot APIトークン", "Discord Botトークン"},
		"en": {"Kitsu Bot API token", "Discord Bot Token"},
	} {
		body := renderConnectionsDisplayBodyWithHealth(lang, httptest.NewRequest("GET", "/bot/admin/bot?lang="+lang, nil), db, "", "ok", "Connected", "https://kitsu.example.test", "stored-discord-token", true, true)
		for _, name := range label {
			want := `<div class="conn-secret-field"><span class="conn-field-label">` + esc(name) + `</span><div class="conn-robox"><span aria-hidden="true">` + connectionSecretMask + `</span><span class="sr-only">` + esc(tr(lang, "connections.status_configured")) + `</span></div></div>`
			if !strings.Contains(body, want) {
				t.Fatalf("%s summary does not render %q as a masked read-only field:\n%s", lang, name, body)
			}
		}
		if got := strings.Count(body, connectionSecretMask); got != 2 {
			t.Fatalf("%s summary masks %d tokens, want 2", lang, got)
		}
		for _, secret := range []string{"stored-kitsu-token", "stored-discord-token", `type="password"`} {
			if strings.Contains(body, secret) {
				t.Fatalf("%s summary rendered %q", lang, secret)
			}
		}
	}
}

// The two service cards are stretch-aligned peers, so the shorter card's
// closing block absorbs the leftover height instead of leaving a bare gap.
func TestConnectionsSummaryCardsShareOneRowHeight(t *testing.T) {
	for _, want := range []string{
		`.connections-summary-grid{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:12px;align-items:stretch}`,
		`.connections-summary-grid>.connections-card>.connection-advanced-details{margin-top:auto}`,
		`.connections-card .connections-card-header+.conn-secret-field{margin-top:0}`,
		`.conn-robox{display:flex;align-items:center;min-height:36px;padding:0 12px;border:1px solid var(--line);border-radius:8px;background:rgba(0,0,0,.25);color:var(--muted-2);font-size:11px;letter-spacing:3px;overflow:hidden;white-space:nowrap}`,
	} {
		if !strings.Contains(adminThemeCSS, want) {
			t.Fatalf("connections summary contract missing %q", want)
		}
	}
}
