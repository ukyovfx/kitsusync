package setup

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"app/src/model"
)

func TestOpsAlertDMUserSettingRoundTripAndUI(t *testing.T) {
	db := newSetupStateTestDB(t)
	if err := db.AutoMigrate(&model.UserMap{}); err != nil {
		t.Fatal(err)
	}
	handler := BotHandlerWithRuntime(db, func() {}, func() bool { return true })

	// Save valid snowflake DM user ID.
	form := url.Values{
		"action":                   {"save_ops_alert_dm_user"},
		"app_ops_alert_dm_user_id": {"223456789012345678"},
	}
	req := httptest.NewRequest(http.MethodPost, "/bot/admin/bot?lang=en", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	handler(rec, req)
	if rec.Code != http.StatusSeeOther || !strings.Contains(rec.Header().Get("Location"), "msg=ops_alert_dm_user_saved") {
		t.Fatalf("save_ops_alert_dm_user = %d location=%q", rec.Code, rec.Header().Get("Location"))
	}
	if got := AppOpsAlertDMUserID(db); got != "223456789012345678" {
		t.Fatalf("AppOpsAlertDMUserID = %q, want 223456789012345678", got)
	}

	// Reject invalid non-snowflake DM user ID.
	badForm := url.Values{
		"action":                   {"save_ops_alert_dm_user"},
		"app_ops_alert_dm_user_id": {"not-a-snowflake"},
	}
	badReq := httptest.NewRequest(http.MethodPost, "/bot/admin/bot?lang=en", strings.NewReader(badForm.Encode()))
	badReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	badRec := httptest.NewRecorder()
	handler(badRec, badReq)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("invalid ops alert DM user status = %d, want 400", badRec.Code)
	}
	if got := AppOpsAlertDMUserID(db); got != "223456789012345678" {
		t.Fatalf("invalid save mutated setting to %q", got)
	}

	// Display view shows the saved DM user ID.
	display := renderConnectionsDisplayBodyWithHealth("en", httptest.NewRequest(http.MethodGet, "/bot/admin/bot?lang=en", nil), db, "", "ok", "Connected", "https://kitsu.example.test", "", true, false)
	if !strings.Contains(display, "Ops alert DM recipient") || !strings.Contains(display, "223456789012345678") {
		t.Fatalf("display view missing ops alert DM recipient: %s", display)
	}

	// Edit view renders text input fallback when no linked users exist.
	editFallback := renderConnectionsEditFormWithHealth("en", httptest.NewRequest(http.MethodGet, "/bot/admin/bot?edit=1&lang=en", nil), db, "", "ok", "Connected", "https://kitsu.example.test", true, false, "")
	if !strings.Contains(editFallback, `id="ops-alert-dm-user-id"`) || !strings.Contains(editFallback, `name="app_ops_alert_dm_user_id"`) {
		t.Fatalf("edit fallback missing ops alert DM user field: %s", editFallback)
	}
	if strings.Contains(editFallback, `<select id="ops-alert-dm-user-id"`) {
		t.Fatalf("expected text fallback when no linked users exist: %s", editFallback)
	}
	if got := strings.Count(editFallback, `connection-external-url-controls`); got != 1 {
		t.Fatalf("expected exactly 1 connection-external-url-controls in edit view, got %d", got)
	}

	// Edit view renders auto-save select when linked Discord users exist.
	if err := db.Create(&model.UserMap{
		KitsuName:          "Admin User",
		DiscordID:          "223456789012345678",
		DiscordDisplayName: "AdminDiscord",
	}).Error; err != nil {
		t.Fatal(err)
	}
	editSelect := renderConnectionsEditFormWithHealth("en", httptest.NewRequest(http.MethodGet, "/bot/admin/bot?edit=1&lang=en", nil), db, "", "ok", "Connected", "https://kitsu.example.test", true, false, "")
	if !strings.Contains(editSelect, `<select id="ops-alert-dm-user-id" name="app_ops_alert_dm_user_id" onchange="this.form.submit()">`) {
		t.Fatalf("expected auto-save select for ops alert DM user: %s", editSelect)
	}
	// The option is named by the user name, never by the stored Discord server
	// display name.
	if !strings.Contains(editSelect, `<option value="223456789012345678" selected>Admin User</option>`) {
		t.Fatalf("expected linked user option by user name in select: %s", editSelect)
	}
	if strings.Contains(editSelect, "AdminDiscord") {
		t.Fatalf("DM recipient must not be named by the Discord server display name: %s", editSelect)
	}

	// Clearing DM user ID removes the setting.
	clearForm := url.Values{
		"action":                   {"save_ops_alert_dm_user"},
		"app_ops_alert_dm_user_id": {""},
	}
	clearReq := httptest.NewRequest(http.MethodPost, "/bot/admin/bot?lang=en", strings.NewReader(clearForm.Encode()))
	clearReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	clearRec := httptest.NewRecorder()
	handler(clearRec, clearReq)
	if clearRec.Code != http.StatusSeeOther {
		t.Fatalf("clear ops alert DM user status = %d", clearRec.Code)
	}
	if got := AppOpsAlertDMUserID(db); got != "" {
		t.Fatalf("AppOpsAlertDMUserID after clear = %q, want empty", got)
	}
}

// The connections edit form submits save_discord with the token, channel,
// and DM fields together; that real path must save/clear the DM recipient
// and must not partially apply when one ID field is invalid.
func TestOpsAlertDMUserSaveDiscordPath(t *testing.T) {
	db := newSetupStateTestDB(t)
	oldValidate := validateDiscordBotTokenForSave
	validateDiscordBotTokenForSave = func(string) error { return nil }
	t.Cleanup(func() { validateDiscordBotTokenForSave = oldValidate })
	handler := BotHandlerWithRuntime(db, func() {}, func() bool { return true })

	post := func(form url.Values) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/bot/admin/bot?lang=en", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		addRecentBotEditSession(t, req)
		rec := httptest.NewRecorder()
		handler(rec, req)
		return rec
	}

	// Valid channel + DM together.
	rec := post(url.Values{
		"action":                   {"save_discord"},
		"bot_token":                {"valid-discord-token"},
		"app_ops_alert_channel_id": {"111222333444555666"},
		"app_ops_alert_dm_user_id": {"223456789012345678"},
	})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("save_discord = %d (%s)", rec.Code, rec.Body.String())
	}
	if got := AppOpsAlertChannelID(db); got != "111222333444555666" {
		t.Fatalf("channel = %q", got)
	}
	if got := AppOpsAlertDMUserID(db); got != "223456789012345678" {
		t.Fatalf("dm user = %q", got)
	}

	// Invalid DM: 400 and nothing else changes (no partial apply).
	rec = post(url.Values{
		"action":                   {"save_discord"},
		"bot_token":                {"valid-discord-token"},
		"app_ops_alert_channel_id": {"999888777666555444"},
		"app_ops_alert_dm_user_id": {"not-a-snowflake"},
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid DM save_discord = %d, want 400", rec.Code)
	}
	if got := AppOpsAlertChannelID(db); got != "111222333444555666" {
		t.Fatalf("channel changed on invalid DM save: %q", got)
	}
	if got := AppOpsAlertDMUserID(db); got != "223456789012345678" {
		t.Fatalf("dm user changed on invalid DM save: %q", got)
	}

	// Invalid channel: 400 and the DM recipient is untouched.
	rec = post(url.Values{
		"action":                   {"save_discord"},
		"bot_token":                {"valid-discord-token"},
		"app_ops_alert_channel_id": {"bogus"},
		"app_ops_alert_dm_user_id": {"999888777666555444"},
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid channel save_discord = %d, want 400", rec.Code)
	}
	if got := AppOpsAlertDMUserID(db); got != "223456789012345678" {
		t.Fatalf("dm user changed on invalid channel save: %q", got)
	}

	// Clearing the DM field through save_discord removes the setting.
	rec = post(url.Values{
		"action":                   {"save_discord"},
		"bot_token":                {"valid-discord-token"},
		"app_ops_alert_channel_id": {"111222333444555666"},
		"app_ops_alert_dm_user_id": {""},
	})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("clear DM save_discord = %d (%s)", rec.Code, rec.Body.String())
	}
	if got := AppOpsAlertDMUserID(db); got != "" {
		t.Fatalf("dm user after clear = %q, want empty", got)
	}
}
