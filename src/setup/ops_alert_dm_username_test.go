package setup

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"app/src/model"
)

// The ops alert DM recipient is named by the Discord account username, never by
// the display name or nickname the account carries on the server, and never by
// the stored server display name.
func TestOpsAlertDMUserLabelUsesDiscordUsername(t *testing.T) {
	db := newSetupStateTestDB(t)
	if err := db.AutoMigrate(&model.UserMap{}); err != nil {
		t.Fatal(err)
	}
	if err := setRuntimeDiscordBotToken(db, "test-bot-token"); err != nil {
		t.Fatal(err)
	}
	if err := model.SetSettingWithError(db, "discord.guildID", "999999999999999999"); err != nil {
		t.Fatal(err)
	}
	if err := model.SetSettingWithError(db, AppOpsAlertDMUserIDSettingKey, "223456789012345678"); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.UserMap{KitsuName: "Admin User", DiscordID: "223456789012345678", DiscordDisplayName: "AdminDiscord"}).Error; err != nil {
		t.Fatal(err)
	}
	cache, _, _ := stubGuildDirectoryCache(t, true)
	seedGuildDirectory(t, cache, "999999999999999999",
		`[{"user":{"id":"223456789012345678","username":"admin-handle","global_name":"Admin Display"},"nick":"Server Nick","roles":[],"joined_at":"2024-01-01T00:00:00Z"}]`)

	edit := renderConnectionsEditFormWithHealth("en", httptest.NewRequest(http.MethodGet, "/bot/admin/bot?edit=1&lang=en", nil), db, "", "ok", "Connected", "https://kitsu.example.test", true, true, "Test Bot")
	if !strings.Contains(edit, `<option value="223456789012345678" selected>@admin-handle</option>`) {
		t.Fatalf("DM recipient option was not the Discord username: %s", edit)
	}
	for _, gone := range []string{"Admin Display", "Server Nick", "AdminDiscord"} {
		if strings.Contains(edit, gone) {
			t.Fatalf("DM recipient must not be named by %q: %s", gone, edit)
		}
	}

	display := renderConnectionsDisplayBodyWithHealth("en", httptest.NewRequest(http.MethodGet, "/bot/admin/bot?lang=en", nil), db, "", "ok", "Connected", "https://kitsu.example.test", "test-bot-token", true, true)
	if !strings.Contains(display, "@admin-handle") {
		t.Fatalf("normal view did not state the DM recipient by username: %s", display)
	}
	for _, gone := range []string{"Admin Display", "Server Nick", "AdminDiscord"} {
		if strings.Contains(display, gone) {
			t.Fatalf("normal view must not show %q: %s", gone, display)
		}
	}
}
