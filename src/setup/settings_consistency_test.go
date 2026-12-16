package setup

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"app/src/api/kitsu"
	"app/src/model"
)

// settingsSourceFiles returns the non-test Go sources of this package, so a
// rule about user-facing wording or markup can be checked in one place.
func settingsSourceFiles(t *testing.T) map[string]string {
	t.Helper()
	paths, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	for _, path := range paths {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		files[path] = string(body)
	}
	return files
}

// The wiring editors have task types down the side and one checkbox per
// receiving task type: the studio table on the connection settings page,
// the override table on the Production page.
func TestHandoffRoutesTableRendersBothLayers(t *testing.T) {
	stubHandoffTaskTypes(t, handoffTaskTypes())
	db := newForumPageDB(t)
	if err := model.SaveStudioTaskRoute(db, model.StudioTaskRoute{FromTaskTypeID: "tt-lay", FromTaskTypeName: "Layout", NotifyTaskTypeIDs: "tt-anim,tt-light"}); err != nil {
		t.Fatal(err)
	}
	body := handoffGet(t, db).Body.String()
	if got := strings.Count(body, `<div class="handoff-routes">`); got != 1 {
		t.Fatalf("production page routes containers = %d, want 1 (overrides only)", got)
	}
	section := studioRoutesSection(t, db)
	if got := strings.Count(section, `id="studio-routes"`); got != 1 {
		t.Fatalf("studio section routes containers = %d, want 1", got)
	}
	for _, taskType := range handoffTaskTypes() {
		if !strings.Contains(body, `<span class="src">`+taskType.Name+`</span>`) {
			t.Fatalf("production row header %q missing", taskType.Name)
		}
		if !strings.Contains(section, `<span class="route-src">`+taskType.Name+`</span>`) {
			t.Fatalf("studio row header %q missing", taskType.Name)
		}
	}
	if !strings.Contains(section, `name="st_notify_tt-lay" value="tt-anim" checked`) || !strings.Contains(section, `name="st_notify_tt-lay" value="tt-light" checked`) {
		t.Fatal("saved studio wiring did not render checked")
	}
	if strings.Contains(section, `name="st_notify_tt-lay" value="tt-comp" checked`) {
		t.Fatal("an unwired receiver rendered checked")
	}
	// The production table shows what it inherits.
	if !strings.Contains(body, "Animation, Lighting") {
		t.Fatal("the production table must show the inherited wiring")
	}
}

func TestHandoffRoutesSaveRoundTrip(t *testing.T) {
	stubHandoffTaskTypes(t, handoffTaskTypes())
	db := newForumPageDB(t)
	form := url.Values{}
	form["st_notify_tt-lay"] = []string{"tt-anim"}
	if err := saveStudioRoutesRequest(t, db, form); err != nil {
		t.Fatalf("save studio routes: %v", err)
	}
	body := studioRoutesSection(t, db)
	if !strings.Contains(body, `name="st_notify_tt-lay" value="tt-anim" checked`) || strings.Contains(body, `name="st_notify_tt-lay" value="tt-comp" checked`) {
		t.Fatalf("saved wiring did not reload as saved: %s", body)
	}
}

func notificationsPanelFixture(t *testing.T, query string) string {
	t.Helper()
	db := newIAViewDB(t)
	p := model.Project{KitsuProjectID: "focus-production", Name: "Focus Production", Language: "en", DiscordGuildID: "123456789012345678"}
	db.Create(&p)
	if err := model.SaveProductionForumSettings(db, reviewerBrowserForumSettings(p.KitsuProjectID, p.DiscordGuildID,
		[]model.ProductionForumRoute{{ProductionID: p.KitsuProjectID, TaskTypeID: "compositing", TaskTypeName: "Compositing", ForumChannelID: "forum-comp", ForumChannelName: "compositing"}})); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("GET", "/bot/admin/projects?project=focus-production&tab=notifications&lang=en"+query, nil)
	return renderSelectedProductionPanel(db, r, p, "en", "notifications", "ok", "Healthy", "")
}

// While one section (the WFA recipients) is being edited, the other sections of
// the tab are hidden; outside editing all three are shown.
func TestNotificationsEditingShowsOnlyTheEditedSection(t *testing.T) {
	reading := notificationsPanelFixture(t, "")
	for _, want := range []string{"Forum notifications", "Material handoff", `id="wfa-recipients"`} {
		if !strings.Contains(reading, want) {
			t.Fatalf("read view missing %q", want)
		}
	}
	editing := notificationsPanelFixture(t, "&edit_routing=1")
	for _, hidden := range []string{"Forum notifications", "Open forum settings", "Material handoff", "Open handoff mapping"} {
		if strings.Contains(editing, hidden) {
			t.Fatalf("editing view still shows %q", hidden)
		}
	}
	if !strings.Contains(editing, `class="production-routing-editor"`) {
		t.Fatalf("editing view lost the section being edited: %s", editing)
	}
}

// Keyboard focus must be visible on every input, select and textarea, whatever
// a local rule did to the control's border or shadow.
func TestFocusRingIsAlwaysVisibleOnFormControls(t *testing.T) {
	css := adminThemeCSS
	last := css[strings.LastIndex(css, "Keyboard focus is always visible"):]
	for _, want := range []string{
		"input:focus-visible,select:focus-visible,textarea:focus-visible{outline:2px solid var(--border-focus)!important;outline-offset:2px!important}",
		"select:focus-visible,textarea:focus-visible{box-shadow:0 0 0 3px rgba(109,195,255,.35)!important}",
	} {
		if !strings.Contains(last, want) {
			t.Fatalf("final focus rule missing %q", want)
		}
	}
	// No rule after the focus rule may switch the outline off again.
	if strings.Contains(last, "outline:none") || strings.Contains(last, "outline:0") {
		t.Fatal("a rule after the focus rule removes the outline")
	}
	// The control's own rules never use !important to flatten the shadow, so the
	// focus rule above always wins.
	if regexp.MustCompile(`(input|select|textarea)[^{]*:focus[^{]*\{[^}]*(outline|box-shadow):\s*none\s*!important`).MatchString(css) {
		t.Fatal("a rule forces focus styles off with !important")
	}
}

// Between 761px and 1100px the team table keeps room for the @name and has no
// action column that could be clipped at the right edge.
func TestTeamTableBandKeepsDiscordColumnReadable(t *testing.T) {
	css := adminThemeCSS
	band := "@media(min-width:761px) and (max-width:1100px){"
	i := strings.Index(css, band)
	if i < 0 {
		t.Fatal("team table band rule is missing")
	}
	rule := css[i : i+strings.Index(css[i:], "\n")]
	for _, want := range []string{"production-team-col-role{width:15%}", "production-team-col-discord{width:28%}", "production-team-col-status{width:17%}"} {
		if !strings.Contains(rule, want) {
			t.Fatalf("band rule missing %q: %s", want, rule)
		}
	}
	if strings.Contains(css, "production-team-col-actions") {
		// The column group no longer has an actions column; leftover widths would be dead CSS.
		t.Log("note: leftover production-team-col-actions rule")
	}
}

// Every confirmation uses the one shared dialog: no native window.confirm is
// left, scripts reach the dialog through kitsusyncConfirm, the cancel button
// comes before the danger-coloured confirm button, and the wording is shared.
func TestConfirmationsUseTheSharedDialog(t *testing.T) {
	for name, body := range settingsSourceFiles(t) {
		if strings.Contains(body, "window.confirm") || regexp.MustCompile(`[^.\w]confirm\(`).MatchString(body) {
			t.Errorf("%s still uses a native confirm", name)
		}
	}
	for _, lang := range []string{"ja", "en"} {
		js := baseAdminJS(lang)
		for _, want := range []string{"window.kitsusyncConfirm = function", "openConfirm(", "activeCallback"} {
			if !strings.Contains(js, want) {
				t.Fatalf("%s: shared dialog script missing %q", lang, want)
			}
		}
	}
	files := settingsSourceFiles(t)
	var modal string
	for _, body := range files {
		if i := strings.Index(body, `id="deleteModal"`); i >= 0 {
			modal = body[i : i+strings.Index(body[i:], `</div></div></div>`)]
		}
	}
	if modal == "" {
		t.Fatal("shared confirmation dialog markup not found")
	}
	cancel, confirm := strings.Index(modal, `id="deleteCancelBtn"`), strings.Index(modal, `id="deleteConfirmBtn"`)
	if cancel < 0 || confirm < 0 || cancel > confirm {
		t.Fatalf("cancel must come before confirm in the dialog: %s", modal)
	}
	if !strings.Contains(modal, `id="deleteConfirmBtn" type="button" class="btn-danger"`) {
		t.Fatal("the confirm button must use the danger colour")
	}
	if !strings.Contains(files["pr199_user_linking_render.go"], "window.kitsusyncConfirm(unlink.dataset.confirm") {
		t.Fatal("the unlink action does not use the shared dialog")
	}
}

// Back / cancel comes first and the main action last, on every screen.
func TestButtonOrderIsBackThenPrimary(t *testing.T) {
	stubForumLookups(t, nil)
	db := newForumPageDB(t)
	w := httptest.NewRecorder()
	forumHandler(db)(w, httptest.NewRequest(http.MethodGet, "/bot/admin/forum?project=p1&lang=en", nil))
	forum := w.Body.String()
	order := func(name, body string, markers ...string) {
		t.Helper()
		last := -1
		for _, marker := range markers {
			i := strings.Index(body, marker)
			if i < 0 {
				t.Fatalf("%s: %q missing", name, marker)
			}
			if i < last {
				t.Fatalf("%s: %q is out of order (back → secondary → primary expected)", name, marker)
			}
			last = i
		}
	}
	order("forum settings", forum, "Back to notifications", `<button type="submit" class="btn-ghost">Save</button>`, `value="create_forums" class="btn">`)

	stubHandoffTaskTypes(t, handoffTaskTypes())
	order("handoff settings", handoffGet(t, db).Body.String(), "Back to notifications", `<button type="submit" class="btn">Save</button>`)

	files := settingsSourceFiles(t)
	for _, check := range []struct{ file, pattern string }{
		{"admin.go", `common\.cancel"\) \+ ` + "`" + `</a><button type="submit" class="btn">`},
		{"ia_views.go", `common\.cancel"\)\) \+ ` + "`" + `</a><button class="btn" type="submit"`},
		{"current_routing.go", `common\.cancel"\)\) \+ ` + "`" + `</a><button type="submit" class="btn" data-apply-submit`},
		{"handler.go", `common\.cancel"\)\) \+ ` + "`" + `</a>` + "`" + ` \+\s*` + "`" + `<button type="submit" class="btn-danger">`},
	} {
		if !regexp.MustCompile(check.pattern).MatchString(files[check.file]) {
			t.Errorf("%s: the cancel link must come before the primary button", check.file)
		}
	}
}

// One wording for "needs a look": 要確認 / Needs review. The old variants and the
// untranslated catalog label are gone.
func TestStatusWordingIsUnified(t *testing.T) {
	for name, body := range settingsSourceFiles(t) {
		for _, variant := range []string{"確認が必要", "再確認", "Recheck"} {
			if strings.Contains(body, variant) {
				t.Errorf("%s still uses the variant %q", name, variant)
			}
		}
	}
	if got := tr("ja", "ia.danger"); got != "危険な操作" {
		t.Fatalf("ja catalog label for the danger zone = %q, want 危険な操作", got)
	}
	if got := tr("en", "ia.danger"); got != "Danger Zone" {
		t.Fatalf("en catalog label for the danger zone = %q", got)
	}
}

// The audit log shows the local date and time without the IANA zone name.
func TestAuditLogTimeHasNoZoneSuffix(t *testing.T) {
	db := newIAViewDB(t)
	model.WriteAuditLog(db, model.AuditLog{TaskID: "t1", ProjectID: "p1", ProjectName: "Audit Production", Success: true, ActorKind: model.AuditActorSystem, ActorName: "test"})
	w := httptest.NewRecorder()
	renderIAAudit(w, httptest.NewRequest("GET", "/bot/admin/audit?lang=en", nil), db)
	body := w.Body.String()
	if !strings.Contains(body, `class="audit-time"`) {
		t.Fatalf("audit time element missing: %s", body)
	}
	for _, forbidden := range []string{"resolvedOptions", `+" "+zone`, "Asia/Tokyo"} {
		if strings.Contains(body, forbidden) {
			t.Fatalf("audit time script still adds the zone name (%q)", forbidden)
		}
	}
}

// On the system status page, a health row's action button sits on the same
// line as its status badge (the rail is a row, not a column), and the lower
// sections share the upper sections' flat divider pattern.
func TestSystemStatusRailAndLowerSectionsShareUpperPattern(t *testing.T) {
	railStart := strings.Index(adminThemeCSS, ".system-status-sections .pipeline-health-rail{grid-area:rail;")
	if railStart < 0 {
		t.Fatal("pipeline health rail rule missing")
	}
	railRule := adminThemeCSS[railStart:]
	if end := strings.Index(railRule, "}"); end >= 0 {
		railRule = railRule[:end]
	}
	if !strings.Contains(railRule, "flex-direction:row") || !strings.Contains(railRule, "align-items:center") || strings.Contains(railRule, "flex-direction:column") {
		t.Fatalf("health action must share the status badge's line: %s", railRule)
	}
	for _, want := range []string{
		".system-status-sections>.section-stack>.admin-exceptions{border:0;",
		".system-status-sections>.section-stack>.liveness>.page-heading",
		".system-status-sections>.section-stack>.production-visibility>.data-table",
		".system-status-sections .handoff-attention ul li{padding:10px 0;border-bottom:1px solid var(--line)}",
		".audit-filter{display:flex;",
	} {
		if !strings.Contains(adminThemeCSS, want) {
			t.Fatalf("system status lower-section pattern missing %q", want)
		}
	}
}

// C13: a Discord read that failed outright (nothing cached) also keeps the
// notification badge off Healthy.
func TestNotificationBadgeReflectsDiscordReadFailure(t *testing.T) {
	db := newIAViewDB(t)
	project := model.Project{KitsuProjectID: "badge-cold-failure", Name: "Badge Cold", DiscordGuildID: "123456789012345678", DiscordCategoryID: "123456789012345679"}
	if err := db.Create(&project).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { invalidateGuildDirectory(project.DiscordGuildID) })
	guildMemberListCache.mu.Lock()
	guildMemberListCache.entries[project.DiscordGuildID] = &guildDirectoryCacheEntry{lastErr: errors.New("synthetic discord failure")}
	guildMemberListCache.mu.Unlock()
	body := renderSelectedProductionNotifications(db, httptest.NewRequest("GET", "/bot/admin/projects?project="+project.KitsuProjectID+"&tab=notifications&lang=en", nil), project, "en", "ok", "Healthy", "", "synthetic-discord-token")
	if strings.Contains(body, ">Healthy<") || !strings.Contains(body, "Needs review") {
		t.Fatalf("badge reports Healthy although the Discord read failed: %s", body)
	}
}

// After the create button, and after the connection's automatic creation, the
// forum page shows the result and the current state: which forums and tags exist
// and what failed.
func TestForumResultPanelShowsCreatedStateAndFailures(t *testing.T) {
	stubForumLookups(t, nil)
	db := newForumPageDB(t)
	if w := forumPost(t, db, completeForumForm()); w.Code != http.StatusBadRequest && w.Code != http.StatusSeeOther {
		t.Fatalf("save status = %d: %s", w.Code, w.Body.String())
	}
	render := func(query string) string {
		w := httptest.NewRecorder()
		forumHandler(db)(w, httptest.NewRequest(http.MethodGet, "/bot/admin/forum?project=p1&lang=en"+query, nil))
		return w.Body.String()
	}

	if body := render(""); strings.Contains(body, `id="forum-result"`) {
		t.Fatal("the result panel should not appear on an ordinary visit")
	}
	body := render("&msg=forums_created")
	panel := body[strings.Index(body, `id="forum-result"`):]
	panel = panel[:strings.Index(panel, "</section>")]
	for _, want := range []string{"Creation result and current state", "Result: created", "#animation", "#compositing", "WFA", "RETAKE", "DONE", "WIP", "Task Types with a forum: 2, not created: 0"} {
		if !strings.Contains(panel, want) {
			t.Fatalf("result panel missing %q: %s", want, panel)
		}
	}
	if strings.Contains(panel, "Not created") || strings.Contains(panel, `>No<`) {
		t.Fatalf("every forum and tag exists, but the panel reports a gap: %s", panel)
	}

	// An automatic-creation failure left a mark: the page shows what failed and
	// that the Task Types still have no forum.
	empty := newForumPageDB(t)
	model.SetSetting(empty, forumAutoCreateCheckKey("p1"), "フォーラム「Animation」を作成できませんでした: missing permission")
	w := httptest.NewRecorder()
	forumHandler(empty)(w, httptest.NewRequest(http.MethodGet, "/bot/admin/forum?project=p1&lang=en", nil))
	failed := w.Body.String()
	panel = failed[strings.Index(failed, `id="forum-result"`):]
	panel = panel[:strings.Index(panel, "</section>")]
	for _, want := range []string{"Result: failed", "What failed", "missing permission", "Task Types with a forum: 0, not created: 2"} {
		if !strings.Contains(panel, want) {
			t.Fatalf("failure panel missing %q: %s", want, panel)
		}
	}
	if strings.Contains(panel, "<table") {
		t.Fatalf("tag table must not render when no forums exist yet: %s", panel)
	}
}

// A creation that stopped halfway shows the forums it did make next to the
// error, so the operator sees the real state.
func TestForumResultPanelAfterPartialCreateFailure(t *testing.T) {
	stubForumLookups(t, nil)
	settings := model.ProductionForumSettings{Config: model.ProductionForumConfig{ProductionID: "p1", GuildID: "g1"}, Routes: []model.ProductionForumRoute{{ProductionID: "p1", TaskTypeID: "tt-anim", TaskTypeName: "Animation", ForumChannelID: "f-anim", ForumChannelName: "animation"}}}
	for _, role := range forumRoleOptions[:2] {
		settings.Tags = append(settings.Tags, model.ProductionForumTag{ProductionID: "p1", ForumChannelID: "f-anim", Role: role, TagID: "tag-" + role})
	}
	taskTypes := []kitsu.TaskType{{ID: "tt-anim", Name: "Animation"}, {ID: "tt-comp", Name: "Compositing"}}
	panel := renderForumResultPanel("en", settings, taskTypes, nil, "Could not create forum \"Compositing\"", false, nil)
	for _, want := range []string{"Result: failed", "Could not create forum", "#animation", "Not created", "Task Types with a forum: 1, not created: 1"} {
		if !strings.Contains(panel, want) {
			t.Fatalf("partial-failure panel missing %q: %s", want, panel)
		}
	}
	if strings.Count(panel, `status-pill success">Yes`) != 2 || strings.Count(panel, `status-pill warning">No<`) != 0 || strings.Count(panel, `<td></td>`) != 6 {
		t.Fatalf("tag states are wrong for a forum with two of four tags: %s", panel)
	}
}

// A successful create names only the forums that press created and keeps the
// Production's existing forums folded away, so the result answers "what did the
// button just do" instead of repeating the whole forum state.
func TestForumResultPanelNamesOnlyTheForumsThePressCreated(t *testing.T) {
	settings := model.ProductionForumSettings{Config: model.ProductionForumConfig{ProductionID: "p1", GuildID: "g1"}}
	for _, forum := range [][3]string{{"tt-anim", "Animation", "f-anim"}, {"tt-comp", "Compositing", "f-comp"}, {"tt-sim", "Simulation", "f-sim"}, {"tt-rec", "Recording", "f-rec"}} {
		settings.Routes = append(settings.Routes, model.ProductionForumRoute{ProductionID: "p1", TaskTypeID: forum[0], TaskTypeName: forum[1], ForumChannelID: forum[2], ForumChannelName: strings.ToLower(forum[1])})
		for _, role := range forumRoleOptions {
			settings.Tags = append(settings.Tags, model.ProductionForumTag{ProductionID: "p1", ForumChannelID: forum[2], Role: role, TagID: forum[2] + "-" + role})
		}
	}
	taskTypes := []kitsu.TaskType{{ID: "tt-anim", Name: "Animation"}, {ID: "tt-comp", Name: "Compositing"}, {ID: "tt-sim", Name: "Simulation"}, {ID: "tt-rec", Name: "Recording"}, {ID: "tt-sfx", Name: "SFX"}}
	panel := renderForumResultPanel("en", settings, taskTypes, nil, "", true, parseCreatedTaskTypes("tt-sim,tt-rec"))

	newly := panel[strings.Index(panel, `class="forum-result-created"`):]
	newly = newly[:strings.Index(newly, "</ul>")]
	if !strings.Contains(panel, "Forums created now: 2") || !strings.Contains(newly, "#simulation") || !strings.Contains(newly, "#recording") {
		t.Fatalf("the forums this press created are not the main display: %s", panel)
	}
	if strings.Contains(newly, "#animation") || strings.Contains(newly, "#compositing") {
		t.Fatalf("forums that already existed are listed as new: %s", newly)
	}
	folded := panel[strings.Index(panel, "<details"):]
	folded = folded[:strings.Index(folded, "</details>")]
	if !strings.Contains(folded, "Existing forums: 2") || !strings.Contains(folded, "#animation") || !strings.Contains(folded, "#compositing") {
		t.Fatalf("existing forums are not kept behind the disclosure: %s", folded)
	}
	if strings.Contains(panel[:strings.Index(panel, "<details")], "#animation") {
		t.Fatalf("an existing forum is listed outside the disclosure: %s", panel)
	}
	if !strings.Contains(panel, "Task Types with a forum: 4, not created: 1") {
		t.Fatalf("the created and remaining counts are missing: %s", panel)
	}
}

// A press that found every forum already in place still reports success without
// pretending it created something.
func TestForumResultPanelSaysWhenNothingWasNewlyCreated(t *testing.T) {
	settings := model.ProductionForumSettings{Config: model.ProductionForumConfig{ProductionID: "p1", GuildID: "g1"}}
	settings.Routes = []model.ProductionForumRoute{{ProductionID: "p1", TaskTypeID: "tt-anim", TaskTypeName: "Animation", ForumChannelID: "f-anim", ForumChannelName: "animation"}}
	settings.Tags = append(settings.Tags, model.ProductionForumTag{ProductionID: "p1", ForumChannelID: "f-anim", Role: model.ForumRoleWFA, TagID: "t1"})
	taskTypes := []kitsu.TaskType{{ID: "tt-anim", Name: "Animation"}, {ID: "tt-comp", Name: "Compositing"}}
	panel := renderForumResultPanel("en", settings, taskTypes, nil, "", true, parseCreatedTaskTypes(""))
	if !strings.Contains(panel, "No forum was newly created") {
		t.Fatalf("a press that created nothing must say so: %s", panel)
	}
	if strings.Contains(panel, `class="forum-result-created"`) {
		t.Fatalf("an empty created list must not render: %s", panel)
	}
	if !strings.Contains(panel, "Task Types with a forum: 1, not created: 1") {
		t.Fatalf("the counts are missing: %s", panel)
	}
}

// newlyRoutedTaskTypes names only the Task Types a press gave a forum to, and
// the query it writes round-trips through parseCreatedTaskTypes.
func TestNewlyRoutedTaskTypesAndCreatedQuery(t *testing.T) {
	routes := []model.ProductionForumRoute{
		{TaskTypeID: "tt-anim", ForumChannelID: "f-anim"},
		{TaskTypeID: "tt-sim", ForumChannelID: "f-sim"},
		{TaskTypeID: "tt-sfx"},
	}
	if got := strings.Join(newlyRoutedTaskTypes(routes, map[string]string{"tt-anim": "f-anim"}), ","); got != "tt-sim" {
		t.Fatalf("newly routed = %q, want tt-sim", got)
	}
	if got := createdQuery(nil); got != "" {
		t.Fatalf("empty created list must not write a query, got %q", got)
	}
	query := createdQuery([]string{"tt-sim", "tt-sfx"})
	if !strings.HasPrefix(query, "&created=") {
		t.Fatalf("created query = %q", query)
	}
	values, err := url.ParseQuery(strings.TrimPrefix(query, "&"))
	if err != nil {
		t.Fatalf("created query does not parse: %v", err)
	}
	if ids := parseCreatedTaskTypes(values.Get("created")); len(ids) != 2 {
		t.Fatalf("parsed created IDs = %v", ids)
	} else if _, ok := ids["tt-sfx"]; !ok {
		t.Fatalf("parsed created IDs lost tt-sfx: %v", ids)
	}
}

// The page a create press returns to names the new forums first and reports the
// forum list it could not re-read as a small transient status below the result,
// never mixed into the success itself.
func TestForumCreateRedirectNamesNewForumsAndKeepsListWarningApart(t *testing.T) {
	stubForumLookups(t, nil)
	stubForumTaskTypeList(t, savedTaskTypesPlus("tt-sim", "Simulation")...)
	db := newForumPageDB(t)
	if w := forumPost(t, db, completeForumForm()); w.Code != http.StatusSeeOther {
		t.Fatalf("seed save status = %d: %s", w.Code, w.Body.String())
	}
	var createdForums []string
	stubForumCreate(t, &createdForums)

	form := url.Values{"project": {"p1"}, "guild_id": {"g1"}, "action": {"create_forums"}}
	form["tt_id"] = []string{"tt-anim", "tt-comp", "tt-sim"}
	form["tt_create"] = []string{"tt-sim"}
	form["tt_name"] = []string{"Animation", "Compositing", "Simulation"}
	form["tt_forum"] = []string{"f-anim", "f-comp", ""}
	w := forumPost(t, db, form)
	if w.Code != http.StatusSeeOther {
		t.Fatalf("create status = %d: %s", w.Code, w.Body.String())
	}
	location := w.Header().Get("Location")
	if !strings.Contains(location, "msg=forums_created") || !strings.Contains(location, "created=tt-sim") {
		t.Fatalf("redirect = %q, want the created Task Type carried to the page", location)
	}

	page := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, location, nil)
	forumHandler(db)(page, req)
	if page.Code != http.StatusOK {
		t.Fatalf("result page status = %d", page.Code)
	}
	body := page.Body.String()
	panelStart := strings.Index(body, `id="forum-result"`)
	if panelStart < 0 {
		t.Fatalf("the result panel is missing: %s", body)
	}
	panel := body[panelStart:]
	panel = panel[:strings.Index(panel, "</section>")]
	newly := panel[strings.Index(panel, `class="forum-result-created"`):]
	newly = newly[:strings.Index(newly, "</ul>")]
	if !strings.Contains(newly, "#Simulation") && !strings.Contains(newly, "#simulation") {
		t.Fatalf("the created forum is not the main display: %s", panel)
	}
	if strings.Contains(newly, "animation") {
		t.Fatalf("a forum that already existed is shown as created: %s", newly)
	}
	if strings.Contains(panel, "forum-list-status") {
		t.Fatalf("the forum list status is mixed into the result panel: %s", panel)
	}
	listStart := strings.Index(body, `class="field-help forum-list-status"`)
	if listStart < 0 {
		t.Fatalf("the page must still say that the forum list could not be read: %s", body)
	}
	if listStart < panelStart {
		t.Fatalf("the forum list status sits above the create result: %s", body)
	}
	if !strings.Contains(body, "This is often a temporary failure") {
		t.Fatalf("the forum list status does not say the failure is transient: %s", body)
	}
}

// Without a Bot token or server ID the unreadable forum list is a configuration
// problem, not a transient one, so the page keeps the setup wording.
func TestForumListStatusKeepsSetupWordingWithoutDiscordConfiguration(t *testing.T) {
	stubForumLookups(t, nil)
	db := newForumPageDB(t)
	handler := ForumSettingsHandler(db, func() (string, string) { return "", "" })
	req := httptest.NewRequest(http.MethodGet, "/bot/admin/forum?project=p1&lang=en", nil)
	w := httptest.NewRecorder()
	handler(w, req)
	body := w.Body.String()
	if !strings.Contains(body, "Could not read the Discord forum list") {
		t.Fatalf("the setup wording is missing: %s", body)
	}
	if strings.Contains(body, "This is often a temporary failure") {
		t.Fatalf("a missing configuration is reported as a transient failure: %s", body)
	}
}
