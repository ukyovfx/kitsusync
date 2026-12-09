package setup

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"app/src/model"
)

func TestOpsAlertChannelSettingRoundTripAndUI(t *testing.T) {
	db := newSetupStateTestDB(t)
	handler := BotHandlerWithRuntime(db, func() {}, func() bool { return true })

	// Save valid snowflake channel ID.
	form := url.Values{
		"action":                   {"save_ops_alert_channel"},
		"app_ops_alert_channel_id": {"123456789012345678"},
	}
	req := httptest.NewRequest(http.MethodPost, "/bot/admin/bot?lang=en", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	handler(rec, req)
	if rec.Code != http.StatusSeeOther || !strings.Contains(rec.Header().Get("Location"), "msg=ops_alert_channel_saved") {
		t.Fatalf("save_ops_alert_channel = %d location=%q", rec.Code, rec.Header().Get("Location"))
	}
	if got := AppOpsAlertChannelID(db); got != "123456789012345678" {
		t.Fatalf("AppOpsAlertChannelID = %q, want 123456789012345678", got)
	}

	// Reject invalid non-snowflake channel ID.
	badForm := url.Values{
		"action":                   {"save_ops_alert_channel"},
		"app_ops_alert_channel_id": {"not-a-snowflake"},
	}
	badReq := httptest.NewRequest(http.MethodPost, "/bot/admin/bot?lang=en", strings.NewReader(badForm.Encode()))
	badReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	badRec := httptest.NewRecorder()
	handler(badRec, badReq)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("invalid ops alert channel status = %d, want 400", badRec.Code)
	}
	if got := AppOpsAlertChannelID(db); got != "123456789012345678" {
		t.Fatalf("invalid save mutated setting to %q", got)
	}

	// Display view shows the saved channel ID.
	display := renderConnectionsDisplayBodyWithHealth("en", httptest.NewRequest(http.MethodGet, "/bot/admin/bot?lang=en", nil), db, "", "ok", "Connected", "https://kitsu.example.test", "", true, false)
	if !strings.Contains(display, "Ops alert channel") || !strings.Contains(display, "123456789012345678") {
		t.Fatalf("display view missing ops alert channel: %s", display)
	}

	// Edit view renders text input fallback when bot/guild is not connected.
	editFallback := renderConnectionsEditFormWithHealth("en", httptest.NewRequest(http.MethodGet, "/bot/admin/bot?edit=1&lang=en", nil), db, "", "ok", "Connected", "https://kitsu.example.test", true, false, "")
	if !strings.Contains(editFallback, `id="ops-alert-channel-id"`) || !strings.Contains(editFallback, `name="app_ops_alert_channel_id"`) {
		t.Fatalf("edit fallback missing ops alert channel field: %s", editFallback)
	}
	if got := strings.Count(editFallback, `connection-external-url-controls`); got != 1 {
		t.Fatalf("expected exactly 1 connection-external-url-controls in edit view, got %d", got)
	}

	// Edit view renders auto-save select when bot+guild channels are available.
	if err := setRuntimeDiscordBotToken(db, "test-bot-token"); err != nil {
		t.Fatal(err)
	}
	if err := model.SetSettingWithError(db, "discord.guildID", "999999999999999999"); err != nil {
		t.Fatal(err)
	}
	oldGuildLister := botGuildLister
	oldChanLister := botGuildChannelLister
	t.Cleanup(func() {
		botGuildLister = oldGuildLister
		botGuildChannelLister = oldChanLister
	})
	botGuildLister = func(botToken string) ([]DiscordGuild, error) {
		return []DiscordGuild{{ID: "999999999999999999", Name: "Studio"}}, nil
	}
	botGuildChannelLister = func(guildID, botToken string) ([]DiscordGuildChannel, error) {
		return []DiscordGuildChannel{
			{ID: "123456789012345678", Name: "ops-alerts", Type: 0},
			{ID: "223456789012345678", Name: "voice-chat", Type: 2},
		}, nil
	}
	editSelect := renderConnectionsEditFormWithHealth("en", httptest.NewRequest(http.MethodGet, "/bot/admin/bot?edit=1&lang=en", nil), db, "", "ok", "Connected", "https://kitsu.example.test", true, true, "Test Bot")
	if !strings.Contains(editSelect, `<select id="ops-alert-channel-id" name="app_ops_alert_channel_id" onchange="this.form.submit()">`) {
		t.Fatalf("expected auto-save select for ops alert channel: %s", editSelect)
	}
	if !strings.Contains(editSelect, "#ops-alerts (123456789012345678)") || strings.Contains(editSelect, "voice-chat") {
		t.Fatalf("expected only text channels in select options: %s", editSelect)
	}

	// Clearing channel ID removes the setting.
	clearForm := url.Values{
		"action":                   {"save_ops_alert_channel"},
		"app_ops_alert_channel_id": {""},
	}
	clearReq := httptest.NewRequest(http.MethodPost, "/bot/admin/bot?lang=en", strings.NewReader(clearForm.Encode()))
	clearReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	clearRec := httptest.NewRecorder()
	handler(clearRec, clearReq)
	if clearRec.Code != http.StatusSeeOther {
		t.Fatalf("clear ops alert channel status = %d", clearRec.Code)
	}
	if got := AppOpsAlertChannelID(db); got != "" {
		t.Fatalf("AppOpsAlertChannelID after clear = %q, want empty", got)
	}
}
