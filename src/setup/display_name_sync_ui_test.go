package setup

import (
	"app/src/model"
	"app/src/utils/request"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"path"
	"strings"
	"testing"

	"gorm.io/gorm"
)

const displayNameSyncTestGuild = "123456789012345678"
const displayNameSyncTestDiscordID = "123456789012345679"

type kitsuNameWrite struct {
	personID  string
	firstName string
	lastName  string
}

func installDisplayNameSyncDiscordReplies(t *testing.T) {
	t.Helper()
	installPR199DiscordReplies(t, map[string]pr199DiscordReply{
		"/api/v10/users/@me/guilds": {body: `[{"id":"` + displayNameSyncTestGuild + `","name":"Studio Guild"}]`},
		"/api/v10/guilds/" + displayNameSyncTestGuild + "/members": {
			body: `[{"user":{"id":"` + displayNameSyncTestDiscordID + `","username":"human","global_name":"Human User","bot":false}}]`,
		},
	})
}

// displayNameSyncAdminDB builds a runtime Kitsu connection whose synthetic
// service answers the person list read and records name PUTs.
func displayNameSyncAdminDB(t *testing.T, personsBody string, writes *[]kitsuNameWrite, putStatus int) *gorm.DB {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/data/persons/" && r.Method == http.MethodGet:
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(personsBody))
		case strings.HasPrefix(r.URL.Path, "/api/data/persons/") && r.Method == http.MethodPut:
			var payload struct {
				FirstName string `json:"first_name"`
				LastName  string `json:"last_name"`
			}
			_ = json.NewDecoder(r.Body).Decode(&payload)
			personID := path.Base(r.URL.Path)
			*writes = append(*writes, kitsuNameWrite{personID: personID, firstName: payload.FirstName, lastName: payload.LastName})
			if putStatus != http.StatusOK {
				w.WriteHeader(putStatus)
				_, _ = w.Write([]byte(`{"error":"denied"}`))
				return
			}
			w.WriteHeader(http.StatusOK)
			body, _ := json.Marshal(map[string]string{"id": personID, "first_name": payload.FirstName, "last_name": payload.LastName})
			_, _ = w.Write(body)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	if err := request.ConfigureVerifiedOrigin(request.VerifiedOrigin{BaseURL: server.URL, PinnedIPs: []netip.Addr{netip.MustParseAddr("127.0.0.1")}}); err != nil {
		t.Fatal(err)
	}
	db := newIAViewDB(t)
	model.SetSetting(db, KitsuAPIBaseURLSettingKey, server.URL+"/api")
	if err := setRuntimeKitsuToken(db, "runtime-kitsu-token"); err != nil {
		t.Fatal(err)
	}
	setRuntimeDiscordBotToken(db, "runtime-discord-token")
	return db
}

func linkDisplayNameSyncMember(t *testing.T, db *gorm.DB, kitsuID, name string) {
	t.Helper()
	if err := db.Create(&model.UserMap{
		KitsuID:   kitsuID,
		KitsuName: name,
		DiscordID: displayNameSyncTestDiscordID,
	}).Error; err != nil {
		t.Fatalf("create user_map: %v", err)
	}
}

func postDisplayNameSyncMembers(t *testing.T, db *gorm.DB, form url.Values) string {
	t.Helper()
	handler := UsersHandler(db, "")
	req := httptest.NewRequest(http.MethodPost, "/bot/admin/users?lang=en", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	handler(rec, req)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("expected 303 redirect, got %d: %s", rec.Code, rec.Body.String())
	}
	return rec.Header().Get("Location")
}

func TestDisplayNameSyncMembersCardShowsRestoreOnlyWithRecordedOriginal(t *testing.T) {
	db := displayNameSyncAdminDB(t, `[{"id":"person-1","full_name":"Person One","email":"one@example.test","active":true}]`, &[]kitsuNameWrite{}, http.StatusOK)
	linkDisplayNameSyncMember(t, db, "person-1", "Person One")
	installDisplayNameSyncDiscordReplies(t)

	body := renderPR199UserLinking(t, db, "/bot/admin/users?lang=en&discord_guild_id="+displayNameSyncTestGuild)
	if !strings.Contains(body, `class="section-card glass user-linking-name-sync-members"`) {
		t.Fatal("per-member sync card is missing from the user linking surface")
	}
	if !strings.Contains(body, `name="sync_member_excluded.person-1" value="1"`) {
		t.Fatal("linked member has no exclusion checkbox")
	}
	if strings.Contains(body, `name="restore_kitsu_id"`) {
		t.Fatal("restore action appeared before any original name was recorded")
	}

	if err := model.RecordDisplayNameSyncOriginalName(db, "person-1", model.DisplayNameSyncOriginalName{FirstName: "Orig", LastName: "Inal"}); err != nil {
		t.Fatal(err)
	}
	body = renderPR199UserLinking(t, db, "/bot/admin/users?lang=en&discord_guild_id="+displayNameSyncTestGuild)
	if !strings.Contains(body, `name="restore_kitsu_id" value="person-1"`) {
		t.Fatal("restore action is missing for a member with a recorded original name")
	}
	if !strings.Contains(body, "Original name: Orig Inal") {
		t.Fatalf("recorded original name is not shown: %s", body)
	}
}

func TestDisplayNameSyncMembersCardShowsNoMembersWhenNothingIsLinked(t *testing.T) {
	db := displayNameSyncAdminDB(t, `[{"id":"person-1","full_name":"Person One","email":"one@example.test","active":true}]`, &[]kitsuNameWrite{}, http.StatusOK)
	installDisplayNameSyncDiscordReplies(t)

	body := renderPR199UserLinking(t, db, "/bot/admin/users?lang=en&discord_guild_id="+displayNameSyncTestGuild)
	if !strings.Contains(body, "No linked members yet.") {
		t.Fatal("empty per-member list is missing its empty state")
	}
	if strings.Contains(body, `data-name-sync-members-form`) {
		t.Fatal("empty per-member list rendered a form")
	}
}

func TestDisplayNameSyncMembersExclusionPersistsAndClears(t *testing.T) {
	db := displayNameSyncAdminDB(t, `[{"id":"person-1","full_name":"Person One","email":"one@example.test","active":true}]`, &[]kitsuNameWrite{}, http.StatusOK)
	linkDisplayNameSyncMember(t, db, "person-1", "Person One")
	linkDisplayNameSyncMember(t, db, "person-2", "Person Two")
	installDisplayNameSyncDiscordReplies(t)

	location := postDisplayNameSyncMembers(t, db, url.Values{
		"action":                        {"save_display_name_sync_members"},
		"discord_guild_id":              {displayNameSyncTestGuild},
		"sync_member_kitsu_id":          {"person-1", "person-2"},
		"sync_member_excluded.person-1": {"1"},
	})
	if !strings.Contains(location, "msg=display_name_sync_members_saved") {
		t.Fatalf("unexpected redirect: %s", location)
	}
	if !model.DisplayNameSyncMemberExcluded(db, "person-1") {
		t.Fatal("checked member was not excluded")
	}
	if model.DisplayNameSyncMemberExcluded(db, "person-2") {
		t.Fatal("unchecked member was excluded")
	}

	// Saving again without the checkbox re-enables the member.
	postDisplayNameSyncMembers(t, db, url.Values{
		"action":               {"save_display_name_sync_members"},
		"discord_guild_id":     {displayNameSyncTestGuild},
		"sync_member_kitsu_id": {"person-1", "person-2"},
	})
	if model.DisplayNameSyncMemberExcluded(db, "person-1") {
		t.Fatal("clearing the checkbox did not re-enable the member")
	}

	body := renderPR199UserLinking(t, db, "/bot/admin/users?lang=en&discord_guild_id="+displayNameSyncTestGuild+"&msg=display_name_sync_members_saved")
	if !strings.Contains(body, "Per-member sync settings saved.") {
		t.Fatal("saved notice is missing")
	}
}

func TestDisplayNameSyncRestoreWritesOriginalNameAndExcludesMember(t *testing.T) {
	writes := []kitsuNameWrite{}
	db := displayNameSyncAdminDB(t, `[{"id":"person-1","full_name":"Person One","email":"one@example.test","active":true}]`, &writes, http.StatusOK)
	linkDisplayNameSyncMember(t, db, "person-1", "Person One")
	installDisplayNameSyncDiscordReplies(t)
	if err := model.RecordDisplayNameSyncOriginalName(db, "person-1", model.DisplayNameSyncOriginalName{FirstName: "Orig", LastName: "Inal"}); err != nil {
		t.Fatal(err)
	}

	location := postDisplayNameSyncMembers(t, db, url.Values{
		"action":           {"save_display_name_sync_members"},
		"discord_guild_id": {displayNameSyncTestGuild},
		"restore_kitsu_id": {"person-1"},
	})
	if !strings.Contains(location, "msg=display_name_restored") {
		t.Fatalf("unexpected redirect: %s", location)
	}
	if len(writes) != 1 || writes[0].personID != "person-1" || writes[0].firstName != "Orig" || writes[0].lastName != "Inal" {
		t.Fatalf("restore did not write the recorded original name: %+v", writes)
	}
	if !model.DisplayNameSyncMemberExcluded(db, "person-1") {
		t.Fatal("restore must exclude the member from further sync")
	}
	if original, recorded := model.DisplayNameSyncOriginalNameFor(db, "person-1"); !recorded || original.FirstName != "Orig" || original.LastName != "Inal" {
		t.Fatalf("restore must keep the original record, got %+v recorded=%v", original, recorded)
	}

	body := renderPR199UserLinking(t, db, "/bot/admin/users?lang=en&discord_guild_id="+displayNameSyncTestGuild+"&msg=display_name_restored")
	if !strings.Contains(body, "Restored the original name and stopped syncing this member.") {
		t.Fatal("restored notice is missing")
	}
}

func TestDisplayNameSyncRestoreWithoutRecordIsNoOpAndSurfaced(t *testing.T) {
	writes := []kitsuNameWrite{}
	db := displayNameSyncAdminDB(t, `[{"id":"person-1","full_name":"Person One","email":"one@example.test","active":true}]`, &writes, http.StatusOK)
	linkDisplayNameSyncMember(t, db, "person-1", "Person One")
	installDisplayNameSyncDiscordReplies(t)

	location := postDisplayNameSyncMembers(t, db, url.Values{
		"action":           {"save_display_name_sync_members"},
		"discord_guild_id": {displayNameSyncTestGuild},
		"restore_kitsu_id": {"person-1"},
	})
	if !strings.Contains(location, "msg=display_name_restore_missing") {
		t.Fatalf("unexpected redirect: %s", location)
	}
	if len(writes) != 0 {
		t.Fatalf("restore without a record must not write to Kitsu: %+v", writes)
	}
	if model.DisplayNameSyncMemberExcluded(db, "person-1") {
		t.Fatal("a failed restore must not exclude the member")
	}

	body := renderPR199UserLinking(t, db, "/bot/admin/users?lang=en&discord_guild_id="+displayNameSyncTestGuild+"&msg=display_name_restore_missing")
	if !strings.Contains(body, "No original name is recorded for this member") {
		t.Fatal("missing-record error is not surfaced in the UI")
	}
	if !strings.Contains(body, `class="notice notice-error"`) {
		t.Fatal("missing-record error is not rendered as an error notice")
	}
}

func TestDisplayNameSyncRestoreKitsuFailureIsSurfacedAndKeepsMemberEnabled(t *testing.T) {
	writes := []kitsuNameWrite{}
	db := displayNameSyncAdminDB(t, `[{"id":"person-1","full_name":"Person One","email":"one@example.test","active":true}]`, &writes, http.StatusForbidden)
	linkDisplayNameSyncMember(t, db, "person-1", "Person One")
	installDisplayNameSyncDiscordReplies(t)
	if err := model.RecordDisplayNameSyncOriginalName(db, "person-1", model.DisplayNameSyncOriginalName{FirstName: "Orig", LastName: "Inal"}); err != nil {
		t.Fatal(err)
	}

	location := postDisplayNameSyncMembers(t, db, url.Values{
		"action":           {"save_display_name_sync_members"},
		"discord_guild_id": {displayNameSyncTestGuild},
		"restore_kitsu_id": {"person-1"},
	})
	if !strings.Contains(location, "msg=display_name_restore_failed") {
		t.Fatalf("unexpected redirect: %s", location)
	}
	if len(writes) != 1 {
		t.Fatalf("expected one restore attempt, got %+v", writes)
	}
	if model.DisplayNameSyncMemberExcluded(db, "person-1") {
		t.Fatal("a rejected restore must not exclude the member")
	}

	body := renderPR199UserLinking(t, db, "/bot/admin/users?lang=en&discord_guild_id="+displayNameSyncTestGuild+"&msg=display_name_restore_failed")
	if !strings.Contains(body, "The original name could not be restored.") {
		t.Fatal("restore failure is not surfaced in the UI")
	}
}

func TestDisplayNameSyncToggleDefaultsOnAndPersistsChange(t *testing.T) {
	db := pr199UserLinkingDB(t, http.StatusOK, `[{"id":"person-1","full_name":"Person One","email":"one@example.test","active":true}]`)
	installDisplayNameSyncDiscordReplies(t)

	handler := UsersHandler(db, "")

	// Default ON: checkbox is checked.
	body := renderPR199UserLinking(t, db, "/bot/admin/users?lang=en&discord_guild_id="+displayNameSyncTestGuild)
	if !strings.Contains(body, `name="display_name_sync_enabled" value="1" checked`) {
		t.Fatalf("expected display_name_sync_enabled checkbox to default to checked")
	}

	// Turn OFF via POST.
	offForm := url.Values{
		"action":           {"save_display_name_sync"},
		"discord_guild_id": {displayNameSyncTestGuild},
	}
	offReq := httptest.NewRequest(http.MethodPost, "/bot/admin/users?lang=en", strings.NewReader(offForm.Encode()))
	offReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	offRec := httptest.NewRecorder()
	handler(offRec, offReq)
	if offRec.Code != http.StatusSeeOther {
		t.Fatalf("expected 303 redirect on save, got %d", offRec.Code)
	}
	if model.DisplayNameSyncEnabled(db) {
		t.Fatalf("expected DisplayNameSyncEnabled to be false after unchecking")
	}

	bodyAfterOff := renderPR199UserLinking(t, db, "/bot/admin/users?lang=en&discord_guild_id="+displayNameSyncTestGuild+"&msg=display_name_sync_saved")
	if strings.Contains(bodyAfterOff, `name="display_name_sync_enabled" value="1" checked`) {
		t.Fatalf("expected display_name_sync_enabled checkbox to be unchecked after saving false")
	}
	if !strings.Contains(bodyAfterOff, "Display name sync setting saved.") {
		t.Fatalf("expected saved notice on /bot/admin/users")
	}

	// Turn ON via POST.
	onForm := url.Values{
		"action":                    {"save_display_name_sync"},
		"discord_guild_id":          {displayNameSyncTestGuild},
		"display_name_sync_enabled": {"1"},
	}
	onReq := httptest.NewRequest(http.MethodPost, "/bot/admin/users?lang=en", strings.NewReader(onForm.Encode()))
	onReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	onRec := httptest.NewRecorder()
	handler(onRec, onReq)
	if onRec.Code != http.StatusSeeOther {
		t.Fatalf("expected 303 redirect on save, got %d", onRec.Code)
	}
	if !model.DisplayNameSyncEnabled(db) {
		t.Fatalf("expected DisplayNameSyncEnabled to be true after checking")
	}
}
