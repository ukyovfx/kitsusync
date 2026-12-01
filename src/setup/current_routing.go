package setup

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"app/src/model"
	"gorm.io/gorm"
)

type reviewerRoleAvailability string

const (
	reviewerRolesNoGuild        reviewerRoleAvailability = "no_guild"
	reviewerRolesNoBot          reviewerRoleAvailability = "no_bot"
	reviewerRolesUnavailable    reviewerRoleAvailability = "unavailable"
	reviewerRolesEmpty          reviewerRoleAvailability = "empty"
	reviewerRolesNonMentionable reviewerRoleAvailability = "non_mentionable"
	reviewerRolesAvailable      reviewerRoleAvailability = "available"
)

func productionNotificationRoleAvailability(project model.Project, view productionNotificationReviewerView) reviewerRoleAvailability {
	if !isDiscordSnowflake(project.DiscordGuildID) {
		return reviewerRolesNoGuild
	}
	if strings.TrimSpace(view.BotToken) == "" {
		return reviewerRolesNoBot
	}
	if !view.RolesReady || view.RolesErr != nil || view.RolesPending {
		return reviewerRolesUnavailable
	}
	if len(view.RoleCatalog) == 0 {
		return reviewerRolesEmpty
	}
	// Send access is verified when a target is applied, so display only uses
	// the role list's own mentionable flag.
	if len(view.Roles) == 0 {
		return reviewerRolesNonMentionable
	}
	return reviewerRolesAvailable
}

func reviewerRoleAvailabilityMessage(lang string, project model.Project, view productionNotificationReviewerView) string {
	var message string
	switch productionNotificationRoleAvailability(project, view) {
	case reviewerRolesNoGuild:
		message = tr(lang, "production_routing.no_discord_server_is_configured")
	case reviewerRolesNoBot:
		message = tr(lang, "production_routing.discord_bot_is_not_configured")
	case reviewerRolesUnavailable:
		var apiErr *discordGuildRoleListError
		if errors.As(view.RolesErr, &apiErr) && apiErr.StatusCode > 0 {
			switch apiErr.StatusCode {
			case http.StatusForbidden:
				message = tr(lang, "production_routing.discord_roles_could_not_be_read")
			case http.StatusTooManyRequests:
				message = tr(lang, "production_routing.discord_role_lookup_is_rate_limited")
			default:
				message = t(lang, fmt.Sprintf("Discordロールを確認できません（HTTP %d）。", apiErr.StatusCode), fmt.Sprintf("Discord roles could not be verified (HTTP %d).", apiErr.StatusCode))
			}
		} else {
			message = tr(lang, "production_routing.discord_roles_and_destination_permissions_could")
		}
	case reviewerRolesEmpty:
		message = tr(lang, "production_routing.no_custom_discord_roles_are_configured")
	case reviewerRolesNonMentionable:
		message = tr(lang, "production_routing.no_roles_are_eligible_for_a")
	}
	if message == "" {
		return ""
	}
	return `<p class="field-help recipient-empty-state" role="status">` + esc(message) + `</p>`
}

type reviewerTargetView struct {
	Kind  string `json:"kind"`
	ID    string `json:"id"`
	Label string `json:"label"`
}

// renderCurrentIARoutingEditorWithStatus renders the edit UI under the same
// status pill the view mode shows, so both modes of the section agree.
func renderCurrentIARoutingEditorWithStatus(db *gorm.DB, r *http.Request, p model.Project, lang, readTable string, view productionNotificationReviewerView, statusClass, statusLabel string) string {
	settings, _, _ := model.LoadProductionForumSettings(db, p.KitsuProjectID)
	eligibleUsers := map[string]string{}
	if view.TeamErr == nil && view.GuildErr == nil {
		eligibleUsers = currentProductionLinkedHumanDiscordIDs(view.Team, view.Users, view.GuildUsers)
	}
	roleLabels := map[string]DiscordGuildRole{}
	for _, role := range view.RoleCatalog {
		roleLabels[role.ID] = role
	}
	var userOptions, roleOptions strings.Builder
	userIDs := make([]string, 0, len(eligibleUsers))
	for id := range eligibleUsers {
		userIDs = append(userIDs, id)
	}
	sort.Strings(userIDs)
	var userListboxOptions strings.Builder
	for _, id := range userIDs {
		userOptions.WriteString(`<option value="` + esc(id) + `">` + esc(eligibleUsers[id]) + `</option>`)
		userListboxOptions.WriteString(`<button type="button" role="option" tabindex="-1" aria-selected="false" title="` + esc(eligibleUsers[id]) + `" data-wfa-option-value="` + esc(id) + `">` + esc(eligibleUsers[id]) + `</button>`)
	}
	roleCatalog := reviewerRoleCatalog(p.DiscordGuildID, view.RoleCatalog)
	sort.Slice(roleCatalog, func(i, j int) bool { return roleCatalog[i].Name < roleCatalog[j].Name })
	// Role send access is verified when a target is applied, so display only
	// relies on the role list's mentionable flag.
	roleMentionable := map[string]bool{}
	var roleListboxOptions strings.Builder
	for _, role := range roleCatalog {
		roleMentionable[role.ID] = role.Mentionable
		label := "@" + role.Name
		disabledLabel := ""
		if !role.Mentionable {
			disabledLabel = tr(lang, "production_routing.not_mentionable_verified_on_apply")
		}
		disabledAttr := ""
		if !role.Mentionable {
			disabledAttr = ` disabled`
		}
		roleOptionDisabled := strconv.FormatBool(!role.Mentionable)
		roleOptionClass := "recipient-option"
		if !role.Mentionable {
			roleOptionClass = "recipient-option-disabled"
		}
		roleOptions.WriteString(`<option value="` + esc(role.ID) + `"` + disabledAttr + `>@` + esc(role.Name) + `</option>`)
		roleListboxOptions.WriteString(`<button type="button" role="option" tabindex="-1" aria-selected="false" title="` + esc(label+map[bool]string{true: " — " + disabledLabel}[disabledLabel != ""]) + `" aria-disabled="` + roleOptionDisabled + `" class="` + roleOptionClass + `" data-role-mentionable="` + strconv.FormatBool(role.Mentionable) + `" data-role-name="` + esc(label) + `" data-role-disabled-label="` + esc(disabledLabel) + `" data-wfa-option-value="` + esc(role.ID) + `">` + esc(label+map[bool]string{true: " — " + disabledLabel}[disabledLabel != ""]) + `</button>`)
	}
	userAvailability, roleAvailability := "", ""
	if view.TeamErr != nil {
		userAvailability = `<p class="field-help" role="status">` + esc(tr(lang, "production_routing.production_team_could_not_be_verified")) + `</p>`
	} else if view.GuildPending {
		userAvailability = `<p class="field-help" role="status">` + esc(tr(lang, "production_routing.discord_membership_is_loading_in_the")) + `</p>`
	} else if view.GuildErr != nil || view.BotToken == "" {
		userAvailability = `<p class="field-help" role="status">` + esc(tr(lang, "production_routing.discord_membership_could_not_be_verified")) + `</p>`
	} else if len(userIDs) == 0 {
		userAvailability = `<p class="field-help" role="status">` + esc(tr(lang, "production_routing.no_linked_production_team_users_are")) + `</p>`
	}
	roleAvailability = reviewerRoleAvailabilityMessage(lang, p, view)
	if view.RolesReady {
		roleAvailability += `<p class="field-help guild-directory-notice">` + esc(tr(lang, "production_routing.role_send_access_is_not_verified")) + `</p>`
	}
	formAction := withLang("/bot/admin/projects", r) + "&project=" + url.QueryEscape(p.KitsuProjectID) + "&tab=notifications&edit_routing=1"
	successURL := withLang("/bot/admin/projects", r) + "&project=" + url.QueryEscape(p.KitsuProjectID) + "&tab=notifications"
	revision, _ := model.ProductionNotificationRevisionWithError(db, p.ID, p.KitsuProjectID)
	var rows strings.Builder
	for _, route := range settings.Routes {
		targets, _, _ := model.ListProjectReviewerTargetsForTaskType(db, p.ID, route.TaskTypeID)
		targetViews := make([]reviewerTargetView, 0, len(targets))
		for _, target := range targets {
			label := target.DiscordID
			if target.TargetKind == model.ReviewerTargetUser {
				if name := eligibleUsers[target.DiscordID]; name != "" {
					label = name
				} else {
					label = tr(lang, "production_routing.user_is_no_longer_verified")
				}
			} else if role, ok := roleLabels[target.DiscordID]; ok {
				label = "@" + role.Name
			} else {
				label = tr(lang, "production_routing.role_is_no_longer_verified")
			}
			targetViews = append(targetViews, reviewerTargetView{target.TargetKind, target.DiscordID, label})
		}
		encodedTargets, _ := json.Marshal(targetViews)
		targetsAttribute := base64.StdEncoding.EncodeToString(encodedTargets)
		eligibleRoleIDs := make([]string, 0, len(roleCatalog))
		for _, role := range roleCatalog {
			if roleMentionable[role.ID] {
				eligibleRoleIDs = append(eligibleRoleIDs, role.ID)
			}
		}
		rows.WriteString(`<tr data-routing-row data-task-type="` + esc(route.TaskTypeID) + `" data-task-type-name="` + esc(route.TaskTypeName) + `" data-existing-targets="` + targetsAttribute + `" data-role-sender-verified="true" data-bot-can-mention-roles="false" data-role-eligible-ids="` + esc(strings.Join(eligibleRoleIDs, ",")) + `" tabindex="0" aria-controls="production-wfa-detail-panel" aria-selected="false" aria-expanded="false"><th scope="row"><button type="button" class="routing-select-task" data-select-task aria-pressed="false" aria-expanded="false"><span class="routing-expand-indicator" aria-hidden="true"></span><span class="routing-task-type-name">` + esc(route.TaskTypeName) + `</span></button></th><td>#` + esc(strings.TrimPrefix(route.ForumChannelName, "#")) + `</td></tr>`)
	}
	if rows.Len() == 0 {
		rows.WriteString(`<tr class="production-notification-empty"><td colspan="2">` + esc(tr(lang, "production_routing.no_forums_are_configured_yet_finish")) + `</td></tr>`)
	}
	userSelectLabel := tr(lang, "production_routing.select")
	userPicker := userAvailability
	if len(userIDs) > 0 {
		userPicker = `<label class="recipient-picker-label">` + esc(tr(lang, "user_linking.discord_user")) + `<span class="recipient-picker" data-recipient-picker><button type="button" class="recipient-combobox" role="combobox" aria-haspopup="listbox" aria-expanded="false" aria-controls="wfa-user-listbox" aria-label="` + esc(tr(lang, "user_linking.discord_user")) + `" data-wfa-user-combobox><span data-recipient-combobox-value>` + esc(userSelectLabel) + `</span><span aria-hidden="true" class="recipient-combobox-indicator">▾</span></button><div id="wfa-user-listbox" class="recipient-listbox" role="listbox" aria-label="` + esc(tr(lang, "user_linking.discord_user")) + `" data-wfa-user-listbox hidden>` + userListboxOptions.String() + `</div></span></label>`
	} else if userPicker == "" {
		userPicker = `<p class="field-help recipient-empty-state" role="status">` + esc(tr(lang, "production_routing.no_eligible_discord_users_available")) + `</p>`
	}
	rolePicker := roleAvailability
	if view.RolesReady && len(roleCatalog) > 0 {
		rolePicker = roleAvailability + `<label class="recipient-picker-label">` + esc(tr(lang, "production_routing.discord_role")) + `<span class="recipient-picker" data-recipient-picker><button type="button" class="recipient-combobox" role="combobox" aria-haspopup="listbox" aria-expanded="false" aria-controls="wfa-role-listbox" aria-label="` + esc(tr(lang, "production_routing.discord_role")) + `" data-wfa-role-combobox><span data-recipient-combobox-value>` + esc(userSelectLabel) + `</span><span aria-hidden="true" class="recipient-combobox-indicator">▾</span></button><div id="wfa-role-listbox" class="recipient-listbox" role="listbox" aria-label="` + esc(tr(lang, "production_routing.discord_role")) + `" data-wfa-role-listbox hidden>` + roleListboxOptions.String() + `</div></span></label>`
	}
	addModal := `<dialog data-wfa-add-modal data-has-role-options="false" data-role-unverified-label="` + esc(tr(lang, "production_routing.destination_could_not_be_verified")) + `" data-role-permission-label="` + esc(tr(lang, "production_routing.not_mentionable_bot_permission_is_unavailable")) + `" data-route-required-label="` + esc(tr(lang, "production_routing.select_a_task_type_before_adding")) + `" data-target-required-label="` + esc(tr(lang, "production_routing.select_a_discord_user_or_role")) + `" data-recipient-mode="user" aria-labelledby="wfa-add-modal-title"><h4 id="wfa-add-modal-title">` + esc(tr(lang, "production_routing.add_recipient")) + `</h4><div class="recipient-mode-tabs" role="tablist" aria-label="` + esc(tr(lang, "production_routing.recipient_type")) + `"><button type="button" role="tab" id="wfa-user-tab" aria-selected="true" aria-controls="wfa-user-panel" data-recipient-mode="user">` + esc(tr(lang, "production_routing.users")) + `</button><button type="button" role="tab" id="wfa-role-tab" aria-selected="false" aria-controls="wfa-role-panel" tabindex="-1" data-recipient-mode="role">` + esc(tr(lang, "production_routing.roles")) + `</button></div><div id="wfa-user-panel" role="tabpanel" aria-labelledby="wfa-user-tab" data-recipient-panel="user">` + userPicker + `<select data-wfa-user-id data-recipient-select="user" hidden aria-hidden="true" tabindex="-1"><option value=""></option>` + userOptions.String() + `</select></div><div id="wfa-role-panel" role="tabpanel" aria-labelledby="wfa-role-tab" data-recipient-panel="role" hidden>` + rolePicker + `<select data-wfa-role-id data-recipient-select="role" hidden aria-hidden="true" tabindex="-1"><option value=""></option>` + roleOptions.String() + `</select></div><p class="field-help recipient-add-message" data-wfa-add-message role="status" aria-live="polite" hidden></p><div class="button-row"><button type="button" class="btn-ghost" data-wfa-add-cancel>` + esc(tr(lang, "common.cancel")) + `</button><button type="button" class="btn" data-wfa-add-confirm disabled>` + esc(tr(lang, "wizard.add")) + `</button></div></dialog>`
	panel := `<section id="production-wfa-detail-panel" class="production-wfa-edit-panel" data-wfa-detail-panel aria-live="polite" hidden><div class="production-wfa-edit-heading"><h4 data-wfa-title></h4><span>` + esc(tr(lang, "production_routing.wfa_recipients")) + `</span></div><div class="production-wfa-recipient-row" data-wfa-automatic><span class="production-wfa-recipient-kind">` + esc(tr(lang, "production_routing.supervisor")) + `</span><span data-wfa-automatic-value>` + esc(tr(lang, "production_routing.checking")) + `</span></div><div class="production-wfa-recipient-row" data-wfa-additional><span class="production-wfa-recipient-kind">` + esc(tr(lang, "production_routing.additional_recipients")) + `</span><ul data-wfa-target-list></ul><button type="button" class="btn-ghost production-wfa-add-target" data-wfa-add-target>+ ` + esc(tr(lang, "wizard.add")) + `</button></div></section>`
	// The edit UI replaces the read table, but its script still reads the
	// Automatic recipients from the hidden pending source.
	pendingSource := ""
	if !strings.Contains(readTable, "data-wfa-pending-source") {
		pendingSource = `<div hidden data-wfa-pending-source>` + renderPendingAutomaticReviewerSource(view.TaskTypes, view, lang) + `</div>`
	}
	html := `<section class="production-routing-editor" aria-labelledby="production-routing-editor-title"><div class="page-heading"><div><h3 id="production-routing-editor-title">` + esc(tr(lang, "production_routing.wfa_recipients")) + `</h3><p class="field-help" data-wfa-recipient-basis>` + esc(tr(lang, "production_routing.automatic_recipients_are_this_production_s")) + `</p></div><span class="status-pill ` + esc(normalizeStatusClass(statusClass)) + `" role="status">` + esc(statusLabel) + `</span></div>` + readTable + pendingSource + `<form method="post" action="` + esc(formAction) + `" data-current-routing-form lang="` + esc(lang) + `" data-async-notification-apply data-apply-endpoint="/bot/admin/projects?apply_notifications=1" data-project-id="` + esc(p.KitsuProjectID) + `" data-success-url="` + esc(successURL) + `" data-no-pending="` + esc(tr(lang, "production_routing.no_pending_changes")) + `" data-pending-one="` + esc(tr(lang, "production_routing.pending_change")) + `" data-pending-many="` + esc(tr(lang, "production_routing.pending_changes")) + `" data-pending-instruction="` + esc(tr(lang, "production_routing.changes_are_pending_click_apply_below")) + `" data-stale-message="` + esc(tr(lang, "production_routing.another_edit_was_saved_your_pending")) + `" data-error-message="` + esc(tr(lang, "production_routing.changes_could_not_be_applied_your")) + `" data-error-production-not-writable="` + esc(tr(lang, "production_routing.this_production_is_read_only_so")) + `" data-error-reviewer-target="` + esc(tr(lang, "production_routing.the_selected_user_or_role_could")) + `" data-error-reviewer-unavailable="` + esc(tr(lang, "production_routing.team_membership_or_discord_permissions_could")) + `" data-error-route-removed="` + esc(tr(lang, "production_routing.the_forum_for_that_task_type")) + `" data-remove-label="` + esc(tr(lang, "production_routing.remove")) + `" data-empty-wfa="` + esc(tr(lang, "production_routing.no_matching_supervisor")) + `"><input type="hidden" name="expected_revision" value="` + esc(revision) + `"><div class="table-wrap wizard-plan-table"><table><thead><tr><th>` + esc(tr(lang, "production_routing.kitsu_task_type")) + `</th><th>` + esc(tr(lang, "wizard.step_plan")) + `</th></tr></thead><tbody data-current-routing-sort>` + rows.String() + `</tbody></table></div>` + panel + `<div class="button-row production-routing-editor-actions"><span data-pending-status aria-live="polite"></span><a class="btn-ghost" href="` + esc(withLang("/bot/admin/projects?project="+url.QueryEscape(p.KitsuProjectID)+"&tab=notifications", r)) + `">` + esc(tr(lang, "common.cancel")) + `</a><button type="submit" class="btn" data-apply-submit disabled>` + esc(tr(lang, "production_routing.apply")) + `</button></div><p data-apply-message role="alert"></p></form>` + addModal + `</section>`
	return html + currentRoutingEditorScript() + currentRecipientComboboxScript()
}

func currentRecipientComboboxScript() string {
	return `<script>
(function(){
  var modal=document.querySelector('[data-wfa-add-modal]');
  if(!modal)return;
  var pickers=Array.prototype.map.call(modal.querySelectorAll('[data-recipient-picker]'),function(picker){
    var combo=picker.querySelector('[role="combobox"]'),list=picker.querySelector('[role="listbox"]'),panel=picker.closest('[data-recipient-panel]'),select=panel&&panel.querySelector('select[data-recipient-select]'),valueNode=combo.querySelector('[data-recipient-combobox-value]'),empty=valueNode.textContent;
    if(!select)return null;
    function options(){return Array.prototype.slice.call(list.querySelectorAll('[role="option"]'))}
    function enabled(){return options().filter(function(option){return option.getAttribute('aria-disabled')!=='true'})}
    function sync(){var selected=select.selectedOptions&&select.selectedOptions[0];valueNode.textContent=selected&&selected.value?selected.textContent:empty;options().forEach(function(option){option.setAttribute('aria-selected',String(!!selected&&selected.value===option.dataset.wfaOptionValue))})}
    function close(){list.hidden=true;combo.setAttribute('aria-expanded','false');list.style.left='';list.style.top='';list.style.width='';list.style.maxHeight=''}
    function open(last){list.hidden=false;combo.setAttribute('aria-expanded','true');var anchor=combo.getBoundingClientRect(),dialog=picker.closest('dialog[open]'),bounds=dialog?dialog.getBoundingClientRect():{left:0,right:innerWidth,top:0,bottom:innerHeight},width=Math.min(anchor.width,innerWidth-16,bounds.right-bounds.left-16),left=Math.max(bounds.left+8,Math.min(anchor.left,bounds.right-width-8)),contentHeight=list.scrollHeight||options().length*36+8,natural=Math.min(contentHeight,280,Math.round(innerHeight*.4)),below=Math.max(0,innerHeight-anchor.bottom-8),above=Math.max(0,anchor.top-bounds.top-8),height=natural,top;if(height<=below){top=anchor.bottom+4}else if(height<=above){top=anchor.top-height-4}else if(above>=below){height=above;top=anchor.top-height-4}else{height=below;top=anchor.bottom+4}list.style.left=left+'px';list.style.width=width+'px';list.style.maxHeight=height+'px';list.style.top=top+'px';var choices=enabled(),target=last?choices[choices.length-1]:choices[0];if(target){try{target.focus({preventScroll:true})}catch(_){target.focus()}}}
    function choose(option){if(!option||option.getAttribute('aria-disabled')==='true')return;select.value=option.dataset.wfaOptionValue;select.dispatchEvent(new Event('change',{bubbles:true}));sync();close();combo.focus()}
    combo.addEventListener('click',function(){if(combo.dataset.keyboardOpen==='true'){combo.dataset.keyboardOpen='';return}if(list.hidden)open(false);else close()});
    combo.addEventListener('keydown',function(event){if(event.key==='ArrowDown'||event.key==='ArrowUp'||event.key==='Enter'||event.key===' '){event.preventDefault();combo.dataset.keyboardOpen='true';open(event.key==='ArrowUp')}});
    list.addEventListener('click',function(event){var option=event.target.closest('[role="option"]');if(option)choose(option)});
    list.addEventListener('keydown',function(event){var choices=enabled(),index=choices.indexOf(document.activeElement),target=null;if(event.key==='ArrowDown'){event.preventDefault();target=choices[Math.min(index+1,choices.length-1)]}else if(event.key==='ArrowUp'){event.preventDefault();target=choices[Math.max(index-1,0)]}else if(event.key==='Home'){event.preventDefault();target=choices[0]}else if(event.key==='End'){event.preventDefault();target=choices[choices.length-1]}else if(event.key==='Enter'||event.key===' '){event.preventDefault();choose(document.activeElement)}else if(event.key==='Escape'){event.preventDefault();close();combo.focus()}else if(event.key==='Tab'){close()}if(target)target.focus()});
    select.addEventListener('change',sync);
    return{picker:picker,close:close,sync:sync}
  });
  pickers=pickers.filter(Boolean);
  document.addEventListener('pointerdown',function(event){pickers.forEach(function(item){if(!item.picker.contains(event.target))item.close()})});
  modal.addEventListener('cancel',function(){pickers.forEach(function(item){item.close()})});
  modal.addEventListener('close',function(){if(modal.open)return;pickers.forEach(function(item){item.close();item.sync()})});
  window.addEventListener('resize',function(){pickers.forEach(function(item){item.close()})});
  window.addEventListener('scroll',function(event){var scrolled=event.target;pickers.forEach(function(item){var list=item.picker.querySelector('[role="listbox"]');if(list.hidden||list.contains(scrolled))return;item.close()})},true)
})();
</script>`
}
