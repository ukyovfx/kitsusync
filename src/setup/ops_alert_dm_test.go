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
	if !strings.Contains(editSelect, "AdminDiscord (223456789012345678)") {
		t.Fatalf("expected linked user option in select: %s", editSelect)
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
