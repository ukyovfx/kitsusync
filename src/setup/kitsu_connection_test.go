package setup

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"app/src/model"
)

func TestBotHandlerRejectsRuntimeCredentialsWithoutEndpoint(t *testing.T) {
	db := newSetupStateTestDB(t)
	form := url.Values{"kitsu_runtime_email": {"manager@example.test"}, "kitsu_runtime_password": {"not-a-real-secret"}}
	req := httptest.NewRequest(http.MethodPost, "/bot/admin/bot?lang=en", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rr := httptest.NewRecorder()

	BotHandler(db, nil)(rr, req)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("expected missing endpoint to be rejected, got %d", rr.Code)
	}
	body := rr.Body.String()
	if strings.Contains(body, "status=0") || strings.Contains(body, "category=network") || strings.Contains(body, "host.docker.internal") {
		t.Fatal("did not expect raw network diagnostics in the response")
	}
	if got := model.GetSetting(db, "kitsu.hostname"); got != "" {
		t.Fatalf("did not expect endpoint persistence on rejected input: %q", got)
	}
}

func TestConnectionsSaveDiscordDoesNotValidateKitsu(t *testing.T) {
	db := newSetupStateTestDB(t)
	model.SetSetting(db, RuntimeKitsuEmailSettingKey, "existing@example.test")
	oldValidator := validateDiscordBotTokenForSave
	validateDiscordBotTokenForSave = func(string) error { return nil }
	defer func() { validateDiscordBotTokenForSave = oldValidator }()

	form := url.Values{"action": {"save_discord"}, "bot_token": {"new-token-for-test"}}
	req := httptest.NewRequest(http.MethodPost, "/bot/admin/bot", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	addRecentBotEditSession(t, req)
	rr := httptest.NewRecorder()
	BotHandler(db, nil)(rr, req)
	if rr.Code != http.StatusSeeOther || !strings.Contains(rr.Header().Get("Location"), "discord_saved") {
		t.Fatalf("expected Discord-only save redirect, got %d %q", rr.Code, rr.Header().Get("Location"))
	}
	if model.GetSetting(db, RuntimeKitsuEmailSettingKey) != "existing@example.test" {
		t.Fatal("Discord-only save changed Kitsu settings")
	}
}

func TestConnectionsSaveDiscordEmptyIsDiscordSpecific(t *testing.T) {
	t.Setenv("DISCORD_BOT_TOKEN", "")
	db := newSetupStateTestDB(t)
	model.SetSetting(db, RuntimeKitsuEmailSettingKey, "existing@example.test")
	form := url.Values{"action": {"save_discord"}}
	req := httptest.NewRequest(http.MethodPost, "/bot/admin/bot?lang=en", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	addRecentBotEditSession(t, req)
	rr := httptest.NewRecorder()
	BotHandler(db, nil)(rr, req)
	if rr.Code != http.StatusBadRequest || !strings.Contains(rr.Body.String(), "Discord Bot Token") {
		t.Fatalf("expected Discord-specific validation error, got %d", rr.Code)
	}
	if strings.Contains(rr.Body.String(), "Kitsu連携アカウント") || strings.Contains(rr.Body.String(), "Kitsu password") {
		t.Fatal("did not expect Kitsu validation during Discord-only save")
	}
}

func TestConnectionsSaveKitsuRetainsStoredPassword(t *testing.T) {
	t.Setenv(RuntimeSecretKeyFileEnv, filepath.Join(t.TempDir(), "runtime-secret.key"))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/status" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"name":"Zou","database-up":true,"event-stream-up":true,"job-queue-up":true,"key-value-store-up":true,"version":"0.11.3"}`))
			return
		}
		if r.URL.Path == "/api/auth/authenticated" {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"id":"bot-id","full_name":"KitsuSync Bot","is_bot":true}`))
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer server.Close()

	db := newSetupStateTestDB(t)
	form := url.Values{"action": {"save_kitsu"}, "kitsu_hostname": {server.URL}, "kitsu_bot_token": {"test-bot-token"}}
	req := httptest.NewRequest(http.MethodPost, "/bot/admin/bot", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	addRecentBotEditSession(t, req)
	rr := httptest.NewRecorder()
	BotHandler(db, nil)(rr, req)
	if rr.Code != http.StatusSeeOther || !strings.Contains(rr.Header().Get("Location"), "kitsu_bot_saved") {
		t.Fatalf("expected Kitsu save redirect, got %d %q", rr.Code, rr.Header().Get("Location"))
	}
	if StoredRuntimeKitsuToken(db) == "" {
		t.Fatal("validated Kitsu Bot token was not stored")
	}
}

func TestConnectionsSaveKitsuStoresExternalURLSeparately(t *testing.T) {
	t.Setenv(RuntimeSecretKeyFileEnv, filepath.Join(t.TempDir(), "runtime-secret.key"))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/status" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"name":"Zou","database-up":true,"event-stream-up":true,"job-queue-up":true,"key-value-store-up":true,"version":"0.11.3"}`))
			return
		}
		if r.URL.Path == "/api/auth/authenticated" {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"id":"bot-id","full_name":"KitsuSync Bot","is_bot":true}`))
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer server.Close()

	db := newSetupStateTestDB(t)
	form := url.Values{
		"action":             {"save_kitsu"},
		"kitsu_hostname":     {server.URL},
		"kitsu_bot_token":    {"test-bot-token"},
		"kitsu_external_url": {"https://kitsu.example.test/"},
	}
	req := httptest.NewRequest(http.MethodPost, "/bot/admin/bot", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	addRecentBotEditSession(t, req)
	rr := httptest.NewRecorder()
	BotHandler(db, nil)(rr, req)
	if rr.Code != http.StatusSeeOther {
		t.Fatalf("expected Kitsu save redirect, got %d", rr.Code)
	}
	if got := ExternalKitsuURL(db); got != "https://kitsu.example.test" {
		t.Fatalf("external URL = %q, want normalized external URL", got)
	}
	if got := model.GetSetting(db, KitsuDisplayURLSettingKey); got != server.URL {
		t.Fatalf("display URL = %q, want original submitted URL", got)
	}
	if got := strings.TrimRight(model.GetSetting(db, "kitsu.hostname"), "/"); got != strings.TrimRight(server.URL, "/") {
		t.Fatalf("internal host = %q, public URL overwrote it", got)
	}
}

func TestConnectionsRecheckKitsuUsesStoredTokenWithoutRenderingIt(t *testing.T) {
	t.Setenv(RuntimeSecretKeyFileEnv, filepath.Join(t.TempDir(), "runtime-secret.key"))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/status" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"name":"Zou","database-up":true,"event-stream-up":true,"job-queue-up":true,"key-value-store-up":true,"version":"0.11.3"}`))
			return
		}
		if r.URL.Path == "/api/auth/authenticated" {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"id":"bot-id","full_name":"KitsuSync Bot","is_bot":true}`))
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer server.Close()

	db := newSetupStateTestDB(t)
	if err := setRuntimeKitsuToken(db, "stored-token-for-recheck"); err != nil {
		t.Fatalf("store Kitsu test token: %v", err)
	}
	form := url.Values{"action": {"save_kitsu"}, "kitsu_hostname": {server.URL}}
	req := httptest.NewRequest(http.MethodPost, "/bot/admin/bot", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	addRecentBotEditSession(t, req)
	rr := httptest.NewRecorder()
	BotHandler(db, nil)(rr, req)
	if rr.Code != http.StatusSeeOther || !strings.Contains(rr.Header().Get("Location"), "kitsu_bot_saved") {
		t.Fatalf("expected stored-token recheck redirect, got %d %q", rr.Code, rr.Header().Get("Location"))
	}
	if !strings.Contains(rr.Header().Get("Location"), "/bot/admin/bot") {
		t.Fatal("recheck did not return to connections")
	}
}

func TestConnectionsEditFormSeparatesKitsuAndDiscordFields(t *testing.T) {
	t.Setenv("DISCORD_BOT_TOKEN", "")
	db := newSetupStateTestDB(t)
	model.SetSetting(db, ExternalKitsuURLSettingKey, "https://external.kitsu.example.test")
	req := httptest.NewRequest("GET", "/bot/admin/bot?edit=1&lang=en", nil)
	body := renderConnectionsEditFormWithHealth("en", req, db, "Review connections separately.", "bad", "Action required", "http://host.docker.internal:8080", false, false, "")

	if !strings.Contains(body, `name="kitsu_hostname"`) {
		t.Fatal("expected a named Kitsu hostname field")
	}
	for _, want := range []string{`name="kitsu_external_url"`, `id="external-kitsu-url-form"`, `name="action" value="save_external_kitsu_url"`, "Kitsu address your team opens", "Used for links and card images in Discord notifications.", "Check link", "Save"} {
		if !strings.Contains(body, want) {
			t.Fatalf("external Kitsu URL field missing %q", want)
		}
	}
	if !strings.Contains(body, `id="save-external-kitsu-url" type="submit" form="external-kitsu-url-form" class="btn sm" disabled`) {
		t.Fatal("external URL Save must start disabled until the field changes")
	}
	controls := body[strings.Index(body, `<div class="connection-external-url-controls">`):]
	controls = controls[:strings.Index(controls, `</div>`)]
	if !strings.Contains(controls, `id="kitsu-external-url"`) || !strings.Contains(controls, `>Check link</a>`) || !strings.Contains(controls, `id="save-external-kitsu-url"`) {
		t.Fatal("External Kitsu URL, Check link and Save must share one control row")
	}
	if !strings.Contains(body, `data-initial-value="https://external.kitsu.example.test"`) {
		t.Fatal("external URL field must retain its saved value as the change baseline")
	}
	if strings.Contains(body, "externalURLSaveButton.disabled=externalURL.value===externalURL.getAttribute('data-initial-value')") == false {
		t.Fatal("external URL Save must enable only after the value changes")
	}
	if strings.Contains(body, `name="kitsu_runtime_email"`) || strings.Contains(body, `name="kitsu_runtime_password"`) {
		t.Fatal("did not expect human Kitsu credential controls in the current Connections form")
	}
	if !strings.Contains(body, `name="kitsu_bot_token"`) {
		t.Fatal("expected the Kitsu Bot token field")
	}
	if !strings.Contains(body, `name="bot_token"`) {
		t.Fatal("expected the Discord Bot token field")
	}
	if got := strings.Count(body, `<form method="POST"`); got != 4 {
		t.Fatalf("expected four independent save forms, got %d", got)
	}
	if !strings.Contains(body, `id="kitsu-connection-form"`) || !strings.Contains(body, `form="kitsu-connection-form"`) {
		t.Fatal("specialist Kitsu fields must remain associated with the Kitsu save form")
	}
	if !strings.Contains(body, `name="action" value="save_kitsu"`) || !strings.Contains(body, `name="action" value="save_discord"`) {
		t.Fatal("expected explicit independent save actions")
	}
	if strings.Contains(body, `name="kitsu_external_url" form="kitsu-connection-form"`) {
		t.Fatal("External Kitsu URL must not be coupled to Kitsu credential saving")
	}
	if strings.Count(body, `name="kitsu_bot_token"`) != 1 || strings.Count(body, `name="bot_token"`) != 1 {
		t.Fatal("expected each current secret field to appear once")
	}
	if strings.Contains(body, `name="kitsu_bot_token" value=`) || strings.Contains(body, `name="bot_token" value=`) {
		t.Fatal("did not expect stored secrets in rendered fields")
	}
	if strings.Count(body, `class="connection-save-form"`) != 3 || !strings.Contains(body, `id="external-kitsu-url-form"`) || strings.Contains(body, `id="operation-pattern-form"`) || !strings.Contains(body, `id="discord-receiver-form"`) {
		t.Fatal("expected four independent save-form boundaries and no operation-pattern form")
	}
	if strings.Contains(body, "Kitsu Runtime") || strings.Contains(body, "Runtime email") || strings.Contains(body, "Runtime password") || strings.Contains(body, "Legacy fallback") {
		t.Fatal("did not expect internal Runtime terminology in the edit form")
	}
	if strings.Index(body, `name="kitsu_bot_token"`) > strings.Index(body, `name="bot_token"`) {
		t.Fatal("expected Kitsu Bot fields before the Discord section")
	}
	if strings.Contains(body, `placeholder="••••••••••••••••••••"`) {
		t.Fatal("unset token fields must not show a mask-looking placeholder")
	}
	if strings.Contains(body, "Change token") || strings.Contains(body, `id="kitsu-bot-token" type="password" name="kitsu_bot_token" autocomplete="new-password" aria-describedby="kitsu-token-help" hidden style="display:none"`) || strings.Contains(body, `id="discord-bot-token" type="password" name="bot_token" autocomplete="new-password" aria-describedby="discord-token-help" hidden style="display:none"`) {
		t.Fatal("unset token fields should remain editable without saved-secret controls")
	}
	if !strings.Contains(body, "Kitsu Bot API token") || !strings.Contains(body, "Discord Bot Token") {
		t.Fatal("expected distinct token labels")
	}
	if strings.Contains(body, `<button type="submit" class="btn">Save</button>`) {
		t.Fatal("did not expect a generic Save button")
	}
	if strings.Contains(body, `class="connections-edit-summary"`) {
		t.Fatal("did not expect redundant page-level connection copy in edit mode")
	}
	if got := strings.Count(body, `class="status-pill `); got != 2 {
		t.Fatalf("expected one service status pill per card, got %d", got)
	}
	if strings.Contains(body, `class="connection-state-row"`) || strings.Contains(body, `>Token<`) || strings.Contains(body, `>Connection<`) {
		t.Fatal("edit form should not duplicate token and connection state rows")
	}
	if got := strings.Count(body, ">Save connection</button>"); got != 2 {
		t.Fatalf("expected 2 English connection save buttons, got %d", got)
	}
	if strings.Contains(body, "Save Kitsu connection") || strings.Contains(body, "Save Discord Bot connection") {
		t.Fatal("connection save buttons must not include service prefix in English")
	}
	jaBody := renderConnectionsEditFormWithHealth("ja", httptest.NewRequest("GET", "/bot/admin/bot?edit=1&lang=ja", nil), db, "", "bad", "要対応", "http://host.docker.internal:8080", false, false, "")
	if got := strings.Count(jaBody, ">接続を保存</button>"); got != 2 {
		t.Fatalf("expected 2 Japanese connection save buttons, got %d", got)
	}
	if strings.Contains(jaBody, "Kitsu接続を保存") || strings.Contains(jaBody, "Discord Bot接続を保存") {
		t.Fatal("connection save buttons must not include service prefix in Japanese")
	}
}

func TestConnectionsSaveExternalKitsuURLIndependentlyAndReloads(t *testing.T) {
	db := newSetupStateTestDB(t)
	model.SetSetting(db, KitsuDisplayURLSettingKey, "https://normal.kitsu.example.test")
	model.SetSetting(db, "kitsu.hostname", "http://internal-kitsu:8080")
	model.SetSecretSetting(db, RuntimeKitsuTokenSettingKey, "existing-token-marker")

	form := url.Values{"action": {"save_external_kitsu_url"}, "kitsu_external_url": {"https://links.kitsu.example.test/"}}
	req := httptest.NewRequest(http.MethodPost, "/bot/admin/bot?edit=1&lang=en", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	addRecentBotEditSession(t, req)
	rr := httptest.NewRecorder()
	BotHandler(db, nil)(rr, req)
	if rr.Code != http.StatusSeeOther || !strings.Contains(rr.Header().Get("Location"), "external_kitsu_url_saved") {
		t.Fatalf("expected External Kitsu URL save redirect, got %d %q", rr.Code, rr.Header().Get("Location"))
	}
	if got := ExternalKitsuURL(db); got != "https://links.kitsu.example.test" {
		t.Fatalf("saved external URL = %q", got)
	}
	if got := model.GetSetting(db, "kitsu.hostname"); got != "http://internal-kitsu:8080" {
		t.Fatalf("external URL save changed runtime Kitsu host: %q", got)
	}
	if got := model.GetSetting(db, RuntimeKitsuTokenSettingKey); got != "existing-token-marker" {
		t.Fatalf("external URL save changed Kitsu token: %q", got)
	}

	reload := httptest.NewRequest(http.MethodGet, "/bot/admin/bot?edit=1&lang=en", nil)
	body := renderConnectionsEditFormWithHealth("en", reload, db, "", "", "", KitsuHostForUI(db), false, false, "")
	if !strings.Contains(body, `name="kitsu_external_url" form="external-kitsu-url-form" value="https://links.kitsu.example.test"`) {
		t.Fatal("saved External Kitsu URL was not restored after reload")
	}
}

func TestConnectionsExternalKitsuCheckLinkDoesNotSave(t *testing.T) {
	db := newSetupStateTestDB(t)
	model.SetSetting(db, KitsuDisplayURLSettingKey, "https://normal.kitsu.example.test")
	model.SetSetting(db, PublicKitsuURLSettingKey, "https://legacy-links.example.test")
	req := httptest.NewRequest(http.MethodGet, "/bot/admin/bot?edit=1&lang=en", nil)
	body := renderConnectionsEditFormWithHealth("en", req, db, "", "", "", "", false, false, "")
	if !strings.Contains(body, `href="https://legacy-links.example.test" target="_blank" rel="noopener noreferrer">Check link</a>`) {
		t.Fatal("Check link should validate the currently saved effective URL")
	}
	if strings.Contains(body, `name="kitsu_external_url" form="kitsu-connection-form"`) {
		t.Fatal("Check link field must not be submitted with the Kitsu connection form")
	}
	if got := ExternalKitsuURL(db); got != "https://legacy-links.example.test" {
		t.Fatalf("rendering Check link changed saved External Kitsu URL: %q", got)
	}
}

func TestConnectionsClearExternalKitsuURLRestoresNormalURLFallback(t *testing.T) {
	db := newSetupStateTestDB(t)
	model.SetSetting(db, KitsuDisplayURLSettingKey, "https://normal.kitsu.example.test")
	model.SetSetting(db, ExternalKitsuURLSettingKey, "https://links.kitsu.example.test")
	model.SetSetting(db, PublicKitsuURLSettingKey, "https://old-links.kitsu.example.test")
	form := url.Values{"action": {"save_external_kitsu_url"}, "kitsu_external_url": {""}}
	req := httptest.NewRequest(http.MethodPost, "/bot/admin/bot?edit=1&lang=en", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	addRecentBotEditSession(t, req)
	rr := httptest.NewRecorder()
	BotHandler(db, nil)(rr, req)
	if rr.Code != http.StatusSeeOther {
		t.Fatalf("expected clear to save, got %d: %s", rr.Code, rr.Body.String())
	}
	if ExternalKitsuURL(db) != "" {
		t.Fatalf("external URL was not cleared: %q", ExternalKitsuURL(db))
	}
	if got := PublicKitsuURL(db); got != "https://normal.kitsu.example.test" {
		t.Fatalf("clearing external URL fallback = %q", got)
	}
}

func TestConnectionsExternalKitsuSaveFailureKeepsDraftAndShowsInlineError(t *testing.T) {
	db := newSetupStateTestDB(t)
	if err := db.Exec(`CREATE TRIGGER fail_external_kitsu_url BEFORE INSERT ON settings WHEN NEW.key = 'kitsu.external_url' BEGIN SELECT RAISE(FAIL, 'injected'); END`).Error; err != nil {
		t.Fatalf("create failure trigger: %v", err)
	}
	draft := "https://typed-links.example.test/"
	form := url.Values{"action": {"save_external_kitsu_url"}, "kitsu_external_url": {draft}}
	req := httptest.NewRequest(http.MethodPost, "/bot/admin/bot?edit=1&lang=en", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	addRecentBotEditSession(t, req)
	rr := httptest.NewRecorder()
	BotHandler(db, nil)(rr, req)
	if rr.Code != http.StatusInternalServerError {
		t.Fatalf("expected persistence failure, got %d: %s", rr.Code, rr.Body.String())
	}
	if !strings.Contains(rr.Body.String(), `value="https://typed-links.example.test/"`) || !strings.Contains(rr.Body.String(), `id="external-kitsu-url-error"`) || !strings.Contains(rr.Body.String(), "could not be saved") {
		t.Fatal("failed save must preserve the typed value and show an inline error")
	}
	if strings.Contains(rr.Body.String(), `id="save-external-kitsu-url" type="submit" class="btn" disabled`) {
		t.Fatal("failed save should leave the changed draft available for retry")
	}
	if ExternalKitsuURL(db) != "" {
		t.Fatalf("failed save persisted the URL: %q", ExternalKitsuURL(db))
	}
}

func TestConnectionsExternalKitsuSaveValidationErrorPreservesDraftInJapanese(t *testing.T) {
	db := newSetupStateTestDB(t)
	draft := "not a valid URL"
	form := url.Values{"action": {"save_external_kitsu_url"}, "kitsu_external_url": {draft}}
	req := httptest.NewRequest(http.MethodPost, "/bot/admin/bot?edit=1&lang=ja", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	addRecentBotEditSession(t, req)
	rr := httptest.NewRecorder()
	BotHandler(db, nil)(rr, req)
	if rr.Code != http.StatusBadRequest || !strings.Contains(rr.Body.String(), `value="not a valid URL"`) || !strings.Contains(rr.Body.String(), "外部Kitsu URLを確認してください") {
		t.Fatalf("expected Japanese inline validation error with draft preserved, got %d: %s", rr.Code, rr.Body.String())
	}
}

func TestConnectionsEditExternalKitsuURLDoesNotAffectHealth(t *testing.T) {
	db := newSetupStateTestDB(t)
	for _, lang := range []string{"ja", "en"} {
		t.Run(lang, func(t *testing.T) {
			body := renderConnectionsEditFormWithHealth(lang, httptest.NewRequest(http.MethodGet, "/bot/admin/bot?edit=1&lang="+lang, nil), db, "Review connections separately.", "bad", "Action required", "http://host.docker.internal:8080", false, false, "")
			if strings.Contains(body, "Public Kitsu URL is not configured.") || strings.Contains(body, "公開Kitsu URLが設定されていません。") {
				t.Fatalf("empty external URL must not create a public-link warning: %s", body)
			}
		})
	}
}

func TestConnectionsEditFormShowsSavedSecretsSeparately(t *testing.T) {
	db := newSetupStateTestDB(t)
	keyPath := filepath.Join(t.TempDir(), "runtime-secret.key")
	if err := os.WriteFile(keyPath, bytes.Repeat([]byte{0x42}, 32), 0600); err != nil {
		t.Fatalf("write test secret key: %v", err)
	}
	t.Setenv(RuntimeSecretKeyFileEnv, keyPath)
	if err := setRuntimeKitsuToken(db, "kitsu-test-token"); err != nil {
		t.Fatalf("store Kitsu test token: %v", err)
	}
	setRuntimeDiscordBotToken(db, "discord-test-token")
	model.SetSetting(db, KitsuAPIBaseURLSettingKey, "https://api.kitsu.example.test")

	body := renderConnectionsEditFormWithIdentityRows("en", httptest.NewRequest(http.MethodGet, "/bot/admin/bot?edit=1&lang=en", nil), db, "", "warn", "Needs review", "https://kitsu.example.test", false, false, "Test Bot")
	for _, want := range []string{"Needs review", "Check connection", `placeholder="••••••••••••••••••••"`, `name="action" value="save_kitsu"`, `name="action" value="save_discord"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("saved-secret form missing %q", want)
		}
	}
	if strings.Contains(body, "The saved token is never displayed. Recheck without entering it again") || strings.Contains(body, "保存済みtokenは表示しません。再確認では再入力不要です") {
		t.Fatal("configured token controls retained the obsolete Kitsu-only helper")
	}
	for _, secret := range []string{"kitsu-test-token", "discord-test-token"} {
		if strings.Contains(body, secret) {
			t.Fatalf("saved secret or mask leaked into form: %q", secret)
		}
	}
	if strings.Count(body, `placeholder="••••••••••••••••••••"`) != 2 {
		t.Fatal("saved token inputs must remain visible with masked placeholders")
	}
	if strings.Contains(body, "data-token-change") || strings.Contains(body, "Change token") || strings.Contains(body, `id="kitsu-bot-token" type="password" name="kitsu_bot_token" autocomplete="new-password" aria-describedby="kitsu-token-help" data-token-input="kitsu" disabled`) {
		t.Fatal("token inputs must be directly editable without unlock buttons")
	}
	if strings.Contains(body, `>Cancel<`) || strings.Contains(body, `>キャンセル<`) {
		t.Fatal("connections edit mode must not render a page-level Cancel link")
	}
	if !strings.Contains(body, `<div class="button-row connections-navigation connections-footer"><a class="btn-ghost" href="/bot/admin/bot?lang=en">Back to Connections</a></div>`) {
		t.Fatalf("connections edit footer must link back to settings view: %s", body)
	}
	jaBody := renderConnectionsEditFormWithIdentityRows("ja", httptest.NewRequest(http.MethodGet, "/bot/admin/bot?edit=1&lang=ja", nil), db, "", "warn", "要確認", "https://kitsu.example.test", false, false, "Test Bot")
	if strings.Contains(jaBody, `>Cancel<`) || strings.Contains(jaBody, `>キャンセル<`) {
		t.Fatal("connections edit mode (ja) must not render a page-level Cancel link")
	}
	if !strings.Contains(jaBody, `<div class="button-row connections-navigation connections-footer"><a class="btn-ghost" href="/bot/admin/bot?lang=ja">接続設定へ戻る</a></div>`) {
		t.Fatalf("connections edit footer (ja) must link back to settings view: %s", jaBody)
	}
	if strings.Count(body, `class="connection-advanced-details" id="connections-advanced"`) != 1 {
		t.Fatal("advanced connection settings must use one restrained disclosure inside the Kitsu card")
	}
	if strings.Contains(body, "An internal route used only by KitsuSync") || strings.Contains(body, "KitsuSyncだけが使う内部経路です") {
		t.Fatal("advanced settings retained redundant internal-route helper copy")
	}
	kitsuCard := strings.Index(body, `id="kitsu-connection-form"`)
	advanced := strings.Index(body, `id="connections-advanced"`)
	if advanced < kitsuCard {
		t.Fatal("advanced settings must be inside the Kitsu connection card")
	}
	if !strings.Contains(body[kitsuCard:], `name="kitsu_external_url"`) {
		t.Fatal("Kitsu connection card missing kitsu_external_url")
	}
	manualBody := renderConnectionsEditFormWithIdentityRows("en", httptest.NewRequest(http.MethodGet, "/bot/admin/bot?edit=1&endpoint_mode=manual&lang=en", nil), db, "", "warn", "Needs review", "https://kitsu.example.test", false, false, "Test Bot")
	if !strings.Contains(manualBody, `value="https://api.kitsu.example.test"`) {
		t.Fatal("saved API Base URL must remain editable inside manual advanced settings")
	}
	for _, field := range []string{`name="kitsu_internal_url"`, `name="kitsu_api_base_url"`} {
		if !strings.Contains(manualBody, field) {
			t.Fatalf("manual endpoint mode missing %s", field)
		}
	}
	if !strings.Contains(manualBody, `data-kitsu-internal-endpoint hidden`) {
		t.Fatal("internal Kitsu endpoint must stay hidden until a manual endpoint override")
	}
}

func TestConnectionsEditShowsResolvedEndpointBeforeManualOverride(t *testing.T) {
	body := renderConnectionsEditFormWithIdentityRows("en", httptest.NewRequest("GET", "/bot/admin/bot?edit=1&lang=en", nil), nil, "Review connections separately.", "warning", "Needs review", "https://kitsu.example.test/", false, false, "")
	for _, want := range []string{"https://kitsu.example.test", "Kitsu endpoint (for API)", "Manual setup", "Automatic", `data-endpoint-mode="auto"`, `data-endpoint-mode="manual"`, `data-kitsu-endpoint-auto`, `data-kitsu-host-auto`} {
		if !strings.Contains(body, want) {
			t.Fatalf("resolved endpoint UI missing %q", want)
		}
	}
	if strings.Contains(body, `data-kitsu-endpoint-manual`) || strings.Contains(body, `id="kitsu-hostname"`) {
		t.Fatal("automatic endpoint mode must not render the manual endpoint panel in the DOM")
	}
	if strings.Contains(body, "Resolved Kitsu endpoint") || strings.Contains(body, "Expert network overrides") {
		t.Fatal("normal endpoint UI retained obsolete or over-prominent copy")
	}
	if strings.Contains(body, `class="connections-edit-summary"`) || strings.Contains(body, "Complete the Kitsu connection first.") {
		t.Fatal("connections edit retained redundant page-level setup copy")
	}
	if strings.Contains(body, `name="kitsu_hostname" value="Not configured"`) {
		t.Fatal("resolved endpoint form must not submit the display placeholder")
	}
	if strings.Count(body, `<div data-kitsu-endpoint-auto>`) != 1 {
		t.Fatal("automatic endpoint mode must render one auto slot")
	}
	if strings.Contains(body, "The saved token is never displayed. Recheck without entering it again") {
		t.Fatal("token controls retained obsolete helper")
	}
	if !strings.Contains(body, `class="button-row connections-navigation connections-footer"`) {
		t.Fatal("connections back link must use the restrained footer structure")
	}
}

func TestConnectionsEditManualEndpointUsesOneControl(t *testing.T) {
	body := renderConnectionsEditFormWithIdentityRows("en", httptest.NewRequest("GET", "/bot/admin/bot?edit=1&lang=en", nil), nil, "", "warning", "Needs review", "", false, false, "")
	if strings.Contains(body, `data-kitsu-endpoint-auto`) || strings.Contains(body, `data-kitsu-host-auto`) {
		t.Fatal("manual endpoint mode must not render the automatic endpoint panel in the DOM")
	}
	if strings.Count(body, `id="kitsu-hostname"`) != 1 {
		t.Fatal("manual endpoint mode must render exactly one editable host control")
	}
	if !strings.Contains(body, `<div class="connection-host-manual" data-kitsu-endpoint-manual>`) || !strings.Contains(body, `data-endpoint-mode="auto"`) || !strings.Contains(body, "Automatic") {
		t.Fatal("manual endpoint mode must provide the automatic-mode action in the same slot")
	}
}

func TestConnectionsDisplayUsesSharedFieldRows(t *testing.T) {
	db := newSetupStateTestDB(t)
	req := httptest.NewRequest("GET", "/bot/admin/bot?lang=ja", nil)
	body := renderConnectionsDisplayBodyWithHealthRaw("ja", req, db, "Kitsu接続を設定してください", "bad", "対応が必要", "http://127.0.0.1:8080", "", false, false)

	if !strings.Contains(body, `<div class="conn-kvrow"><span class="k">Kitsu Bot APIトークン</span><span class="v is-unset">未設定</span></div>`) ||
		!strings.Contains(body, `<div class="conn-kvrow"><span class="k">Discord Botトークン</span><span class="v is-unset">未設定</span></div>`) {
		t.Fatalf("expected both unset token values stated as not configured in the summary, got:\n%s", body)
	}
	if strings.Contains(body, `conn-robox`) || strings.Contains(body, `type="password"`) {
		t.Fatal("normal Connections view must not render an editable token control")
	}
	if !strings.Contains(body, `class="hostrow"><span class="hostval">http://127.0.0.1:8080</span>`) || !strings.Contains(body, `class="status-pill warning"`) {
		t.Fatal("expected external URL hostrow and semantic status badge")
	}
	if strings.Contains(body, "host.docker.internal") || strings.Contains(body, "&lt;span") || strings.Contains(body, "<span class=\"status-pill bad\">対応が必要</span>") {
		t.Fatal("did not expect internal endpoint or literal status markup")
	}
	if !strings.Contains(body, "Kitsu Bot APIトークン") || !strings.Contains(body, "チームが開く Kitsu のアドレス") || !strings.Contains(body, "Discord Botトークン") {
		t.Fatal("normal Connections view is missing the canonical safe field labels")
	}
}

func TestConnectionsPageStatusUsesOnlyConnectionHealth(t *testing.T) {
	configured := SharedBotRuntimeReadiness{KitsuConfigured: true, DiscordConfigured: true, ProductionConnected: false, OverallReady: false}
	for _, lang := range []string{"ja", "en"} {
		status := canonicalConnectionPageStatus(lang, configured, true, true)
		if status.Class != "ok" || status.Label != map[string]string{"ja": "接続済み", "en": "Connected"}[lang] {
			t.Fatalf("%s healthy connections status = %+v", lang, status)
		}
		missing := canonicalConnectionPageStatus(lang, SharedBotRuntimeReadiness{}, true, true)
		if missing.Class != "warning" || missing.Label != map[string]string{"ja": "未設定", "en": "Not configured"}[lang] {
			t.Fatalf("%s missing connections status = %+v", lang, missing)
		}
		failed := canonicalConnectionPageStatus(lang, configured, false, true)
		if failed.Class != "warn" || failed.Label != map[string]string{"ja": "要確認", "en": "Needs review"}[lang] {
			t.Fatalf("%s failed connections status = %+v", lang, failed)
		}
		secret := connectionSecretStatus("configured-secret", lang)
		if secret.Class != "muted" || secret.Label != map[string]string{"ja": "保存済み", "en": "Saved"}[lang] {
			t.Fatalf("%s saved-secret status = %+v", lang, secret)
		}
	}
}

func TestConnectionsUsesCanonicalRuntimeHealthForKitsu(t *testing.T) {
	db := newSetupStateTestDB(t)
	t.Setenv(RuntimeSecretKeyFileEnv, filepath.Join(t.TempDir(), "runtime-secret.key"))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/" {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()
	t.Setenv("KITSU_HOSTNAME", server.URL)
	model.SetSetting(db, "kitsu.hostname", server.URL)
	model.SetSetting(db, RuntimeKitsuEmailSettingKey, "runtime@example.test")
	if err := setRuntimeKitsuToken(db, "configured-token"); err != nil {
		t.Fatalf("store test token: %v", err)
	}

	req := httptest.NewRequest("GET", "/bot/admin/bot?lang=en", nil)
	rr := httptest.NewRecorder()
	renderConnectionsPageSafeWithRuntime(rr, req, db, func() bool { return true })
	body := rr.Body.String()
	if !strings.Contains(body, "Kitsu connection") || !strings.Contains(body, `class="status-pill ok"`) || !strings.Contains(body, "Connected") {
		t.Fatalf("expected healthy Kitsu status from runtime readiness: %s", body)
	}
	if strings.Contains(body, "configured-token") {
		t.Fatal("Kitsu token leaked into the connections summary")
	}
}

func TestRuntimeKitsuEndpointSeparatesInternalAndDisplayAddresses(t *testing.T) {
	db := newSetupStateTestDB(t)
	t.Setenv("KITSUSYNC_LOCAL_PROFILE", "1")
	t.Setenv("KITSU_HOSTNAME", "http://host.docker.internal:8080")

	if got := strings.TrimRight(effectiveRuntimeKitsuEndpoint(db), "/"); got != "http://host.docker.internal:8080" {
		t.Fatalf("unexpected effective runtime endpoint: %q", got)
	}
	if got, err := runtimeEndpointFromDisplay(db, "http://127.0.0.1:8080"); err != nil || strings.TrimRight(got, "/") != "http://host.docker.internal:8080" {
		t.Fatalf("expected local display endpoint to resolve internally, got %q, %v", got, err)
	}
	if got, err := runtimeEndpointFromDisplay(db, "https://kitsu.example.test"); err != nil || strings.TrimRight(got, "/") != "https://kitsu.example.test" {
		t.Fatalf("expected remote endpoint to remain unchanged, got %q, %v", got, err)
	}
	model.SetSetting(db, PublicKitsuURLSettingKey, "https://public.kitsu.example.test/")
	if got := PublicKitsuURL(db); got != "https://public.kitsu.example.test" {
		t.Fatalf("public URL = %q, want normalized public URL", got)
	}
	if got := strings.TrimRight(effectiveRuntimeKitsuEndpoint(db), "/"); got != "http://host.docker.internal:8080" {
		t.Fatalf("public URL changed internal runtime endpoint: %q", got)
	}
	if _, err := validateKitsuEndpoint("not a URL"); err == nil {
		t.Fatal("expected malformed endpoint to be rejected")
	}
}

func TestRuntimeKitsuEndpointResolvesSafeDisplayWithoutLocalProfile(t *testing.T) {
	db := newSetupStateTestDB(t)
	t.Setenv("KITSUSYNC_LOCAL_PROFILE", "")
	model.SetSetting(db, "kitsu.hostname", "http://host.docker.internal:8080")

	got, err := runtimeEndpointFromDisplay(db, "http://127.0.0.1:8080")
	if err != nil || strings.TrimRight(got, "/") != "http://host.docker.internal:8080" {
		t.Fatalf("expected saved runtime endpoint to resolve from safe display value, got %q, %v", got, err)
	}
}

func TestRuntimeKitsuEndpointDoesNotReuseStaleLocalSavedEndpoint(t *testing.T) {
	db := newSetupStateTestDB(t)
	model.SetSetting(db, "kitsu.hostname", "http://host.docker.internal:18080")

	got, err := runtimeEndpointFromDisplay(db, "http://127.0.0.1:8080")
	if err != nil || strings.TrimRight(got, "/") != "http://host.docker.internal:8080" {
		t.Fatalf("expected local display endpoint to replace stale saved endpoint, got %q, %v", got, err)
	}
}

func TestConnectionsPublicURLDoesNotOverwriteInternalHost(t *testing.T) {
	db := newSetupStateTestDB(t)
	model.SetSetting(db, "kitsu.hostname", "http://host.docker.internal:8080")
	model.SetSetting(db, PublicKitsuURLSettingKey, "https://kitsu.example.test")
	if got := strings.TrimRight(effectiveRuntimeKitsuEndpoint(db), "/"); got != "http://host.docker.internal:8080" {
		t.Fatalf("internal host changed when public URL was set: %q", got)
	}
	if got := PublicKitsuURL(db); got != "https://kitsu.example.test" {
		t.Fatalf("public URL = %q", got)
	}
}

func TestExternalKitsuURLPrecedesOriginalDisplayURLAndFallsBackSafely(t *testing.T) {
	legacyLocal := newSetupStateTestDB(t)
	model.SetSetting(legacyLocal, "kitsu.hostname", "http://host.docker.internal:8080/")
	if got := PublicKitsuURL(legacyLocal); got != "http://127.0.0.1:8080" {
		t.Fatalf("legacy generated local endpoint did not recover its human-facing URL: %q", got)
	}

	for _, original := range []string{"http://localhost:8080/", "http://127.0.0.1:8080/", "http://192.168.1.20:8080/", "http://kitsu.lan:8080/base/"} {
		t.Run(original, func(t *testing.T) {
			db := newSetupStateTestDB(t)
			model.SetSetting(db, "kitsu.hostname", "http://host.docker.internal:8080")
			model.SetSetting(db, KitsuDisplayURLSettingKey, original)
			if got := PublicKitsuURL(db); got == "" || strings.Contains(got, "host.docker.internal") {
				t.Fatalf("original display URL fallback = %q", got)
			}
		})
	}
	db := newSetupStateTestDB(t)
	model.SetSetting(db, "kitsu.hostname", "http://host.docker.internal:8080")
	model.SetSetting(db, KitsuDisplayURLSettingKey, "https://kitsu.example.test/base/")
	if got := PublicKitsuURL(db); got != "https://kitsu.example.test/base" {
		t.Fatalf("original display URL fallback = %q", got)
	}
	model.SetSetting(db, ExternalKitsuURLSettingKey, "https://external.example.test/kitsu/")
	if got := PublicKitsuURL(db); got != "https://external.example.test/kitsu" {
		t.Fatalf("external URL precedence = %q", got)
	}
	if got := strings.TrimRight(effectiveRuntimeKitsuEndpoint(db), "/"); got != "http://host.docker.internal:8080" {
		t.Fatalf("external URL changed runtime endpoint = %q", got)
	}
}

func TestExternalKitsuURLRejectsUnsupportedScheme(t *testing.T) {
	if _, err := validateKitsuEndpoint("ftp://kitsu.example.test"); err == nil {
		t.Fatal("expected unsupported external URL scheme to be rejected")
	}
}
