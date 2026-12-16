package setup

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"app/src/model"
)

// stubOpsAlertChannelLookups replaces the two Discord readers the Connections
// edit view uses, so no test reaches the network.
func stubOpsAlertChannelLookups(t *testing.T, channels func(guildID, botToken string) ([]DiscordGuildChannel, error)) {
	t.Helper()
	oldGuild := botGuildLister
	oldChannels := botGuildChannelLister
	t.Cleanup(func() {
		botGuildLister = oldGuild
		botGuildChannelLister = oldChannels
	})
	botGuildLister = func(botToken string) ([]DiscordGuild, error) {
		return []DiscordGuild{{ID: "999999999999999999", Name: "Studio"}}, nil
	}
	botGuildChannelLister = channels
}

// The ops alert channel is a selection in every state: with a live channel
// list, with only the cached snapshot, and with nothing to offer at all. It is
// never a free-text field the operator has to fill from memory.
func TestOpsAlertChannelFieldIsAlwaysASelection(t *testing.T) {
	db := newSetupStateTestDB(t)
	if err := setRuntimeDiscordBotToken(db, "test-bot-token"); err != nil {
		t.Fatal(err)
	}
	if err := model.SetSettingWithError(db, "discord.guildID", "999999999999999999"); err != nil {
		t.Fatal(err)
	}
	cachedBody := `[{"id":"123456789012345678","name":"kitsusync-alerts","type":0}]`

	// The live list fills the control.
	stubOpsAlertChannelLookups(t, func(string, string) ([]DiscordGuildChannel, error) {
		return []DiscordGuildChannel{{ID: "123456789012345678", Name: "kitsusync-alerts", Type: 0}}, nil
	})
	body := renderConnectionsEditFormWithHealth("en", httptest.NewRequest(http.MethodGet, "/bot/admin/bot?edit=1&lang=en", nil), db, "", "ok", "Connected", "https://kitsu.example.test", true, true, "Test Bot")
	if !strings.Contains(body, `<select id="ops-alert-channel-id" name="app_ops_alert_channel_id" onchange="this.form.submit()">`) {
		t.Fatalf("live channel list did not render the selection: %s", body)
	}
	if !strings.Contains(body, `<option value="123456789012345678">#kitsusync-alerts (123456789012345678)</option>`) {
		t.Fatalf("live channel list did not offer the channel: %s", body)
	}

	// A failed read still fills the control from the cached snapshot.
	stubOpsAlertChannelLookups(t, func(string, string) ([]DiscordGuildChannel, error) {
		return nil, errors.New("Discord channel list unavailable")
	})
	stubCachedGuildChannels(t, "999999999999999999", cachedBody)
	body = renderConnectionsEditFormWithHealth("en", httptest.NewRequest(http.MethodGet, "/bot/admin/bot?edit=1&lang=en", nil), db, "", "ok", "Connected", "https://kitsu.example.test", true, true, "Test Bot")
	if !strings.Contains(body, `<option value="123456789012345678">#kitsusync-alerts (123456789012345678)</option>`) {
		t.Fatalf("cached channel list did not fill the selection: %s", body)
	}

	// With no list at all the control stays a selection and says why.
	stubCachedGuildChannels(t, "", "")
	body = renderConnectionsEditFormWithHealth("en", httptest.NewRequest(http.MethodGet, "/bot/admin/bot?edit=1&lang=en", nil), db, "", "ok", "Connected", "https://kitsu.example.test", true, true, "Test Bot")
	if !strings.Contains(body, `<select id="ops-alert-channel-id" name="app_ops_alert_channel_id" onchange="this.form.submit()">`) {
		t.Fatalf("the control stopped being a selection when no channels could be read: %s", body)
	}
	if strings.Contains(body, `<input id="ops-alert-channel-id"`) {
		t.Fatalf("the ops alert channel must never be free text: %s", body)
	}
	if !strings.Contains(body, "Could not read the Discord channel list. Check the Bot connection.") {
		t.Fatalf("expected the unavailable note beside the empty selection: %s", body)
	}
}
