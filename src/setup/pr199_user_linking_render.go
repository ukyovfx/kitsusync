package setup

import (
	"app/src/model"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"gorm.io/gorm"
)

func renderGlobalUserLinking(w http.ResponseWriter, r *http.Request, db *gorm.DB) {
	lang := currentLang(r)
	if lang != "en" {
		lang = "ja"
	}

	_, _, kitsuConfigured := adminRuntimeKitsuDataSource(db)
	botToken := storedRuntimeDiscordBotToken(db)
	discordConfigured := strings.TrimSpace(botToken) != ""
	if !kitsuConfigured || !discordConfigured {
		body := userLinkingPage(lang, `<section class="section-card glass">`+
			renderUserLinkingSetupNotice(lang, kitsuConfigured, discordConfigured)+`</section>`)
		fmt.Fprint(w, adminPage(lang, "", r, body))
		return
	}

	people, _, peopleErr := globalUserLinkingPeopleWithError(db)
	if peopleErr != nil {
		body := userLinkingPage(lang, `<section class="section-card glass">`+
			globalKitsuLookupMessage(lang, peopleErr)+`</section>`)
		fmt.Fprint(w, adminPage(lang, "", r, body))
		return
	}
	if len(people) == 0 {
		body := userLinkingPage(lang, userLinkingEmptyState(
			lang,
			tr(lang, "user_linking.no_kitsu_users_were_returned"),
			tr(lang, "user_linking.when_kitsu_returns_linkable_human_users"),
		))
		fmt.Fprint(w, adminPage(lang, "", r, body))
		return
	}

	directory, loadErr := loadGlobalDiscordDirectory(botToken, canonicalDiscordGuildQuery(r))
	if loadErr != nil {
		content := globalDiscordMemberLoadMessage(lang, loadErr)
		if len(directory.Guilds) > 0 {
			content = renderUserLinkingGuildSelector(lang, directory) + content
		}
		body := userLinkingPage(lang, `<section class="section-card glass">`+content+`</section>`)
		fmt.Fprint(w, adminPage(lang, "", r, body))
		return
	}
	if len(directory.Guilds) == 0 {
		body := userLinkingPage(lang, userLinkingEmptyState(
			lang,
			tr(lang, "user_linking.no_discord_servers_are_available"),
			tr(lang, "user_linking.a_discord_server_joined_by_the"),
		))
		fmt.Fprint(w, adminPage(lang, "", r, body))
		return
	}
	if len(directory.Guilds) > 1 && strings.TrimSpace(directory.SelectedGuild.ID) == "" {
		body := userLinkingPage(lang, `<section class="section-card glass user-linking-server-select">`+
			renderUserLinkingGuildSelector(lang, directory)+
			`<p class="user-linking-select-hint" role="status">`+
			esc(tr(lang, "user_linking.select_a_discord_server_first"))+
			`</p></section>`)
		fmt.Fprint(w, adminPage(lang, "", r, body))
		return
	}
	if len(directory.Options) == 0 {
		body := userLinkingPage(lang, `<section class="section-card glass user-linking-directory">`+
			renderUserLinkingGuildSelector(lang, directory)+
			`<div class="empty-state user-linking-empty" role="status"><strong>`+
			esc(tr(lang, "user_linking.no_selectable_discord_users"))+
			`</strong><span class="field-help">`+
			esc(tr(lang, "user_linking.this_discord_server_has_no_selectable"))+
			`</span></div></section>`)
		fmt.Fprint(w, adminPage(lang, "", r, body))
		return
	}

	humans, serviceAccounts := splitUserLinkingPeople(db, people)
	notice := ""
	if r != nil && r.URL != nil {
		notice = displayNameSyncNotice(lang, r.URL.Query().Get("msg"))
	}
	body := userLinkingPage(lang, notice+`<section class="section-card glass user-linking-directory">`+
		renderUserLinkingGuildSelector(lang, directory)+
		`</section>`+
		renderGlobalUserLinkingTable(db, lang, directory, humans, serviceAccounts)+
		renderDisplayNameSyncToggleCard(db, lang, directory.SelectedGuild.ID)+
		renderDisplayNameSyncMembersCard(db, lang, directory.SelectedGuild.ID))
	fmt.Fprint(w, adminPage(lang, "", r, body))
}

func renderDisplayNameSyncToggleCard(db *gorm.DB, lang, guildID string) string {
	checked := ""
	if model.DisplayNameSyncEnabled(db) {
		checked = " checked"
	}
	guildInput := ""
	if isDiscordSnowflake(strings.TrimSpace(guildID)) {
		guildInput = `<input type="hidden" name="discord_guild_id" value="` + esc(strings.TrimSpace(guildID)) + `">`
	}
	return `<section class="section-card glass user-linking-name-sync" aria-labelledby="display-name-sync-title">` +
		`<h2 id="display-name-sync-title">` + esc(tr(lang, "user_linking.display_name_sync_title")) + `</h2>` +
		`<p class="hint">` + esc(tr(lang, "user_linking.display_name_sync_help")) + `</p>` +
		`<form method="POST" class="form-stack">` +
		`<input type="hidden" name="action" value="save_display_name_sync">` +
		guildInput +
		`<label class="checkbox-row"><input type="checkbox" name="display_name_sync_enabled" value="1"` + checked + `> <span>` + esc(tr(lang, "user_linking.display_name_sync_enable")) + `</span></label>` +
		`<div class="button-row"><button class="btn-ghost sm" type="submit">` + esc(tr(lang, "common.save")) + `</button></div>` +
		`</form></section>`
}

// splitUserLinkingPeople separates the linkable humans from the Bot and
// service accounts the same judgement keeps out of the current-problems
// banner, so the mapping list only offers people a link is meaningful for.
func splitUserLinkingPeople(db *gorm.DB, people []KitsuPerson) (humans, serviceAccounts []KitsuPerson) {
	filter := newServiceAccountFilter(db)
	humans = make([]KitsuPerson, 0, len(people))
	for _, person := range people {
		if filter.excludesPerson(person) {
			serviceAccounts = append(serviceAccounts, person)
			continue
		}
		humans = append(humans, person)
	}
	return humans, serviceAccounts
}

func userLinkingPage(lang, content string) string {
	return `<section class="section-stack user-linking-page"><h1>` + esc(tr(lang, "ia.user_mapping")) + `</h1>` + content + `</section>`
}

func userLinkingEmptyState(lang, title, detail string) string {
	return `<section class="section-card glass"><div class="empty-state user-linking-empty" role="status"><strong>` +
		esc(title) + `</strong><span class="field-help">` + esc(detail) + `</span></div></section>`
}

// renderGlobalUserLinkingTable renders the human mapping table and, folded
// below it, the Bot and service accounts that keep an existing link visible
// without offering them as normal link targets.
func renderGlobalUserLinkingTable(db *gorm.DB, lang string, directory globalDiscordDirectory, people, serviceAccounts []KitsuPerson) string {
	localMaps := model.ListUserMap(db)
	liveDiscordUsers := make(map[string]globalDiscordUserOption, len(directory.Options))
	for _, option := range directory.Options {
		id := strings.TrimSpace(option.ID)
		if id != "" {
			liveDiscordUsers[id] = option
		}
	}
	findMap := func(person KitsuPerson) *model.UserMap {
		for i := range localMaps {
			m := &localMaps[i]
			if strings.TrimSpace(person.ID) != "" && strings.TrimSpace(m.KitsuID) == strings.TrimSpace(person.ID) {
				return m
			}
			if strings.TrimSpace(person.Email) != "" && strings.EqualFold(strings.TrimSpace(m.KitsuEmail), strings.TrimSpace(person.Email)) {
				return m
			}
			if strings.EqualFold(strings.TrimSpace(m.KitsuName), strings.TrimSpace(person.FullName)) {
				return m
			}
		}
		return nil
	}
	memberOptions := func(current string) string {
		var b strings.Builder
		b.WriteString(`<option value="">` + esc(tr(lang, "common.not_set")) + `</option>`)
		if current != "" {
			if _, found := liveDiscordUsers[current]; !found {
				b.WriteString(`<option value="` + esc(current) + `" selected disabled>` + esc(tr(lang, "user_linking.unavailable_in_selected_discord_server")) + `</option>`)
			}
		}
		for _, option := range directory.Options {
			selected := ""
			if strings.TrimSpace(option.ID) == strings.TrimSpace(current) {
				selected = " selected"
			}
			b.WriteString(`<option value="` + esc(option.ID) + `" title="` + esc(option.Name) + `"` + selected + `>` + esc(option.Name) + `</option>`)
		}
		return b.String()
	}

	rowFor := func(person KitsuPerson) string {
		mapped := findMap(person)
		identity, state, class := tr(lang, "common.not_set"), tr(lang, "common.not_set"), "blocked"
		currentDiscordID := ""
		userID := ""
		if mapped != nil {
			userID = fmt.Sprint(mapped.ID)
			currentDiscordID = strings.TrimSpace(mapped.DiscordID)
			switch {
			case isSyntheticDiscordID(currentDiscordID):
				identity, state, class = tr(lang, "user_linking.fixture_data"), tr(lang, "user_linking.fixture_data"), "neutral"
				currentDiscordID = ""
			case currentDiscordID != "":
				live, found := liveDiscordUsers[currentDiscordID]
				switch {
				case !found:
					identity, state, class = tr(lang, "user_linking.unavailable_in_selected_discord_server"), tr(lang, "status.needs_review"), "warning"
				case strings.TrimSpace(live.Username) == "":
					identity, state, class = tr(lang, "user_linking.discord_username_unavailable"), tr(lang, "status.needs_review"), "warning"
				default:
					identity, state, class = "@"+strings.TrimSpace(live.Username), tr(lang, "user_linking.linked"), "success"
				}
			}
		}

		initialIndex := 0
		if currentDiscordID != "" {
			for i, option := range directory.Options {
				if strings.TrimSpace(option.ID) == currentDiscordID {
					initialIndex = i + 1
					break
				}
			}
			if initialIndex == 0 {
				initialIndex = 1
			}
		}
		form := `<input type="hidden" name="bulk_user_id" value="` + esc(userID) + `">` +
			`<input type="hidden" name="bulk_kitsu_id" value="` + esc(person.ID) + `">` +
			`<input type="hidden" name="bulk_kitsu_name" value="` + esc(person.FullName) + `">` +
			`<input type="hidden" name="bulk_kitsu_email" value="` + esc(person.Email) + `">` +
			`<select data-initial-index="` + fmt.Sprint(initialIndex) + `" name="bulk_discord_user_id" aria-label="` +
			esc(person.FullName+" - "+tr(lang, "user_linking.discord_user")) + `">` +
			memberOptions(currentDiscordID) + `</select>`
		statusCell := `<span class="status-badge status-badge-` + class + `" role="status">` + esc(state) + `</span>`
		if mapped != nil && mapped.ID > 0 {
			statusCell = `<span class="user-link-status-inline">` + statusCell + `<button class="btn-ghost sm" type="submit" name="unlink_user_id" value="` + esc(fmt.Sprint(mapped.ID)) + `" data-confirm="` +
				esc(t(lang, "Kitsuユーザー「"+person.FullName+"」とDiscordユーザー「"+identity+"」の紐づけを解除します。", "Unlink the Kitsu user \""+person.FullName+"\" from Discord user \""+identity+"\".")) +
				`">` + esc(tr(lang, "user_linking.unlink")) + `</button></span>`
		}
		return `<tr class="user-link-grid-row"><td data-label="` + esc(tr(lang, "user_linking.kitsu_user")) + `">` +
			esc(person.FullName) + `</td><td data-label="` + esc(tr(lang, "user_linking.discord_user")) + `"><span class="user-link-discord-identity" title="` + esc(identity) + `">` +
			esc(identity) + `</span></td><td data-label="` + esc(tr(lang, "admin.actions")) + `"><div class="user-link-actions">` + form + `</div></td><td data-label="` + esc(tr(lang, "production_routing.status")) +
			`">` + statusCell + `</td></tr>`
	}
	rowsFor := func(rows []KitsuPerson) string {
		var b strings.Builder
		for _, person := range rows {
			if strings.TrimSpace(person.FullName) == "" {
				continue
			}
			b.WriteString(rowFor(person))
		}
		return b.String()
	}
	tableFor := func(rows string) string {
		return `<div class="table-wrap user-linking-table"><table><thead><tr><th>` +
			esc(tr(lang, "user_linking.kitsu_user")) + `</th><th>` +
			esc(tr(lang, "user_linking.discord_user")) + `</th><th>` +
			esc(tr(lang, "channel_plan.action")) + `</th><th>` +
			esc(tr(lang, "production_routing.status")) + `</th></tr></thead><tbody>` +
			rows + `</tbody></table></div>`
	}
	// Bot and service accounts stay visible for an existing link, but folded
	// below the human list so the mapping list only offers linkable people.
	serviceSection := ""
	if len(serviceAccounts) > 0 {
		serviceSection = `<details class="advanced-details user-linking-service-accounts"><summary>` +
			esc(tr(lang, "user_linking.service_accounts")) + ` (` + strconv.Itoa(len(serviceAccounts)) + `)</summary>` +
			tableFor(rowsFor(serviceAccounts)) + `</details>`
	}
	return `<form method="POST" class="user-linking-bulk" data-bulk-link-form><input type="hidden" name="action" value="save_global_links"><input type="hidden" name="discord_guild_id" value="` +
		esc(directory.SelectedGuild.ID) + `">` + tableFor(rowsFor(people)) + serviceSection + `<div class="button-row user-linking-actions"><button class="btn" type="submit" id="user-linking-save" disabled>` +
		esc(tr(lang, "connections.save_changes")) + `</button></div></form>` +
		`<script>(function(){var form=document.querySelector('[data-bulk-link-form]');if(!form)return;var button=document.getElementById('user-linking-save');var sync=function(){button.disabled=true;Array.prototype.forEach.call(form.querySelectorAll('select[data-initial-index]'),function(select){if(select.value!==''&&select.selectedIndex!==Number(select.dataset.initialIndex))button.disabled=false;});};Array.prototype.forEach.call(form.querySelectorAll('select[data-initial-index]'),function(select){select.addEventListener('change',sync);});Array.prototype.forEach.call(form.querySelectorAll('button[name=unlink_user_id]'),function(unlink){unlink.addEventListener('click',function(event){event.preventDefault();window.kitsusyncConfirm(unlink.dataset.confirm,function(){var field=document.createElement('input');field.type='hidden';field.name='unlink_user_id';field.value=unlink.value;form.appendChild(field);form.submit();},unlink);});});form.addEventListener('submit',function(){Array.prototype.forEach.call(form.querySelectorAll('select[data-initial-index]'),function(select){if(select.selectedIndex===Number(select.dataset.initialIndex)){var row=select.closest('tr');Array.prototype.forEach.call(row.querySelectorAll('input[name^="bulk_"]'),function(input){input.disabled=true;});select.disabled=true;}});});sync();})();</script>`
}
