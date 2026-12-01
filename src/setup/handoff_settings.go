package setup

import (
	"app/src/api/kitsu"
	"app/src/model"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"gorm.io/gorm"
)

// The handoff wiring (redesign core v2 §3.3, 2026-11-23). The wiring is
// task type -> task types: the product dimension is gone, because the
// trigger is the status transition, not the publish. Studio-common routes
// are the default; a Production may override individual rows (or switch a
// row off). The no-assignee handling stays per-Production.
//
// Placement (owner correction, 2026-11-24): the studio-common editor is
// global, so it lives on the connection settings page next to the status
// -> role mapping, not inside one Production's page. The Production page
// (/admin/handoff?project=...) carries only the overrides and the
// no-assignee handling, plus a pointer to the connection settings page.
// Both editors render one row per source Task Type with the target
// checkboxes folded into a <details> summary, so the page stays compact
// however many Task Types the studio has.

var handoffTaskTypeLister = cachedSetupKitsuTaskTypes

var handoffFallbackOptions = []string{model.HandoffFallbackDisabled, model.HandoffFallbackUsers, model.HandoffFallbackAdmin}

func handoffFallbackLabel(lang, fallback string) string {
	switch fallback {
	case model.HandoffFallbackAdmin:
		return tr(lang, "handoff.notify_members_with_server_administrator_permiss")
	case model.HandoffFallbackUsers:
		return tr(lang, "handoff.notify_a_chosen_user")
	case model.HandoffFallbackDisabled:
		return tr(lang, "handoff.do_not_notify")
	}
	return fallback
}

// handoffTemplateRoutes is the standard wiring the connection automation
// seeds as studio routes: the folding of the old product-dimension table
// (core v2 §3.6). Storyboard and Concept intentionally have no row.
var handoffTemplateRoutes = []struct {
	From   string
	Notify []string
}{
	{"素材取り込み", []string{"Layout", "Compositing"}},
	{"Compositing", []string{"Layout", "Animation"}},
	{"Layout", []string{"Animation", "Lighting", "Compositing"}},
	{"Modeling", []string{"Rigging", "Shading", "Layout"}},
	{"Rigging", []string{"Animation"}},
	{"Animation", []string{"Lighting", "FX", "Rendering"}},
	{"FX", []string{"Lighting", "Compositing"}},
	{"Lighting", []string{"Rendering"}},
	{"Rendering", []string{"Compositing"}},
}

// studioTaskTypes returns the union of the Task Types of every Production:
// the studio wiring is global, so its editor cannot borrow one Production's
// list the way the per-Production page does.
func studioTaskTypes(db *gorm.DB) []kitsu.TaskType {
	seen := map[string]struct{}{}
	var out []kitsu.TaskType
	for _, project := range availableProjects(db) {
		for _, taskType := range handoffTaskTypeLister(db, project.KitsuProjectID) {
			if _, dup := seen[taskType.ID]; dup {
				continue
			}
			seen[taskType.ID] = struct{}{}
			out = append(out, taskType)
		}
	}
	return out
}

func taskTypeNamesByID(taskTypes []kitsu.TaskType) map[string]string {
	names := map[string]string{}
	for _, taskType := range taskTypes {
		names[taskType.ID] = taskType.Name
	}
	return names
}

// HandoffSettingsHandler serves /admin/handoff?project=<Kitsu project ID>:
// this Production's overrides and no-assignee handling.
func HandoffSettingsHandler(db *gorm.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		lang := currentLang(r)
		projectID := strings.TrimSpace(r.FormValue("project"))
		project := model.FindProjectByKitsuID(db, projectID)
		if project == nil {
			http.Error(w, "unknown Production", http.StatusNotFound)
			return
		}
		if r.Method == http.MethodPost {
			if project.ValidationOnly || ValidationOnlyModeEnabled() {
				http.Error(w, "validation-only Production is read-only", http.StatusForbidden)
				return
			}
			if err := saveProductionHandoffForm(db, r, projectID); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				fmt.Fprint(w, renderHandoffSettingsPage(db, r, lang, *project, err))
				return
			}
			http.Redirect(w, r, withLang("/bot/admin/handoff?project="+url.QueryEscape(projectID), r)+"&msg=saved", http.StatusSeeOther)
			return
		}
		fmt.Fprint(w, renderHandoffSettingsPage(db, r, lang, *project, nil))
	}
}

// errHandoffRoutesInvalid marks a wiring the page refuses to store; the page
// renders its message as-is.
var errHandoffRoutesInvalid = errors.New("handoff routes invalid")

// taskRouteFormJoiner validates notify targets against the known Task
// Types: a route naming a Task Type that does not exist would silently
// never fire (core v2 §3.3 save-time validation).
func taskRouteFormJoiner(taskTypes []kitsu.TaskType) func(values []string) (string, error) {
	known := map[string]string{}
	for _, taskType := range taskTypes {
		known[taskType.ID] = taskType.Name
	}
	return func(values []string) (string, error) {
		var ids []string
		for _, value := range values {
			value = strings.TrimSpace(value)
			if value == "" {
				continue
			}
			if _, ok := known[value]; !ok {
				return "", fmt.Errorf("%w: 通知先のタスクタイプ %s がこの製作にありません", errHandoffRoutesInvalid, value)
			}
			ids = append(ids, value)
		}
		return model.JoinHandoffNotifyIDs(ids), nil
	}
}

// parseStudioRoutesForm reads the studio layer of a wiring form. An
// unchecked row deletes its route; the explicit none checkbox stores the
// no-handoff mark instead.
func parseStudioRoutesForm(r *http.Request, taskTypes []kitsu.TaskType) (routes []model.StudioTaskRoute, deletes []string, err error) {
	_ = r.ParseForm()
	joinNotify := taskRouteFormJoiner(taskTypes)
	for _, taskType := range taskTypes {
		if _, none := r.Form["st_none_"+taskType.ID]; none {
			routes = append(routes, model.StudioTaskRoute{FromTaskTypeID: taskType.ID, FromTaskTypeName: taskType.Name, NotifyTaskTypeIDs: model.TaskRouteNone})
		} else if joined, jerr := joinNotify(r.Form["st_notify_"+taskType.ID]); jerr != nil {
			return nil, nil, jerr
		} else if joined != "" {
			routes = append(routes, model.StudioTaskRoute{FromTaskTypeID: taskType.ID, FromTaskTypeName: taskType.Name, NotifyTaskTypeIDs: joined})
		} else {
			deletes = append(deletes, taskType.ID)
		}
	}
	return routes, deletes, nil
}

// parseProductionRoutesForm reads the override layer of a wiring form.
func parseProductionRoutesForm(r *http.Request, productionID string, taskTypes []kitsu.TaskType) (overrides []model.ProductionTaskRoute, deletes []string, err error) {
	_ = r.ParseForm()
	joinNotify := taskRouteFormJoiner(taskTypes)
	for _, taskType := range taskTypes {
		switch mode := strings.TrimSpace(r.FormValue("ov_mode_" + taskType.ID)); mode {
		case "", "inherit":
			deletes = append(deletes, taskType.ID)
		case "none":
			overrides = append(overrides, model.ProductionTaskRoute{ProductionID: productionID, FromTaskTypeID: taskType.ID, FromTaskTypeName: taskType.Name, NotifyTaskTypeIDs: model.TaskRouteNone})
		case "custom":
			joined, jerr := joinNotify(r.Form["ov_notify_"+taskType.ID])
			if jerr != nil {
				return nil, nil, jerr
			}
			if joined == "" {
				return nil, nil, fmt.Errorf("%w: %s の上書きで受け渡し先が選ばれていません", errHandoffRoutesInvalid, taskType.Name)
			}
			overrides = append(overrides, model.ProductionTaskRoute{ProductionID: productionID, FromTaskTypeID: taskType.ID, FromTaskTypeName: taskType.Name, NotifyTaskTypeIDs: joined})
		default:
			return nil, nil, fmt.Errorf("%w: %s の上書き方法が不正です", errHandoffRoutesInvalid, taskType.Name)
		}
	}
	return overrides, deletes, nil
}

// saveStudioRoutes stores one submit of the studio wiring form on the
// connection settings page.
func saveStudioRoutes(db *gorm.DB, r *http.Request) error {
	routes, deletes, err := parseStudioRoutesForm(r, studioTaskTypes(db))
	if err != nil {
		return err
	}
	return db.Transaction(func(tx *gorm.DB) error {
		for _, route := range routes {
			if err := model.SaveStudioTaskRoute(tx, route); err != nil {
				return err
			}
		}
		for _, id := range deletes {
			if err := model.DeleteStudioTaskRoute(tx, id); err != nil {
				return err
			}
		}
		return nil
	})
}

// saveProductionHandoffForm stores one submit of the Production handoff
// page: this Production's overrides and the no-assignee handling. The
// studio routes are not part of this form (they are edited on the
// connection settings page), so a submit here never touches them.
func saveProductionHandoffForm(db *gorm.DB, r *http.Request, productionID string) error {
	overrides, overrideDeletes, err := parseProductionRoutesForm(r, productionID, handoffTaskTypeLister(db, productionID))
	if err != nil {
		return err
	}
	return db.Transaction(func(tx *gorm.DB) error {
		for _, route := range overrides {
			if err := model.SaveProductionTaskRoute(tx, route); err != nil {
				return err
			}
		}
		for _, id := range overrideDeletes {
			if err := model.DeleteProductionTaskRoute(tx, productionID, id); err != nil {
				return err
			}
		}
		// The no-assignee handling rides the existing handoff config; the
		// legacy product routes are carried over untouched (they are history
		// now, and the production reset removes them deliberately).
		settings := model.ProductionHandoffSettings{Config: model.ProductionHandoffConfig{
			ProductionID:   productionID,
			NoAssignee:     strings.TrimSpace(r.FormValue("no_assignee")),
			FallbackUserID: strings.TrimSpace(r.FormValue("fallback_user")),
		}}
		if existing, ok, lerr := model.LoadProductionHandoffSettings(tx, productionID); lerr == nil && ok {
			settings.Routes = existing.Routes
			settings.ProductTypes = existing.ProductTypes
		}
		return model.SaveProductionHandoffSettings(tx, settings)
	})
}

// routeSelectionSummary renders a stored wiring value as one compact line:
// the no-handoff mark, the receiving Task Type names, or "no wiring". The
// names follow the canonical Task Type order (the order of taskTypes), not
// the order they were selected or stored in.
func routeSelectionSummary(joined string, taskTypes []kitsu.TaskType, namesByID map[string]string, lang string) string {
	if joined == model.TaskRouteNone {
		return tr(lang, "handoff.no_handoff")
	}
	selected := map[string]struct{}{}
	for _, id := range model.SplitHandoffNotifyIDs(joined) {
		selected[id] = struct{}{}
	}
	var names []string
	seen := map[string]struct{}{}
	for _, taskType := range taskTypes {
		if _, ok := selected[taskType.ID]; ok {
			if name := namesByID[taskType.ID]; name != "" {
				names = append(names, name)
				seen[taskType.ID] = struct{}{}
			}
		}
	}
	for _, id := range model.SplitHandoffNotifyIDs(joined) {
		if _, ok := seen[id]; !ok {
			if name := namesByID[id]; name != "" {
				names = append(names, name)
				seen[id] = struct{}{}
			}
		}
	}
	if len(names) == 0 {
		return tr(lang, "handoff.no_wiring")
	}
	return strings.Join(names, ", ")
}

// routeSummaryClass marks a wiring summary line as wired or unwired so the
// stylesheet can keep unwired rows muted and reserve the accent color for
// the open/interactive state.
func routeSummaryClass(joined string) string {
	if joined == "" || joined == model.TaskRouteNone {
		return "handoff-route-summary is-unwired"
	}
	return "handoff-route-summary is-wired"
}

// routeTargetCheckboxes renders one row's notify checkboxes, folded by the
// caller into a <details> block. The source Task Type itself is never
// offered — a Task Type cannot hand off to itself — but a stored
// self-route (possible from the older editor, which did offer it) is
// carried through a hidden input, so saving the page does not silently
// drop stored data the UI no longer offers.
func routeTargetCheckboxes(prefix, fromID string, taskTypes []kitsu.TaskType, selected []string) string {
	chosen := map[string]struct{}{}
	for _, id := range selected {
		chosen[id] = struct{}{}
	}
	var b strings.Builder
	for _, taskType := range taskTypes {
		if taskType.ID == fromID {
			continue
		}
		checked := ""
		if _, ok := chosen[taskType.ID]; ok {
			checked = " checked"
		}
		b.WriteString(`<label class="checkbox-label"><input type="checkbox" name="` + esc(prefix+fromID) + `" value="` + esc(taskType.ID) + `"` + checked + ` data-route-name="` + esc(taskType.Name) + `"> ` + esc(taskType.Name) + `</label>`)
	}
	return b.String()
}

// studioRouteState is one source Task Type's stored studio wiring.
type studioRouteState struct {
	taskType kitsu.TaskType
	joined   string
	none     bool
	selected []string
}

func studioRouteStates(db *gorm.DB, taskTypes []kitsu.TaskType) []studioRouteState {
	studioByFrom := map[string]model.StudioTaskRoute{}
	if routes, err := model.LoadStudioTaskRoutes(db); err == nil {
		for _, route := range routes {
			studioByFrom[route.FromTaskTypeID] = route
		}
	}
	states := make([]studioRouteState, 0, len(taskTypes))
	for _, taskType := range taskTypes {
		studio := studioByFrom[taskType.ID]
		none := studio.NotifyTaskTypeIDs == model.TaskRouteNone
		selected := model.SplitHandoffNotifyIDs(studio.NotifyTaskTypeIDs)
		if none {
			selected = nil
		}
		states = append(states, studioRouteState{taskType: taskType, joined: studio.NotifyTaskTypeIDs, none: none, selected: selected})
	}
	return states
}

// routeChipsStatic renders a stored wiring value as read-only chips: the
// target names, the explicit no-handoff mark, or "no wiring".
func routeChipsStatic(state studioRouteState, namesByID map[string]string, lang string) string {
	if state.none {
		return `<span class="route-chip route-chip-static">` + esc(tr(lang, "handoff.no_handoff")) + `</span>`
	}
	if len(state.selected) == 0 {
		return `<span class="route-none-label">` + esc(tr(lang, "handoff.no_wiring")) + `</span>`
	}
	var b strings.Builder
	for _, id := range state.selected {
		name := namesByID[id]
		if name == "" {
			name = id
		}
		b.WriteString(`<span class="route-chip route-chip-static">` + esc(name) + `</span>`)
	}
	return b.String()
}

// renderStudioRoutesSection is the studio-common wiring editor on the
// wiring subpage. Every Task Type is listed as a row from the start;
// normal mode is read-only and one page-level「配線を編集」button switches
// the whole page into edit mode. Rows with targets are wired; rows without
// targets store nothing.
func renderStudioRoutesSection(db *gorm.DB, lang string, r *http.Request) string {
	taskTypes := studioTaskTypes(db)
	if len(taskTypes) == 0 {
		return ""
	}
	namesByID := taskTypeNamesByID(taskTypes)
	states := studioRouteStates(db, taskTypes)
	var rows strings.Builder
	for _, state := range states {
		taskType := state.taskType
		var addOptions strings.Builder
		addOptions.WriteString(`<option value="">` + esc(tr(lang, "handoff.choose_a_destination")) + `</option>`)
		selectedSet := map[string]struct{}{}
		for _, id := range state.selected {
			selectedSet[id] = struct{}{}
		}
		for _, target := range taskTypes {
			if target.ID == taskType.ID {
				continue
			}
			if _, ok := selectedSet[target.ID]; ok {
				continue
			}
			addOptions.WriteString(`<option value="` + esc(target.ID) + `">` + esc(target.Name) + `</option>`)
		}
		rows.WriteString(`<div class="route-item" data-route-item="` + esc(taskType.ID) + `">` +
			`<div class="route-row" data-route-row="` + esc(taskType.ID) + `">` +
			`<span class="route-src">` + esc(taskType.Name) + `</span>` +
			`<div class="route-row-body">` +
			`<span class="route-chips" data-route-chips>` + routeChipsStatic(state, namesByID, lang) + `</span>` +
			`</div>` +
			`<div class="route-editor" data-route-editor="` + esc(taskType.ID) + `" hidden>` +
			`<div class="route-hidden-inputs" style="display:none">` + routeTargetCheckboxes("st_notify_", taskType.ID, taskTypes, state.selected) + `</div>` +
			`<div class="route-targets-editor" data-route-targets-editor>` +
			`<div class="route-add-line"><select data-route-add-select aria-label="` + esc(tr(lang, "handoff.choose_a_destination")) + `">` + addOptions.String() + `</select>` +
			`<button type="button" class="btn sm" data-route-add>` + esc(tr(lang, "wizard.add")) + `</button></div></div>` +
			`</div></div></div>`)
	}
	return `<form method="post" action="` + esc(withLang("/bot/admin/bot/wiring", r)) + `" class="section-stack" data-route-editor-root data-no-wiring-label="` + esc(tr(lang, "handoff.no_wiring")) + `">` +
		`<input type="hidden" name="action" value="save_studio_routes">` +
		`<section class="flat-section" id="studio-routes">` +
		`<p class="field-help">` + esc(tr(lang, "handoff.wiring_that_tells_the_next_task")) + `</p>` +
		`<p class="field-help" data-kitsu-automation-dependency>` + esc(tr(lang, "handoff.kitsu_prerequisite_status_automations_must_be")) + `</p>` +
		renderStudioWiringApplicationState(db, lang) +
		rows.String() +
		`<div class="button-row">` +
		`<a class="btn-ghost" data-route-back href="` + esc(withLang("/bot/admin/bot", r)) + `">` + esc(tr(lang, "common.back_to_connections")) + `</a>` +
		`<button type="button" class="btn" data-route-edit-start>` + esc(tr(lang, "handoff.edit_wiring")) + `</button>` +
		`<span class="route-edit-actions button-row" data-route-edit-actions hidden style="margin-top:0">` +
		`<button type="button" class="btn-ghost" data-route-edit-cancel>` + esc(tr(lang, "common.cancel")) + `</button>` +
		`<button type="submit" class="btn">` + esc(tr(lang, "common.save")) + `</button>` +
		`</span></div></section></form>` + studioRoutesEditorScript
}

// renderStudioWiringApplicationState derives read-only studio default wiring
// and per-production override status from existing route rows.
func renderStudioWiringApplicationState(db *gorm.DB, lang string) string {
	if db == nil {
		return ""
	}
	studioRoutes, err := model.LoadStudioTaskRoutes(db)
	if err != nil {
		return ""
	}
	wiredCount := 0
	for _, route := range studioRoutes {
		if len(model.SplitHandoffNotifyIDs(route.NotifyTaskTypeIDs)) > 0 {
			wiredCount++
		}
	}
	studioState := tr(lang, "handoff.studio_default_wiring_not_configured")
	if wiredCount > 0 {
		studioState = trf(lang, "handoff.studio_default_wiring_configured_task_types", wiredCount)
	}
	var connectedCount int
	var overriddenNames []string
	for _, project := range model.ListProjects(db) {
		if project.ValidationOnly || strings.TrimSpace(project.KitsuProjectID) == "" {
			continue
		}
		connectedCount++
		overrides, err := model.LoadProductionTaskRoutes(db, project.KitsuProjectID)
		if err == nil && len(overrides) > 0 {
			name := strings.TrimSpace(project.Name)
			if name == "" {
				name = project.KitsuProjectID
			}
			overriddenNames = append(overriddenNames, name)
		}
	}
	prodState := tr(lang, "handoff.no_connected_productions_yet")
	if connectedCount > 0 {
		if len(overriddenNames) == 0 {
			prodState = trf(lang, "handoff.all_connected_productions_inherit_the_studio", connectedCount)
		} else {
			prodState = trf(lang, "handoff.per_production_overrides_in_of_productions", len(overriddenNames), connectedCount, strings.Join(overriddenNames, ", "))
		}
	}
	return `<p class="field-help" data-studio-wiring-state style="padding-bottom:8px;border-bottom:1px solid var(--border-subtle,rgba(255,255,255,0.08));">` + esc(studioState+tr(lang, "admin.text")+prodState) + `</p>`
}

// studioRoutesEditorScript drives the wiring editor's single page-level edit
// mode and chips: in normal mode rows stay read-only without × buttons; in
// edit mode every row exposes × chips and the right-pinned destination adder.
const studioRoutesEditorScript = `<script data-studio-routes-editor>(function(){var root=document.querySelector("[data-route-editor-root]");if(!root)return;var noWiringLabel=root.getAttribute("data-no-wiring-label")||"配線なし";var editing=root.classList.contains("is-editing");var editStart=root.querySelector("[data-route-edit-start]");var editCancel=root.querySelector("[data-route-edit-cancel]");var editActions=root.querySelector("[data-route-edit-actions]");var backLink=root.querySelector("[data-route-back]");function rebuild(item){var row=item.querySelector("[data-route-row]");var editor=item.querySelector("[data-route-editor]");if(!row||!editor)return;var chips=row.querySelector("[data-route-chips]");var boxes=editor.querySelectorAll("input[type=checkbox][name^=\"st_notify_\"]");var select=editor.querySelector("[data-route-add-select]");var checked=[];boxes.forEach(function(box){if(box.checked){checked.push(box)}});chips.innerHTML="";if(checked.length===0){var empty=document.createElement("span");empty.className="route-none-label";empty.textContent=noWiringLabel;chips.appendChild(empty)}else{checked.forEach(function(box){var chip=document.createElement("span");chip.className=editing?"route-chip":"route-chip route-chip-static";chip.textContent=box.getAttribute("data-route-name")||box.value;if(editing){var remove=document.createElement("button");remove.type="button";remove.textContent="×";remove.setAttribute("aria-label",chip.textContent);remove.addEventListener("click",function(){box.checked=false;rebuild(item)});chip.appendChild(remove)}chips.appendChild(chip)})}if(select){var current=select.value;var first=select.querySelector("option[value=\"\"]");select.innerHTML="";if(first)select.appendChild(first);boxes.forEach(function(box){if(box.checked)return;var option=document.createElement("option");option.value=box.value;option.textContent=box.getAttribute("data-route-name")||box.value;select.appendChild(option)});select.value=current}}function setEditing(next){editing=!!next;root.classList.toggle("is-editing",editing);if(editStart)editStart.hidden=editing;if(backLink)backLink.hidden=editing;if(editActions)editActions.hidden=!editing;root.querySelectorAll("[data-route-item]").forEach(function(item){var editor=item.querySelector("[data-route-editor]");item.classList.toggle("is-editing",editing);if(editor)editor.hidden=!editing;if(editing)rebuild(item)})}root.querySelectorAll("[data-route-item]").forEach(function(item){var editor=item.querySelector("[data-route-editor]");if(!editor)return;var boxes=editor.querySelectorAll("input[type=checkbox][name^=\"st_notify_\"]");var add=editor.querySelector("[data-route-add]");var select=editor.querySelector("[data-route-add-select]");if(add&&select){add.addEventListener("click",function(){var value=select.value;if(!value)return;boxes.forEach(function(box){if(box.value===value){box.checked=true}});rebuild(item)})}});if(editStart){editStart.addEventListener("click",function(){setEditing(true)})}if(editCancel){editCancel.addEventListener("click",function(){root.reset();setEditing(false);root.querySelectorAll("[data-route-item]").forEach(rebuild)})}if(editing){setEditing(true)}})();</script>`

// renderStudioRoutesDisplay is the read-only wiring list on the connection
// page's normal mode: every source with its targets as chips.
func renderStudioRoutesDisplay(db *gorm.DB, lang string, r *http.Request) string {
	taskTypes := studioTaskTypes(db)
	if len(taskTypes) == 0 {
		return ""
	}
	namesByID := taskTypeNamesByID(taskTypes)
	states := studioRouteStates(db, taskTypes)
	var rows strings.Builder
	for _, state := range states {
		rows.WriteString(`<div class="route-row"><span class="route-src">` + esc(state.taskType.Name) + `</span><span class="route-chips">` + routeChipsStatic(state, namesByID, lang) + `</span></div>`)
	}
	return `<section class="flat-section" aria-labelledby="studio-routes-display-title"><div class="flat-section-head"><h2 id="studio-routes-display-title">` + esc(tr(lang, "connections.handoff_wiring")) + `</h2><a class="btn-ghost" href="` + esc(withLang("/bot/admin/bot/wiring", r)) + `">` + esc(tr(lang, "common.edit")) + `</a></div>` +
		`<p class="field-help">` + esc(tr(lang, "handoff.wiring_that_tells_the_next_task")) + `</p>` +
		rows.String() + `</section>`
}

func renderHandoffSettingsPage(db *gorm.DB, r *http.Request, lang string, project model.Project, saveErr error) string {
	productionID := project.KitsuProjectID
	taskTypes := handoffTaskTypeLister(db, productionID)
	namesByID := taskTypeNamesByID(taskTypes)
	studioByFrom := map[string]model.StudioTaskRoute{}
	if routes, err := model.LoadStudioTaskRoutes(db); err == nil {
		for _, route := range routes {
			studioByFrom[route.FromTaskTypeID] = route
		}
	}
	overrideByFrom := map[string]model.ProductionTaskRoute{}
	if routes, err := model.LoadProductionTaskRoutes(db, productionID); err == nil {
		for _, route := range routes {
			overrideByFrom[route.FromTaskTypeID] = route
		}
	}
	var config model.ProductionHandoffConfig
	if settings, ok, err := model.LoadProductionHandoffSettings(db, productionID); err == nil && ok {
		config = settings.Config
	}

	var notices strings.Builder
	if r.FormValue("msg") == "saved" {
		notices.WriteString(`<div class="notice" role="status">` + esc(tr(lang, "forum.settings_saved")) + `</div>`)
	}
	errorHTML := ""
	if saveErr != nil {
		errorHTML = `<div class="notice notice-error" role="alert"><strong>` + esc(tr(lang, "common.could_not_save")) + `</strong><p>` + esc(saveErr.Error()) + `</p></div>`
	}

	editing := saveErr != nil || r.FormValue("edit") == "1"
	normalHidden := ""
	editHidden := " hidden"
	formClass := "section-stack"
	if editing {
		normalHidden = " hidden"
		editHidden = ""
		formClass = "section-stack is-editing"
	}

	var overrideRows strings.Builder
	for _, taskType := range taskTypes {
		override, hasOverride := overrideByFrom[taskType.ID]
		mode := "inherit"
		var overrideSelected []string
		if hasOverride {
			if override.NotifyTaskTypeIDs == model.TaskRouteNone {
				mode = "none"
			} else {
				mode = "custom"
				overrideSelected = model.SplitHandoffNotifyIDs(override.NotifyTaskTypeIDs)
			}
		}
		inheritedSummary := tr(lang, "handoff.no_wiring_2")
		if route, ok := studioByFrom[taskType.ID]; ok {
			inheritedSummary = routeSelectionSummary(route.NotifyTaskTypeIDs, taskTypes, namesByID, lang)
		}
		modeOptions := [][2]string{
			{"inherit", tr(lang, "handoff.inherit_the_studio_default")},
			{"none", tr(lang, "handoff.no_handoff_in_this_production")},
			{"custom", tr(lang, "handoff.override_for_this_production")},
		}
		inheritHidden, noneHidden, customHidden, editorHidden, resetHidden := "", "", " hidden", " hidden", " hidden"
		if editing {
			editorHidden = ""
		}
		if mode == "custom" {
			inheritHidden, customHidden = " hidden", ""
			if editing {
				resetHidden = ""
			}
		} else if mode == "none" {
			inheritHidden, noneHidden = " hidden", ""
			if editing {
				resetHidden = ""
			}
		}
		var addOptions strings.Builder
		addOptions.WriteString(`<option value="">` + esc(tr(lang, "handoff.choose_a_destination")) + `</option>`)
		selectedSet := map[string]struct{}{}
		for _, id := range overrideSelected {
			selectedSet[id] = struct{}{}
		}
		for _, target := range taskTypes {
			if target.ID == taskType.ID {
				continue
			}
			if _, ok := selectedSet[target.ID]; ok {
				continue
			}
			addOptions.WriteString(`<option value="` + esc(target.ID) + `">` + esc(target.Name) + `</option>`)
		}
		modeSelect := strings.Replace(forumSelect("ov_mode_"+taskType.ID, mode, modeOptions, ""), "<select ", "<select hidden ", 1)
		overrideRows.WriteString(`<div class="handoff-override-row" data-ov-row="` + esc(taskType.ID) + `">` +
			`<span class="src">` + esc(taskType.Name) + `</span>` +
			`<div class="route-row-body">` +
			modeSelect +
			`<span class="inh" data-handoff-summary="inherit"` + inheritHidden + `>` + esc(tr(lang, "handoff.inheriting")) + esc(inheritedSummary) + esc(tr(lang, "handoff.text")) + `</span>` +
			`<span class="inh is-override" data-handoff-summary="none"` + noneHidden + `>` + esc(tr(lang, "handoff.no_handoff_inherited")) + esc(inheritedSummary) + esc(tr(lang, "handoff.text")) + `</span>` +
			`<span class="inh is-override route-chips" data-handoff-summary="custom" data-ov-chips` + customHidden + `>` + routeChipsStatic(studioRouteState{selected: overrideSelected}, namesByID, lang) + `</span>` +
			`<button type="button" class="btn-ghost sm" data-ov-reset` + resetHidden + `>` + esc(tr(lang, "handoff.reset")) + `</button>` +
			`</div>` +
			`<div class="handoff-override-editor" data-ov-editor="` + esc(taskType.ID) + `"` + editorHidden + `>` +
			`<div class="route-hidden-inputs" style="display:none">` + routeTargetCheckboxes("ov_notify_", taskType.ID, taskTypes, overrideSelected) + `</div>` +
			`<div class="route-add-line"><select data-ov-add-select aria-label="` + esc(tr(lang, "handoff.choose_a_destination")) + `">` + addOptions.String() + `</select>` +
			`<button type="button" class="btn sm" data-ov-add>` + esc(tr(lang, "wizard.add")) + `</button></div>` +
			`</div></div>`)
	}

	if len(taskTypes) == 0 {
		overrideRows.WriteString(`<p class="state-explanation" role="status">` + esc(tr(lang, "handoff.no_task_types_were_found_for")) + `</p><div class="button-row"><a class="btn-ghost" href="` + esc(withLang("/bot/admin/bot", r)) + `">` + esc(tr(lang, "ia.bot_connection")) + `</a></div>`)
	}

	fallbackOptionsList := make([][2]string, 0, len(handoffFallbackOptions))
	for _, fallback := range handoffFallbackOptions {
		fallbackOptionsList = append(fallbackOptionsList, [2]string{fallback, handoffFallbackLabel(lang, fallback)})
	}

	noAssigneeValue := strings.TrimSpace(config.NoAssignee)
	if noAssigneeValue == "" {
		noAssigneeValue = model.HandoffFallbackDisabled
	}
	noAssigneeSelect := forumSelect("no_assignee", noAssigneeValue, fallbackOptionsList, "")
	if !editing {
		noAssigneeSelect = strings.Replace(noAssigneeSelect, "<select ", "<select hidden ", 1)
	}
	noAssigneeSummary := `<span class="handoff-noassignee-summary" data-handoff-noassignee-summary` + normalHidden + `>` + esc(handoffFallbackLabel(lang, noAssigneeValue)) + `</span>`
	fallbackField := ""
	if noAssigneeValue == model.HandoffFallbackUsers {
		fallbackUserOptions, fallbackMemberLabel := handoffFallbackMemberOptions(db, project.DiscordGuildID, config.FallbackUserID, lang)
		fallbackField = `<div id="handoff-fallback-user-field">` +
			`<label class="conn-field-label" for="handoff-fallback-user">` + esc(tr(lang, "handoff.member_to_notify")) + `</label>` +
			`<span class="handoff-noassignee-summary" data-handoff-member-summary` + normalHidden + `>` + esc(fallbackMemberLabel) + `</span>` +
			`<select id="handoff-fallback-user" name="fallback_user"` + editHidden + `>` + fallbackUserOptions + `</select>` +
			`</div>`
	}
	form := `<form method="post" action="` + esc(withLang("/bot/admin/handoff", r)) + `" class="` + formClass + `" data-handoff-override-root data-empty-label="` + esc(tr(lang, "handoff.add_a_destination")) + `">` +
		`<input type="hidden" name="project" value="` + esc(productionID) + `">` +
		`<section class="flat-section"><h2>` + esc(tr(lang, "handoff.overrides_for_this_production")) + `</h2>` +
		`<p class="field-help">` + esc(tr(lang, "handoff.leave_rows_inherited_unless_this_production")) + `</p>` +
		`<div class="handoff-routes">` + overrideRows.String() + `</div></section>` +
		`<section class="flat-section"><h2>` + esc(tr(lang, "handoff.when_nobody_is_assigned")) + `</h2>` +
		`<label class="conn-field-label" for="handoff-noassignee">` + esc(tr(lang, "handoff.recipient_when_nobody_is_assigned")) + `</label>` +
		noAssigneeSummary +
		noAssigneeSelect +
		`<p class="conn-note" data-handoff-noassignee-note` + editHidden + `>` + esc(tr(lang, "handoff.save_notify_a_chosen_user_to")) + `</p>` +
		fallbackField +
		`</section>` +
		`<div class="button-row">` +
		`<a class="btn-ghost" data-route-back` + normalHidden + ` href="` + esc(withLang("/bot/admin/projects?project="+url.QueryEscape(productionID)+"&tab=notifications", r)) + `">` + esc(tr(lang, "forum.back_to_notifications")) + `</a> ` +
		`<button type="button" class="btn" data-route-edit-start` + normalHidden + `>` + esc(tr(lang, "handoff.edit_wiring")) + `</button>` +
		`<span class="route-edit-actions button-row" data-route-edit-actions` + editHidden + ` style="margin-top:0">` +
		`<button type="button" class="btn-ghost" data-route-edit-cancel>` + esc(tr(lang, "common.cancel")) + `</button>` +
		`<button type="submit" class="btn">` + esc(tr(lang, "common.save")) + `</button>` +
		`</span></div></form>`

	breadcrumb := `<div class="prodname"><span class="lbl">` + esc(tr(lang, "wizard.production_label")) + `</span><span class="name">` + esc(project.Name) + `</span></div>`
	body := `<div class="section-stack">` + breadcrumb + errorHTML + notices.String() + form + `</div>` + handoffPageScript
	return adminPage(lang, tr(lang, "connections.handoff_wiring"), r, body)
}

// handoffPageScript drives the Production handoff page's single edit mode
// and presentation toggles: in normal mode rows stay read-only without ×
// chips; in edit mode each row exposes its target chips, reset button (when
// overridden), and right-pinned destination adder.
const handoffPageScript = `<script data-handoff-page>(function(){var root=document.querySelector("[data-handoff-override-root]");var emptyLabel=(root&&root.getAttribute("data-empty-label"))||"行き先を追加してください";var editing=!!(root&&root.classList.contains("is-editing"));var editStart=root&&root.querySelector("[data-route-edit-start]");var editCancel=root&&root.querySelector("[data-route-edit-cancel]");var editActions=root&&root.querySelector("[data-route-edit-actions]");var backLink=root&&root.querySelector("[data-route-back]");var rows=[];document.querySelectorAll("[data-ov-row]").forEach(function(row){var id=row.getAttribute("data-ov-row");var select=row.querySelector("select[name=\"ov_mode_"+id+"\"]");var editor=row.querySelector("[data-ov-editor=\""+id+"\"]");var chips=row.querySelector("[data-ov-chips]");var resetBtn=row.querySelector("[data-ov-reset]");if(!select||!editor)return;var boxes=editor.querySelectorAll("input[type=checkbox][name^=\"ov_notify_\"]");var addSelect=editor.querySelector("[data-ov-add-select]");var addBtn=editor.querySelector("[data-ov-add]");function rebuildChips(){if(!chips)return;var checked=[];boxes.forEach(function(b){if(b.checked)checked.push(b)});chips.innerHTML="";if(checked.length===0){var empty=document.createElement("span");empty.className="route-none-label";empty.textContent=emptyLabel;chips.appendChild(empty)}else{checked.forEach(function(b){var chip=document.createElement("span");chip.className=editing?"route-chip":"route-chip route-chip-static";chip.textContent=b.getAttribute("data-route-name")||b.value;if(editing){var rm=document.createElement("button");rm.type="button";rm.textContent="×";rm.setAttribute("aria-label",chip.textContent);rm.addEventListener("click",function(){b.checked=false;rebuildChips()});chip.appendChild(rm)}chips.appendChild(chip)})}if(addSelect){var cur=addSelect.value;var first=addSelect.querySelector("option[value=\"\"]");addSelect.innerHTML="";if(first)addSelect.appendChild(first);boxes.forEach(function(b){if(b.checked)return;var opt=document.createElement("option");opt.value=b.value;opt.textContent=b.getAttribute("data-route-name")||b.value;addSelect.appendChild(opt)});addSelect.value=cur}}function apply(){var mode=select.value;select.hidden=true;row.querySelectorAll("[data-handoff-summary]").forEach(function(span){span.hidden=span.getAttribute("data-handoff-summary")!==mode});editor.hidden=!editing;if(resetBtn)resetBtn.hidden=!editing||mode==="inherit";if(mode!=="custom"){boxes.forEach(function(b){b.checked=false})}rebuildChips()}if(resetBtn){resetBtn.addEventListener("click",function(){select.value="inherit";boxes.forEach(function(b){b.checked=false});apply()})}if(addBtn&&addSelect){addBtn.addEventListener("click",function(){var val=addSelect.value;if(!val)return;select.value="custom";boxes.forEach(function(b){if(b.value===val)b.checked=true});apply()})}rows.push(apply)});var fallback=document.querySelector("select[name=\"no_assignee\"]"),noAssigneeSummary=document.querySelector("[data-handoff-noassignee-summary]"),noAssigneeNote=document.querySelector("[data-handoff-noassignee-note]"),field=document.getElementById("handoff-fallback-user-field"),fallbackSelect=document.getElementById("handoff-fallback-user"),fallbackSummary=document.querySelector("[data-handoff-member-summary]");var applyFallback=function(){if(fallback)fallback.hidden=!editing;if(noAssigneeSummary)noAssigneeSummary.hidden=editing;if(noAssigneeNote)noAssigneeNote.hidden=!editing;if(fallbackSelect)fallbackSelect.hidden=!editing;if(fallbackSummary)fallbackSummary.hidden=editing;if(fallback&&field)field.hidden=fallback.value!=="users"};if(fallback&&field){fallback.addEventListener("change",applyFallback)}function setEditing(next){editing=!!next;if(root)root.classList.toggle("is-editing",editing);if(editStart)editStart.hidden=editing;if(backLink)backLink.hidden=editing;if(editActions)editActions.hidden=!editing;rows.forEach(function(apply){apply()});applyFallback()}if(editStart){editStart.addEventListener("click",function(){setEditing(true)})}if(editCancel){editCancel.addEventListener("click",function(){if(root)root.reset();setEditing(false)})}setEditing(editing)})();</script>`

func handoffFallbackMemberOptions(db *gorm.DB, guildID, current, lang string) (string, string) {
	current = strings.TrimSpace(current)
	var b strings.Builder
	emptyLabel := tr(lang, "handoff.choose")
	selectedLabel := emptyLabel
	b.WriteString(`<option value="">` + esc(emptyLabel) + `</option>`)
	var members []DiscordGuildMember
	if botToken := storedRuntimeDiscordBotToken(db); botToken != "" && isDiscordSnowflake(guildID) {
		loaded, status, err := cachedGuildMembers(guildID, botToken)
		if err == nil && status != guildDirectoryPending {
			members = loaded
		}
	}
	foundCurrent := false
	for _, member := range members {
		if member.User.Bot {
			continue
		}
		id := strings.TrimSpace(member.User.ID)
		if !isDiscordSnowflake(id) {
			continue
		}
		displayName := discordGuildMemberDisplayName(member)
		selected := ""
		if id == current {
			selected = " selected"
			foundCurrent = true
			selectedLabel = displayName
		}
		b.WriteString(`<option value="` + esc(id) + `"` + selected + `>` + esc(displayName) + `</option>`)
	}
	if current != "" && !foundCurrent {
		selectedLabel = current
		b.WriteString(`<option value="` + esc(current) + `" selected>` + esc(current) + `</option>`)
	}
	return b.String(), selectedLabel
}

// renderHandoffSettingsLink is the production page's entry to the wiring
// editor.
func renderHandoffSettingsLink(r *http.Request, project model.Project, lang string) string {
	return `<section class="section-card glass"><h2>` + esc(tr(lang, "handoff.material_handoff")) + `</h2>` +
		`<p class="field-help">` + esc(tr(lang, "handoff.choose_which_tasks_on_the_same")) + `</p>` +
		`<div class="button-row"><a class="btn" href="` + esc(withLang("/bot/admin/handoff?project="+url.QueryEscape(project.KitsuProjectID), r)) + `">` + esc(tr(lang, "handoff.open_handoff_mapping")) + `</a></div></section>`
}
