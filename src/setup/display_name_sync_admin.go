package setup

import (
	"app/src/api/kitsu"
	"app/src/model"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"gorm.io/gorm"
)

// errDisplayNameSyncNoOriginalName reports that a member has no recorded
// original name, so there is nothing the restore action could write back.
var errDisplayNameSyncNoOriginalName = errors.New("no original name is recorded for this member")

// displayNameSyncNotices maps the redirect message slug to the UI text key and
// whether the notice reports a failure.
var displayNameSyncNotices = map[string]struct {
	key   string
	error bool
}{
	"display_name_sync_saved":         {key: "user_linking.display_name_sync_saved"},
	"display_name_sync_members_saved": {key: "user_linking.display_name_sync_members_saved"},
	"display_name_restored":           {key: "user_linking.display_name_restored"},
	"display_name_restore_failed":     {key: "user_linking.display_name_restore_failed", error: true},
	"display_name_restore_missing":    {key: "user_linking.display_name_restore_missing", error: true},
}

// displayNameSyncNotice renders the redirect notice for a display-name sync
// message slug, or an empty string when the slug belongs to another action.
func displayNameSyncNotice(lang, slug string) string {
	notice, ok := displayNameSyncNotices[strings.TrimSpace(slug)]
	if !ok {
		return ""
	}
	class := "notice-success"
	if notice.error {
		class = "notice-error"
	}
	return `<div class="notice ` + class + `" role="status">` + esc(tr(lang, notice.key)) + `</div>`
}

// linkedDisplayNameSyncMembers returns the linked members display-name sync can
// overwrite: a Kitsu person with a Discord user attached.
func linkedDisplayNameSyncMembers(db *gorm.DB) []model.UserMap {
	var members []model.UserMap
	for _, um := range model.ListUserMap(db) {
		if strings.TrimSpace(um.KitsuID) == "" || strings.TrimSpace(um.DiscordID) == "" {
			continue
		}
		members = append(members, um)
	}
	return members
}

// restoreDisplayNameSyncOriginalName writes a member's recorded original Kitsu
// name back to Kitsu and then excludes that member from further sync so the
// restored name stays until the owner re-enables the member.
func restoreDisplayNameSyncOriginalName(db *gorm.DB, kitsuID string) error {
	kitsuID = strings.TrimSpace(kitsuID)
	if kitsuID == "" {
		return errDisplayNameSyncNoOriginalName
	}
	original, recorded := model.DisplayNameSyncOriginalNameFor(db, kitsuID)
	if !recorded {
		return errDisplayNameSyncNoOriginalName
	}
	baseURL, token, configured := adminRuntimeKitsuDataSource(db)
	if !configured {
		return errors.New("Kitsu runtime connection is not configured")
	}
	if _, err := kitsu.UpdatePersonNameWithCredentialsAndError(context.Background(), baseURL, token, kitsuID, original.FirstName, original.LastName); err != nil {
		return err
	}
	if err := model.SetDisplayNameSyncMemberExcluded(db, kitsuID, true); err != nil {
		return err
	}
	invalidateKitsuListCaches()
	return nil
}

// saveDisplayNameSyncMembers applies one submit of the per-member card: either
// the restore action for a single member, or the exclusion checkboxes for every
// member the form listed. It returns the redirect message slug and whether the
// change was applied.
func saveDisplayNameSyncMembers(db *gorm.DB, r *http.Request) (string, bool) {
	if restoreID := strings.TrimSpace(r.FormValue("restore_kitsu_id")); restoreID != "" {
		if err := restoreDisplayNameSyncOriginalName(db, restoreID); err != nil {
			if errors.Is(err, errDisplayNameSyncNoOriginalName) {
				slog.Warn("Display name restore skipped", "error_class", "display_name_restore_missing", "person_id", restoreID)
				return "display_name_restore_missing", false
			}
			slog.Error("Display name restore failed", "error_class", "display_name_restore_failed", "person_id", restoreID, "error", err)
			return "display_name_restore_failed", false
		}
		return "display_name_restored", true
	}
	for _, kitsuID := range r.PostForm["sync_member_kitsu_id"] {
		kitsuID = strings.TrimSpace(kitsuID)
		if kitsuID == "" {
			continue
		}
		excluded := strings.TrimSpace(r.PostFormValue("sync_member_excluded."+kitsuID)) != ""
		if err := model.SetDisplayNameSyncMemberExcluded(db, kitsuID, excluded); err != nil {
			slog.Error("Display name sync member exclusion save failed", "error_class", "setting_persistence_failed", "person_id", kitsuID, "error", err)
			return "error", false
		}
	}
	return "display_name_sync_members_saved", true
}

// renderDisplayNameSyncMembersCard renders the per-member opt-out and restore
// controls beside the global toggle. A restore action appears only for a member
// whose original name was already recorded.
func renderDisplayNameSyncMembersCard(db *gorm.DB, lang, guildID string) string {
	members := linkedDisplayNameSyncMembers(db)
	guildInput := ""
	if isDiscordSnowflake(strings.TrimSpace(guildID)) {
		guildInput = `<input type="hidden" name="discord_guild_id" value="` + esc(strings.TrimSpace(guildID)) + `">`
	}
	rows := ""
	for _, member := range members {
		kitsuID := strings.TrimSpace(member.KitsuID)
		label := strings.TrimSpace(member.KitsuName)
		if label == "" {
			label = kitsuID
		}
		checked := ""
		if model.DisplayNameSyncMemberExcluded(db, kitsuID) {
			checked = " checked"
		}
		original := ""
		if recorded, ok := model.DisplayNameSyncOriginalNameFor(db, kitsuID); ok {
			original = `<span class="field-help name-sync-original">` +
				esc(tr(lang, "user_linking.display_name_sync_original")) +
				esc(strings.TrimSpace(recorded.FirstName+" "+recorded.LastName)) + `</span>` +
				`<button class="btn-ghost sm" type="submit" name="restore_kitsu_id" value="` + esc(kitsuID) + `" data-confirm="` +
				esc(t(lang,
					"「"+label+"」のKitsu表示名を元の名前「"+strings.TrimSpace(recorded.FirstName+" "+recorded.LastName)+"」に戻し、このメンバーの自動同期を停止します。",
					"Restore the Kitsu display name of \""+label+"\" to \""+strings.TrimSpace(recorded.FirstName+" "+recorded.LastName)+"\" and stop syncing this member.")) +
				`">` + esc(tr(lang, "user_linking.display_name_restore")) + `</button>`
		}
		rows += `<div class="name-sync-member">` +
			`<input type="hidden" name="sync_member_kitsu_id" value="` + esc(kitsuID) + `">` +
			`<label class="checkbox-row"><input type="checkbox" name="sync_member_excluded.` + esc(kitsuID) + `" value="1"` + checked + `> <span>` + esc(label) + `</span></label>` +
			original + `</div>`
	}
	body := `<p class="field-help">` + esc(tr(lang, "user_linking.display_name_sync_no_members")) + `</p>`
	if rows != "" {
		body = `<div class="name-sync-member-list">` + rows + `</div>` +
			`<div class="button-row"><button class="btn-ghost sm" type="submit">` + esc(tr(lang, "user_linking.display_name_sync_members_save")) + `</button></div>`
	}
	form := ""
	if rows != "" {
		form = `<form method="POST" class="form-stack" data-name-sync-members-form>` +
			`<input type="hidden" name="action" value="save_display_name_sync_members">` +
			guildInput + body + `</form>` +
			`<script>(function(){var form=document.querySelector('[data-name-sync-members-form]');if(!form)return;Array.prototype.forEach.call(form.querySelectorAll('button[name=restore_kitsu_id]'),function(button){button.addEventListener('click',function(event){event.preventDefault();window.kitsusyncConfirm(button.dataset.confirm,function(){var field=document.createElement('input');field.type='hidden';field.name='restore_kitsu_id';field.value=button.value;form.appendChild(field);form.submit();},button);});});})();</script>`
	} else {
		form = body
	}
	return `<section class="section-card glass user-linking-name-sync-members" aria-labelledby="display-name-sync-members-title">` +
		`<h2 id="display-name-sync-members-title">` + esc(tr(lang, "user_linking.display_name_sync_members_title")) + `</h2>` +
		`<p class="hint">` + esc(tr(lang, "user_linking.display_name_sync_members_help")) + `</p>` +
		form + `</section>`
}
