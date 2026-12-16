package setup

import (
	"app/src/api/kitsu"
	"app/src/model"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"gorm.io/gorm"
)

// The forum settings page configures the forum notification path for one
// Production. It lives beside, not inside, the lane routing editor: the two
// paths coexist until the lane path is removed, and a Production only uses the
// forum path once its mode is switched to forum here.

const discordChannelTypeForum = 15

type forumTagInfo struct {
	ID    string
	Name  string
	Emoji string
}

type forumChannelInfo struct {
	ID       string
	Name     string
	ParentID string
	Tags     []forumTagInfo
}

// Lookups are variables so tests run without Kitsu or Discord.
var (
	forumTaskTypeLister = cachedSetupKitsuTaskTypes
	forumStatusLister   = func(db *gorm.DB) ([]kitsu.TaskStatus, error) {
		return cachedKitsuTaskStatuses()
	}
	forumChannelLister = listGuildForumChannels
)

// listGuildForumChannels returns the guild's forum channels with their tags.
// It goes through the shared cache refresh, so saves get fresh data while
// page rendering stays non-blocking.
func listGuildForumChannels(guildID, botToken string) ([]forumChannelInfo, error) {
	body, status, err := guildChannelListCache.refresh(guildID, botToken)
	if err != nil {
		return nil, err
	}
	if status >= 400 {
		return nil, discordBotAPIError("discord guild channel list failed", status, body)
	}
	return decodeGuildForumChannels(body)
}

// decodeGuildForumChannels reads the forum channels (with their tags) from a
// raw guild channel list body, which may come from the cache.
func decodeGuildForumChannels(body []byte) ([]forumChannelInfo, error) {
	var raw []struct {
		ID            string `json:"id"`
		Name          string `json:"name"`
		Type          int    `json:"type"`
		ParentID      string `json:"parent_id"`
		AvailableTags []struct {
			ID    string `json:"id"`
			Name  string `json:"name"`
			Emoji string `json:"emoji_name"`
		} `json:"available_tags"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("discord guild channel list response was invalid")
	}
	var forums []forumChannelInfo
	for _, channel := range raw {
		if channel.Type != discordChannelTypeForum {
			continue
		}
		forum := forumChannelInfo{ID: channel.ID, Name: channel.Name, ParentID: strings.TrimSpace(channel.ParentID)}
		for _, tag := range channel.AvailableTags {
			forum.Tags = append(forum.Tags, forumTagInfo{ID: tag.ID, Name: tag.Name, Emoji: tag.Emoji})
		}
		forums = append(forums, forum)
	}
	return forums, nil
}

var forumRoleOptions = []string{model.ForumRoleWFA, model.ForumRoleRetake, model.ForumRoleDone, model.ForumRoleWIP}

// forumTagIDForRole returns the ID of the forum's tag named after the role's
// standard tag name (WFA / RETAKE / DONE / WIP, case-insensitive), or "" when
// the forum has no such tag.
func forumTagIDForRole(tags []forumTagInfo, role string) string {
	for _, want := range forumAutoTagNames {
		if want.Role != role {
			continue
		}
		for _, got := range tags {
			if strings.EqualFold(strings.TrimSpace(got.Name), want.Name) {
				return got.ID
			}
		}
	}
	return ""
}

// deriveForumTagsFromChannels builds the tag mapping for every routed forum
// from the forum's own tag names. Owner decision 2026-11-18: every forum uses
// the same four standard tags, so the mapping is derived at save time instead
// of being assigned per forum on the page.
func deriveForumTagsFromChannels(productionID string, routes []model.ProductionForumRoute, forums []forumChannelInfo) []model.ProductionForumTag {
	byID := make(map[string]forumChannelInfo, len(forums))
	for _, forum := range forums {
		byID[forum.ID] = forum
	}
	var tags []model.ProductionForumTag
	derived := map[string]struct{}{}
	for _, route := range routes {
		forumID := strings.TrimSpace(route.ForumChannelID)
		if forumID == "" {
			continue
		}
		if _, done := derived[forumID]; done {
			continue
		}
		derived[forumID] = struct{}{}
		forum, ok := byID[forumID]
		if !ok {
			continue
		}
		for _, role := range forumRoleOptions {
			if tagID := forumTagIDForRole(forum.Tags, role); tagID != "" {
				tags = append(tags, model.ProductionForumTag{ProductionID: productionID, ForumChannelID: forumID, Role: role, TagID: tagID})
			}
		}
	}
	return tags
}

func forumRoleLabel(lang, role string) string {
	switch role {
	case model.ForumRoleWFA:
		return tr(lang, "forum.waiting_for_approval_wfa")
	case model.ForumRoleRetake:
		return tr(lang, "forum.retake")
	case model.ForumRoleDone:
		return tr(lang, "forum.done")
	case model.ForumRoleWIP:
		return tr(lang, "forum.in_progress_tag_only")
	}
	return role
}

// forumTemplateRoleForStatus maps a Kitsu status name to the default forum
// role. Owner decision 2026-11-18: the mapping is decided by the status name,
// so it is applied as a template instead of being typed by the operator.
func forumTemplateRoleForStatus(name string) string {
	role, _ := forumTemplateStatusClass(name)
	return role
}

// forumTemplateStatusClass is the single name-based classifier of a status: the
// forum role it plays, and whether it belongs to Zou's built-in concept set
// (Neutral / Approved / Rejected) rather than the entity set. Concept statuses
// without a forum role return an empty role.
func forumTemplateStatusClass(name string) (role string, concept bool) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "waiting for approval":
		return model.ForumRoleWFA, false
	case "retake":
		return model.ForumRoleRetake, false
	case "done":
		return model.ForumRoleDone, false
	case "approved":
		return model.ForumRoleDone, true
	case "work in progress", "wip":
		return model.ForumRoleWIP, false
	case "neutral", "rejected":
		return "", true
	}
	return "", false
}

// forumTemplateStatusRolesFrom derives the same template from a status list
// already fetched, so callers do not request the list a second time.
func forumTemplateStatusRolesFrom(statuses []kitsu.TaskStatus) []model.ProductionForumStatusRole {
	var rows []model.ProductionForumStatusRole
	for _, status := range statuses {
		name := strings.TrimSpace(status.Name)
		if name == "" {
			name = status.ShortName
		}
		if role := forumTemplateRoleForStatus(name); role != "" {
			rows = append(rows, model.ProductionForumStatusRole{StatusID: status.ID, StatusName: name, Role: role})
		}
	}
	return rows
}

// ForumSettingsHandler serves /admin/forum?project=<Kitsu project ID>. It
// configures only the task type -> forum routing; the status -> role mapping
// lives on the bot settings page, and comment notifications always relay
// @mentions only.
func ForumSettingsHandler(db *gorm.DB, discordSettings func() (botToken, fallbackGuildID string)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		lang := currentLang(r)
		projectID := strings.TrimSpace(r.FormValue("project"))
		project := model.FindProjectByKitsuID(db, projectID)
		if project == nil {
			http.Error(w, "unknown Production", http.StatusNotFound)
			return
		}
		botToken, fallbackGuildID := discordSettings()
		if r.Method == http.MethodPost {
			if project.ValidationOnly || ValidationOnlyModeEnabled() {
				http.Error(w, "validation-only Production is read-only", http.StatusForbidden)
				return
			}
			if strings.TrimSpace(r.FormValue("action")) == "create_forums" {
				submitted := withCarriedStatusRoles(db, parseForumCreateForm(r, projectID))
				if formCarriedTaskTypeRows(r) && len(submitted.Routes) == 0 {
					// The page listed Task Type rows and none was ticked: report
					// that instead of falling back to the Kitsu list, which would
					// create a forum for every Task Type, the unrouted ones
					// included.
					err := fmt.Errorf("%w: %s", errForumCreateAction, tr(lang, "forum.tick_the_task_types"))
					w.WriteHeader(http.StatusBadRequest)
					fmt.Fprint(w, renderForumSettingsPage(db, r, lang, *project, botToken, fallbackGuildID, &submitted, err))
					return
				}
				previousForums := savedForumByTaskType(db, projectID)
				created, err := createForumsForTaskTypes(db, projectID, botToken, fallbackGuildID, submitted)
				if err == nil {
					target := withLang("/bot/admin/forum?project="+url.QueryEscape(projectID), r) + "&msg=forums_created"
					target += createdQuery(newlyRoutedTaskTypes(created.Routes, previousForums))
					http.Redirect(w, r, target, http.StatusSeeOther)
					return
				}
				// The forums may already exist, so show what was made and what is left.
				w.WriteHeader(http.StatusBadRequest)
				fmt.Fprint(w, renderForumSettingsPage(db, r, lang, *project, botToken, fallbackGuildID, &created, err))
				return
			}
			settings := withCarriedStatusRoles(db, parseForumSettingsForm(r, projectID))
			if len(settings.StatusRoles) == 0 {
				// First save of a Production whose roles were never set: the
				// name template fills them, the same way the create action
				// does, so one save still finishes the setup.
				if statuses, statusErr := forumStatusLister(db); statusErr == nil {
					settings.StatusRoles = studioForumStatusRoles(db, statuses)
				}
			}
			// The tag mapping is derived from each routed forum's own tag names,
			// so the save needs the live forum list. While Discord is unreachable
			// the saved mapping is kept, and a save with nothing to derive from is
			// refused instead of storing a configuration that cannot tag posts.
			guildID := strings.TrimSpace(settings.Config.GuildID)
			if guildID == "" {
				guildID = strings.TrimSpace(project.DiscordGuildID)
			}
			if guildID == "" {
				guildID = strings.TrimSpace(fallbackGuildID)
			}
			var forums []forumChannelInfo
			forumErr := fmt.Errorf("no Discord bot token or server ID")
			if strings.TrimSpace(botToken) != "" && guildID != "" {
				forums, forumErr = forumChannelLister(guildID, botToken)
			}
			if forumErr == nil {
				settings.Tags = deriveForumTagsFromChannels(projectID, settings.Routes, forums)
			} else if len(settings.Routes) > 0 {
				routed := map[string]struct{}{}
				for _, route := range settings.Routes {
					routed[route.ForumChannelID] = struct{}{}
				}
				if saved, ok, err := model.LoadProductionForumSettings(db, projectID); err == nil && ok && strings.TrimSpace(saved.Config.GuildID) == guildID {
					for _, tag := range saved.Tags {
						if _, keep := routed[tag.ForumChannelID]; keep {
							settings.Tags = append(settings.Tags, tag)
						}
					}
				}
				if len(settings.Tags) == 0 {
					err := &model.ForumSettingsError{Problems: []model.ForumSettingsProblem{{Code: model.ProblemForumListUnavailable}}}
					w.WriteHeader(http.StatusBadRequest)
					fmt.Fprint(w, renderForumSettingsPage(db, r, lang, *project, botToken, fallbackGuildID, &settings, err))
					return
				}
			}
			if err := model.SaveProductionForumSettings(db, settings); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				fmt.Fprint(w, renderForumSettingsPage(db, r, lang, *project, botToken, fallbackGuildID, &settings, err))
				return
			}
			resetUnroutedTaskTypeAlertRetries(projectID, settings.Routes)
			if strings.TrimSpace(settings.Config.GuildID) == "" {
				settings.Config.GuildID = guildID
			}
			RefreshForumPermissionProblems(db, projectID, project.Name, settings, botToken)
			http.Redirect(w, r, withLang("/bot/admin/forum?project="+url.QueryEscape(projectID), r)+"&msg=saved", http.StatusSeeOther)
			return
		}
		fmt.Fprint(w, renderForumSettingsPage(db, r, lang, *project, botToken, fallbackGuildID, nil, nil))
	}
}

// savedForumByTaskType reads the forum each Task Type was routed to before a
// create press, so the result can show only the forums that press created.
func savedForumByTaskType(db *gorm.DB, productionID string) map[string]string {
	saved, ok, err := model.LoadProductionForumSettings(db, productionID)
	if err != nil || !ok {
		return nil
	}
	forums := make(map[string]string, len(saved.Routes))
	for _, route := range saved.Routes {
		forums[route.TaskTypeID] = strings.TrimSpace(route.ForumChannelID)
	}
	return forums
}

// newlyRoutedTaskTypes names the Task Types this press gave a forum to: a route
// that carries a forum now and carried none before the press.
func newlyRoutedTaskTypes(routes []model.ProductionForumRoute, previous map[string]string) []string {
	var ids []string
	for _, route := range routes {
		if strings.TrimSpace(route.ForumChannelID) == "" || strings.TrimSpace(previous[route.TaskTypeID]) != "" {
			continue
		}
		ids = append(ids, route.TaskTypeID)
	}
	return ids
}

// createdQuery carries the Task Types a create press just gave a forum to. The
// redirected page names the new forums first instead of repeating the whole
// Production's forum state.
func createdQuery(taskTypeIDs []string) string {
	if len(taskTypeIDs) == 0 {
		return ""
	}
	return "&created=" + url.QueryEscape(strings.Join(taskTypeIDs, ","))
}

// parseCreatedTaskTypes reads the Task Type IDs createdQuery wrote.
func parseCreatedTaskTypes(raw string) map[string]struct{} {
	created := map[string]struct{}{}
	for _, id := range strings.Split(raw, ",") {
		if id = strings.TrimSpace(id); id != "" {
			created[id] = struct{}{}
		}
	}
	return created
}

// resetUnroutedTaskTypeAlertRetries drops the in-memory retry counts of the
// unrouted Task Type notices whose marker the save just cleared. The persistent
// marker defines the episode: a notice given up after MaxOpsAlertRetries failed
// deliveries would otherwise stay given up for the rest of the process, so a
// Task Type that loses its route again would never be reported.
func resetUnroutedTaskTypeAlertRetries(productionID string, routes []model.ProductionForumRoute) {
	for _, route := range routes {
		Stats.ClearUnroutedTaskTypeDeliveryFailures(model.UnroutedTaskTypeAlertKey(productionID, route.TaskTypeID))
	}
}

// parseForumSettingsForm reads the page's parallel-array fields. It needs no
// Kitsu or Discord lookup, so a save works while either is unreachable. Rows
// whose forum select is still empty are dropped: a saved route always points
// at a forum.
func parseForumSettingsForm(r *http.Request, productionID string) model.ProductionForumSettings {
	settings := model.ProductionForumSettings{Config: model.ProductionForumConfig{
		ProductionID: productionID,
		GuildID:      strings.TrimSpace(r.FormValue("guild_id")),
	}}
	for _, route := range parseForumTaskTypeRows(r, productionID) {
		if strings.TrimSpace(route.ForumChannelID) == "" {
			continue
		}
		settings.Routes = append(settings.Routes, route)
	}
	return settings
}

// parseForumCreateForm is parseForumSettingsForm for the create action. It keeps
// only the rows the operator ticked for creation: an empty forum select on its
// own no longer means "fill this row", so a press meant for one Task Type leaves
// the ones the operator keeps unrouted alone.
func parseForumCreateForm(r *http.Request, productionID string) model.ProductionForumSettings {
	settings := parseForumSettingsForm(r, productionID)
	_ = r.ParseForm()
	ticked := map[string]struct{}{}
	for _, taskTypeID := range r.Form["tt_create"] {
		if taskTypeID = strings.TrimSpace(taskTypeID); taskTypeID != "" {
			ticked[taskTypeID] = struct{}{}
		}
	}
	rows := parseForumTaskTypeRows(r, productionID)
	settings.Routes = make([]model.ProductionForumRoute, 0, len(rows))
	for _, route := range rows {
		if _, ok := ticked[route.TaskTypeID]; !ok {
			continue
		}
		settings.Routes = append(settings.Routes, route)
	}
	return settings
}

// formCarriedTaskTypeRows reports whether the submitted create form listed Task
// Type rows at all. A form that lists none is the automatic first run (or a page
// rendered before the Task Types arrived) and takes its Task Types from the
// Kitsu list; a form that lists rows but nothing ticked creates nothing.
func formCarriedTaskTypeRows(r *http.Request) bool {
	_ = r.ParseForm()
	for _, taskTypeID := range r.Form["tt_id"] {
		if strings.TrimSpace(taskTypeID) != "" {
			return true
		}
	}
	return false
}

// parseForumTaskTypeRows reads every Task Type row the page rendered, in page
// order, whether or not a forum was chosen for it.
func parseForumTaskTypeRows(r *http.Request, productionID string) []model.ProductionForumRoute {
	_ = r.ParseForm()
	ids, names, forums := r.Form["tt_id"], r.Form["tt_name"], r.Form["tt_forum"]
	routes := make([]model.ProductionForumRoute, 0, len(ids))
	for i := range ids {
		taskTypeID := strings.TrimSpace(ids[i])
		if taskTypeID == "" {
			continue
		}
		route := model.ProductionForumRoute{ProductionID: productionID, TaskTypeID: taskTypeID}
		if i < len(names) {
			route.TaskTypeName = strings.TrimSpace(names[i])
		}
		if i < len(forums) {
			route.ForumChannelID = strings.TrimSpace(forums[i])
		}
		routes = append(routes, route)
	}
	return routes
}

// withCarriedStatusRoles loads the saved status -> role rows for the
// Production so a forum-settings save (which replaces the whole settings
// bundle) preserves the mapping that is edited on the bot settings page.
func withCarriedStatusRoles(db *gorm.DB, settings model.ProductionForumSettings) model.ProductionForumSettings {
	if saved, ok, err := model.LoadProductionForumSettings(db, settings.Config.ProductionID); err == nil && ok {
		settings.StatusRoles = saved.StatusRoles
	}
	return settings
}

func forumSelect(name, selected string, options [][2]string, emptyLabel string) string {
	var b strings.Builder
	b.WriteString(`<select name="` + esc(name) + `"><option value="">` + esc(emptyLabel) + `</option>`)
	found := selected == ""
	for _, option := range options {
		if option[0] == selected {
			found = true
		}
		b.WriteString(`<option value="` + esc(option[0]) + `"` + selectedOptionAttr(option[0] == selected) + `>` + esc(option[1]) + `</option>`)
	}
	if !found {
		// A saved value the live list no longer offers stays visible and kept.
		b.WriteString(`<option value="` + esc(selected) + `" selected>` + esc(selected) + `</option>`)
	}
	b.WriteString(`</select>`)
	return b.String()
}

func renderForumSettingsPage(db *gorm.DB, r *http.Request, lang string, project model.Project, botToken, fallbackGuildID string, submitted *model.ProductionForumSettings, saveErr error) string {
	productionID := project.KitsuProjectID
	var current model.ProductionForumSettings
	if submitted != nil {
		current = *submitted
	} else if loaded, ok, err := model.LoadProductionForumSettings(db, productionID); err == nil && ok {
		current = loaded
	} else {
		current.Config = model.ProductionForumConfig{ProductionID: productionID}
	}
	guildID := strings.TrimSpace(current.Config.GuildID)
	if guildID == "" {
		guildID = strings.TrimSpace(project.DiscordGuildID)
	}
	if guildID == "" {
		guildID = strings.TrimSpace(fallbackGuildID)
	}

	var notices strings.Builder
	switch msg := r.FormValue("msg"); msg {
	case "forums_created":
		notices.WriteString(`<div class="notice" role="status">` + esc(tr(lang, "forum.created_the_forums_and_tags_and")) + `</div>`)
	case "saved":
		notices.WriteString(`<div class="notice" role="status">` + esc(tr(lang, "forum.settings_saved")) + `</div>`)
	}
	taskTypes := forumTaskTypeLister(db, productionID)
	_, statusErr := forumStatusLister(db)
	var forums []forumChannelInfo
	var forumErr error
	var staleNotice string
	refetchNeeded := false
	if strings.TrimSpace(botToken) != "" && guildID != "" {
		view := guildChannelListCache.view(guildID, botToken)
		if view.hasData() {
			if decoded, decodeErr := decodeGuildForumChannels(view.body); decodeErr == nil {
				forums = decoded
				if !view.fresh && view.fetchFailed {
					refetchNeeded = true
					staleNotice = guildChannelStaleNoticeText(lang, view.rateLimited)
				}
			} else {
				forumErr = decodeErr
			}
		} else {
			// No cached list yet (first view or every fetch has failed): the
			// background refresh may still land, so offer the manual refetch.
			refetchNeeded = true
			forumErr = fmt.Errorf("discord forum list unavailable")
		}
	} else {
		forumErr = fmt.Errorf("no Discord bot token or server ID")
	}
	if statusErr != nil {
		notices.WriteString(`<p class="field-help" role="status">` + esc(tr(lang, "forum.could_not_read_the_kitsu_status")) + `</p>`)
	}
	// A forum list the page could not read is a status of its own: it sits below
	// the creation result as small text, so a create that worked is never
	// mixed with a read that failed. Without a Bot token or server ID it is a
	// configuration problem instead of a transient one.
	listNotice := ""
	if forumErr != nil {
		key := "forum.could_not_read_the_discord_forum"
		if strings.TrimSpace(botToken) != "" && guildID != "" {
			key = "forum.forum_list_temporarily_unavailable"
		}
		listNotice = `<p class="field-help forum-list-status" role="status">` + esc(tr(lang, key)) + `</p>`
	}
	if staleNotice != "" {
		notices.WriteString(`<p class="field-help" role="status">` + esc(staleNotice) + `</p>`)
	}
	refetchButton := ""
	if refetchNeeded {
		refetchURL := withLang("/bot/admin/refresh-discord-channels?guild="+url.QueryEscape(guildID)+"&back="+url.QueryEscape(r.URL.RequestURI()), r)
		refetchButton = ` <a class="btn-ghost" href="` + esc(refetchURL) + `">` + esc(tr(lang, "forum.refresh_channel_info")) + `</a>`
	}

	forumOptions := make([][2]string, 0, len(forums))
	for _, forum := range forums {
		forumOptions = append(forumOptions, [2]string{forum.ID, forum.Name})
	}

	forumNames := map[string]string{}
	for _, forum := range forums {
		forumNames[forum.ID] = forum.Name
	}
	errorHTML := ""
	createFailed := saveErr != nil && errors.Is(saveErr, errForumCreateAction)
	if saveErr != nil {
		if createFailed {
			// Creation errors are already written for the operator in Japanese;
			// the result panel below shows them next to the current state.
		} else {
			errorHTML = `<div class="notice notice-error" role="alert"><strong>` + esc(tr(lang, "common.could_not_save")) + `</strong>` + forumSaveErrorMarkup(lang, saveErr, forumNames) + `</div>`
		}
	}

	routeByTaskType := map[string]model.ProductionForumRoute{}
	for _, route := range current.Routes {
		routeByTaskType[route.TaskTypeID] = route
	}
	var taskTypeRows strings.Builder
	seenTaskTypes := map[string]struct{}{}
	hasUnassignedForum := false
	for _, taskType := range taskTypes {
		seenTaskTypes[taskType.ID] = struct{}{}
		forumID := routeByTaskType[taskType.ID].ForumChannelID
		if strings.TrimSpace(forumID) == "" {
			hasUnassignedForum = true
		}
		taskTypeRows.WriteString(forumTaskTypeRow(lang, taskType.ID, taskType.Name, forumID, forumOptions))
	}
	for _, route := range current.Routes { // saved but no longer listed by Kitsu
		if _, ok := seenTaskTypes[route.TaskTypeID]; !ok {
			if strings.TrimSpace(route.ForumChannelID) == "" {
				hasUnassignedForum = true
			}
			taskTypeRows.WriteString(forumTaskTypeRow(lang, route.TaskTypeID, route.TaskTypeName, route.ForumChannelID, forumOptions))
		}
	}

	autoCheck := model.GetSetting(db, forumAutoCreateCheckKey(productionID))
	createButton := ""
	if hasUnassignedForum || autoCheck != "" {
		createButton = ` <button type="submit" name="action" value="create_forums" class="btn">` + esc(tr(lang, "forum.create_forums_and_tags_with_the")) + `</button>`
	}

	taskTypeTable := `<p class="state-explanation" role="status">` + esc(tr(lang, "forum.no_task_types_were_found_for")) + `</p>`
	if taskTypeRows.Len() > 0 {
		taskTypeTable = `<table class="data-table forum-map-table"><tbody>` + taskTypeRows.String() + `</tbody></table>`
	}

	form := `<form method="post" action="` + esc(withLang("/bot/admin/forum", r)) + `" class="section-stack">` +
		`<input type="hidden" name="project" value="` + esc(productionID) + `">` +
		`<section class="section-card glass"><h2>` + esc(tr(lang, "forum.task_type_forum")) + `</h2>` +
		`<label class="field-label" for="forum-guild">` + esc(tr(lang, "forum.discord_server_id")) + `</label><input id="forum-guild" name="guild_id" value="` + esc(guildID) + `" autocomplete="off">` +
		`<p class="field-help">` + esc(tr(lang, "forum.on_save_the_role_mapping_is")) + `</p>` +
		`<p class="field-help">` + esc(tr(lang, "forum.tick_the_task_types")) + `</p>` +
		taskTypeTable + `</section>` +
		`<div class="button-row"><a class="btn-ghost" href="` + esc(withLang("/bot/admin/projects?project="+url.QueryEscape(productionID)+"&tab=notifications", r)) + `">` + esc(tr(lang, "forum.back_to_notifications")) + `</a>` + refetchButton + ` <button type="submit" class="btn-ghost">` + esc(tr(lang, "common.save")) + `</button>` + createButton + `</div></form>`

	// The result panel appears after the create button ran (done or failed) and
	// whenever the connection's automatic creation left a failure mark.
	result := ""
	if r.FormValue("msg") == "forums_created" || createFailed || autoCheck != "" {
		failure := ""
		if createFailed {
			failure = saveErr.Error()
		} else if autoCheck != "" {
			failure = autoCheck
		}
		result = renderForumResultPanel(lang, current, taskTypes, forumNames, failure, r.FormValue("msg") == "forums_created", parseCreatedTaskTypes(r.FormValue("created")))
	}

	body := `<div class="section-stack"><section class="section-card glass"><h2>` + esc(project.Name) + `</h2></section>` + errorHTML + notices.String() + result + listNotice + form + `</div>`
	return adminPage(lang, tr(lang, "forum.forum_notification_settings"), r, body)
}

// renderForumResultPanel reports what the forum creation produced. A press that
// worked names only the forums it created and keeps the Production's existing
// forums folded away behind a disclosure; a failure keeps the full per-Task-Type
// state next to the failure text, so nothing is lost when something went wrong.
// createdTaskTypes holds the Task Types the press just gave a forum to.
func renderForumResultPanel(lang string, current model.ProductionForumSettings, taskTypes []kitsu.TaskType, forumNames map[string]string, failure string, justCreated bool, createdTaskTypes map[string]struct{}) string {
	tagRoles := map[string]struct{}{}
	for _, tag := range current.Tags {
		tagRoles[tag.ForumChannelID+"|"+tag.Role] = struct{}{}
	}
	routeByTaskType := map[string]model.ProductionForumRoute{}
	for _, route := range current.Routes {
		routeByTaskType[route.TaskTypeID] = route
	}
	forumName := func(route model.ProductionForumRoute) string {
		name := strings.TrimSpace(route.ForumChannelName)
		if name == "" {
			name = forumNames[route.ForumChannelID]
		}
		if name == "" {
			name = route.ForumChannelID
		}
		return strings.TrimPrefix(name, "#")
	}
	type stateRow struct{ id, name string }
	var rows []stateRow
	seen := map[string]struct{}{}
	for _, taskType := range taskTypes {
		rows = append(rows, stateRow{taskType.ID, taskType.Name})
		seen[taskType.ID] = struct{}{}
	}
	for _, route := range current.Routes {
		if _, ok := seen[route.TaskTypeID]; !ok {
			rows = append(rows, stateRow{route.TaskTypeID, route.TaskTypeName})
		}
	}
	pill := func(ok bool, yes, no string) string {
		if ok {
			return `<span class="status-pill success">` + esc(yes) + `</span>`
		}
		return `<span class="status-pill warning">` + esc(no) + `</span>`
	}
	var head strings.Builder
	head.WriteString(`<th scope="col">` + esc(tr(lang, "forum.task_type")) + `</th><th scope="col">` + esc(tr(lang, "wizard.step_plan")) + `</th>`)
	for _, role := range forumRoleOptions {
		head.WriteString(`<th scope="col">` + esc(strings.ToUpper(role)) + `</th>`)
	}
	table := func(tableRows []stateRow) string {
		if len(tableRows) == 0 {
			return ""
		}
		var body strings.Builder
		for _, row := range tableRows {
			route, routed := routeByTaskType[row.id]
			forumCell := pill(false, "", tr(lang, "forum.not_created"))
			if routed && strings.TrimSpace(route.ForumChannelID) != "" {
				forumCell = `<strong>#` + esc(forumName(route)) + `</strong>`
			}
			body.WriteString(`<tr><th scope="row">` + esc(row.name) + `</th><td>` + forumCell + `</td>`)
			for _, role := range forumRoleOptions {
				_, has := tagRoles[route.ForumChannelID+"|"+role]
				if has && routed {
					body.WriteString(`<td>` + pill(true, tr(lang, "forum.yes"), "") + `</td>`)
				} else {
					body.WriteString(`<td></td>`)
				}
			}
			body.WriteString(`</tr>`)
		}
		return `<div class="table-wrap"><table class="data-table"><thead><tr>` + head.String() + `</tr></thead><tbody>` + body.String() + `</tbody></table></div>`
	}
	routed, missing := 0, 0
	var newRows, existingRows []stateRow
	for _, row := range rows {
		route, ok := routeByTaskType[row.id]
		if !ok || strings.TrimSpace(route.ForumChannelID) == "" {
			missing++
			continue
		}
		routed++
		if _, isNew := createdTaskTypes[row.id]; isNew {
			newRows = append(newRows, row)
		} else {
			existingRows = append(existingRows, row)
		}
	}
	headline := tr(lang, "forum.current_state")
	summary := trf(lang, "forum.task_types_with_a_forum_not", routed, missing)
	var failureHTML, stateHTML string
	switch {
	case failure != "":
		headline = tr(lang, "forum.result_failed")
		failureHTML = `<div class="notice notice-error" role="alert"><strong>` + esc(tr(lang, "forum.what_failed")) + `</strong><p>` + esc(failure) + `</p></div>`
		if routed > 0 {
			stateHTML = table(rows)
		}
	case justCreated:
		headline = tr(lang, "forum.result_created")
		var b strings.Builder
		if len(newRows) > 0 {
			b.WriteString(`<p class="forum-result-new"><strong>` + esc(trf(lang, "forum.created_this_run", len(newRows))) + `</strong></p><ul class="forum-result-created">`)
			for _, row := range newRows {
				b.WriteString(`<li>#` + esc(forumName(routeByTaskType[row.id])) + `</li>`)
			}
			b.WriteString(`</ul>`)
		} else {
			b.WriteString(`<p class="field-help">` + esc(tr(lang, "forum.nothing_was_created_this_run")) + `</p>`)
		}
		if len(existingRows) > 0 {
			b.WriteString(`<details class="production-settings-disclosure advanced-details forum-result-existing"><summary>` + esc(trf(lang, "forum.existing_forums", len(existingRows))) + `</summary>` + table(existingRows) + `</details>`)
		}
		stateHTML = b.String()
	}
	return `<section class="section-card glass forum-result" id="forum-result"><h2>` + esc(tr(lang, "forum.creation_result_and_current_state")) + `</h2>` +
		`<p class="field-help" role="status">` + esc(headline+" — "+summary) + `</p>` + failureHTML + stateHTML + `</section>`
}

// forumTaskTypeRow renders one Task Type row: a per-row create checkbox (an
// empty forum select alone does not mean "create this one"), the Task Type name
// it labels, the hidden fields the save path reads, and the forum select.
func forumTaskTypeRow(lang, id, name, selected string, forumOptions [][2]string) string {
	return `<tr><td><label class="checkbox-label"><input type="checkbox" name="tt_create" value="` + esc(id) + `"> ` + esc(name) + `</label>` +
		`<input type="hidden" name="tt_id" value="` + esc(id) + `"><input type="hidden" name="tt_name" value="` + esc(name) + `"></td><td>` +
		forumSelect("tt_forum", selected, forumOptions, tr(lang, "forum.no_forum")) + `</td></tr>`
}

// selectedOptionAttr returns the attribute with its leading space, so it can be
// appended right after the value attribute.
func selectedOptionAttr(selected bool) string {
	if selected {
		return " selected"
	}
	return ""
}

// renderForumSettingsLink adds the entry to the forum settings page under the
// Production's notifications tab.
func renderForumSettingsLink(db *gorm.DB, r *http.Request, p model.Project, lang string) string {
	return `<section class="section-card glass"><h2>` + esc(tr(lang, "forum.forum_notifications")) + `</h2>` +
		`<div class="button-row"><a class="btn" href="` + esc(withLang("/bot/admin/forum?project="+url.QueryEscape(p.KitsuProjectID), r)) + `">` + esc(tr(lang, "forum.open_forum_settings")) + `</a></div></section>`
}

// forumSaveErrorMarkup words a rejected save in the viewer's language. Internal
// errors are not shown verbatim; the structured validation problems are.
func forumSaveErrorMarkup(lang string, err error, forumNames map[string]string) string {
	var settingsErr *model.ForumSettingsError
	if !errors.As(err, &settingsErr) {
		return `<p>` + esc(tr(lang, "forum.the_settings_could_not_be_stored")) + `</p>`
	}
	var b strings.Builder
	b.WriteString(`<ul>`)
	for _, problem := range settingsErr.Problems {
		b.WriteString(`<li>` + esc(forumProblemText(lang, problem, forumNames)) + `</li>`)
	}
	b.WriteString(`</ul>`)
	return b.String()
}

func forumProblemText(lang string, problem model.ForumSettingsProblem, forumNames map[string]string) string {
	// Forum arguments are channel IDs; show the forum's name when it is known.
	forumLabel := func(i int) string {
		id := ""
		if i < len(problem.Args) {
			id = problem.Args[i]
		}
		if name := forumNames[id]; name != "" {
			return name
		}
		return id
	}
	arg := func(i int) string {
		if i < len(problem.Args) {
			return problem.Args[i]
		}
		return ""
	}
	switch problem.Code {
	case model.ProblemProductionRequired:
		return tr(lang, "forum.the_production_could_not_be_identified")
	case model.ProblemRouteIncomplete:
		return tr(lang, "forum.a_task_type_forum_pair_is")
	case model.ProblemTaskTypeDuplicate:
		return tr(lang, "forum.the_same_task_type_is_set") + arg(0)
	case model.ProblemStatusNoRole:
		return tr(lang, "forum.a_status_has_no_valid_role") + arg(0)
	case model.ProblemStatusDuplicate:
		return tr(lang, "forum.the_same_status_is_set_more") + arg(0)
	case model.ProblemTagUnroutedForum:
		return tr(lang, "forum.tags_are_set_for_a_forum") + forumLabel(0)
	case model.ProblemTagInvalid:
		return tr(lang, "forum.a_tag_setting_is_not_valid") + forumLabel(0) + tr(lang, "forum.text_3")
	case model.ProblemTagRoleDuplicate:
		return tr(lang, "forum.a_role_has_more_than_one") + forumLabel(0) + tr(lang, "forum.role") + forumRoleLabel(lang, arg(1)) + tr(lang, "forum.text_3")
	case model.ProblemTagReused:
		return tr(lang, "forum.one_tag_is_used_for_more") + forumLabel(0) + tr(lang, "forum.text_3")
	case model.ProblemGuildRequired:
		return tr(lang, "forum.forum_mode_needs_the_discord_server")
	case model.ProblemRoutesRequired:
		return tr(lang, "forum.forum_mode_needs_at_least_one")
	case model.ProblemRoleStatusMissing:
		return tr(lang, "forum.no_kitsu_status_is_assigned_to") + forumRoleLabel(lang, arg(0)) + tr(lang, "forum.text")
	case model.ProblemForumTagMissing:
		return tr(lang, "forum.forum") + forumLabel(0) + tr(lang, "forum.has_no_tag_for_the_role") + forumRoleLabel(lang, arg(1)) + tr(lang, "forum.text_2")
	case model.ProblemForumListUnavailable:
		return tr(lang, "forum.deriving_the_tag_mapping_from_the")
	}
	return tr(lang, "forum.there_is_a_problem_with_the")
}
