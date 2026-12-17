package setup

import (
	"app/src/api/kitsu"
	"app/src/forum"
	"app/src/model"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"
)

var discordIDRegexp = regexp.MustCompile(`^[0-9]{17,19}$`)

func writeAdminMutationAudit(db *gorm.DB, r *http.Request, action, projectID, projectName, guildID, entityName string, success bool, errMsg string) {
	actorKind := model.AuditActorUnknown
	actorName := ""
	if email, _, _, ok := CurrentSessionKitsuAuth(r); ok && strings.TrimSpace(email) != "" {
		actorKind = model.AuditActorHuman
		actorName = strings.TrimSpace(email)
	}
	model.WriteAuditLog(db, model.AuditLog{
		TaskID:       "admin:" + action,
		ProjectID:    strings.TrimSpace(projectID),
		ProjectName:  strings.TrimSpace(projectName),
		GuildID:      strings.TrimSpace(guildID),
		EntityName:   strings.TrimSpace(entityName),
		NewStatus:    action,
		Success:      success,
		ErrorMessage: errMsg,
		ActorKind:    actorKind,
		ActorID:      actorName,
		ActorName:    actorName,
	})
}

func AdminIndexWithRuntime(db *gorm.DB, runtimeHealthy func() bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		lang := currentLang(r)
		if r.URL.Query().Get("legacy") != "1" {
			renderIADashboardWithRuntime(w, r, db, runtimeHealthy)
			return
		}

		snap := Stats.Snapshot()
		unhealthy := Stats.WebhookHealthList()
		pollErr := Stats.LastPollError()

		fmtAgo := func(ts time.Time) string {
			if ts.IsZero() {
				return tr(lang, "health.never")
			}
			ago := time.Since(ts).Round(time.Second)
			return ago.String() + " " + tr(lang, "health.ago")
		}

		// ---- System status bar ----
		pollingActive := !snap.LastPollTime.IsZero()
		hasBrokenWebhook := len(unhealthy) > 0
		hasPollErr := pollErr != ""
		hasIssues := hasBrokenWebhook || hasPollErr || !pollingActive
		isHealthy := pollingActive && !hasBrokenWebhook && !hasPollErr

		statusPill := `<span class="status-pill ok">` + esc(tr(lang, "common.healthy")) + `</span>`
		if !isHealthy {
			statusPill = `<span class="status-pill bad">✗ ` + esc(tr(lang, "dashboard.issues_detected")) + `</span>`
		}

		lastSyncText := tr(lang, "dashboard.no_sync_yet")
		if !snap.LastPollTime.IsZero() {
			lastSyncText = tr(lang, "dashboard.last_sync") + fmtAgo(snap.LastPollTime)
		}

		statusBar := fmt.Sprintf(`
<div class="section-card glass">
  <div style="display:flex;align-items:center;gap:16px;flex-wrap:wrap">
    %s
    <span style="color:var(--muted);font-size:.95rem;flex:1">%s</span>
    <a class="btn-ghost" href="%s" style="font-size:.85rem">%s</a>
  </div>
</div>`,
			statusPill,
			esc(lastSyncText),
			withLang("/bot/admin", r),
			esc(tr(lang, "dashboard.refresh")),
		)

		// ---- Poller status card ----
		pollerIcon := "\U0001F7E2"
		pollerLabel := tr(lang, "dashboard.running")
		if !pollingActive {
			pollerIcon = "\U0001F534"
			pollerLabel = tr(lang, "dashboard.no_polls_yet")
		}

		var pollerDetails strings.Builder
		pollerDetails.WriteString(fmt.Sprintf(`<div class="metric-grid">
  <div class="metric-card"><div class="metric-label">%s</div><div class="metric-value">%s %s</div></div>
  <div class="metric-card"><div class="metric-label">%s</div><div class="metric-value">%s</div></div>
  <div class="metric-card"><div class="metric-label">%s</div><div class="metric-value">%d</div></div>
  <div class="metric-card"><div class="metric-label">%s</div><div class="metric-value">%d</div></div>
</div>`,
			esc(tr(lang, "production_routing.status")), pollerIcon, esc(pollerLabel),
			esc(tr(lang, "dashboard.last_poll")), esc(fmtAgo(snap.LastPollTime)),
			esc(tr(lang, "dashboard.last_task_count")), snap.LastPollTaskCount,
			esc(tr(lang, "dashboard.total_polls")), snap.PollCount,
		))
		if hasPollErr {
			pollerDetails.WriteString(fmt.Sprintf(
				`<div class="status-pill bad" style="margin-top:10px;font-size:.82rem;display:inline-flex;max-width:100%%;white-space:normal;align-items:flex-start">⚠ %s</div>`,
				esc(pollErr),
			))
		}

		pollerCard := fmt.Sprintf(`
<div class="section-card glass">
  <div class="page-heading" style="margin-bottom:14px">
    <h3 style="margin:0">%s</h3>
    <a class="btn-ghost" href="%s" style="font-size:.82rem">%s</a>
  </div>
  %s
</div>`,
			esc(tr(lang, "dashboard.poller")),
			withLang("/bot/admin/health", r),
			esc(tr(lang, "dashboard.details")),
			pollerDetails.String(),
		)

		// ---- Active productions ----
		projects := model.ListProjects(db)
		allWebhooks := model.ListAllProjectWebhooks(db)

		// Forum Productions are counted from their forum routes; webhook rows
		// only describe Productions without forum settings.
		forumSettings := make(map[string]model.ProductionForumSettings)
		for _, proj := range projects {
			settings, ok, err := model.LoadProductionForumSettings(db, proj.KitsuProjectID)
			if err != nil {
				slog.Warn("dashboard forum settings could not be read", "production_id", proj.KitsuProjectID, "err", err)
				continue
			}
			if ok {
				forumSettings[proj.KitsuProjectID] = settings
			}
		}

		type projectStats struct {
			channelCount int
			webhookCount int
		}
		pStats := make(map[string]projectStats)
		for _, wh := range allWebhooks {
			if _, isForum := forumSettings[wh.KitsuProjectID]; isForum {
				continue
			}
			ps := pStats[wh.KitsuProjectID]
			if wh.DiscordChannelID != "" {
				ps.channelCount++
			}
			if wh.TaskType != "" {
				ps.webhookCount++
			}
			pStats[wh.KitsuProjectID] = ps
		}
		for productionID, settings := range forumSettings {
			pStats[productionID] = projectStats{channelCount: len(forumRouteChannels(settings)), webhookCount: len(settings.Routes)}
		}

		projectCount := len(projects)
		allTaskTypes := kitsu.GetTaskTypes().Each
		projectsWithUnassigned := 0
		for _, proj := range projects {
			if settings, isForum := forumSettings[proj.KitsuProjectID]; isForum {
				routed := make(map[string]bool, len(settings.Routes))
				for _, route := range settings.Routes {
					routed[route.TaskTypeID] = true
				}
				for _, taskType := range allTaskTypes {
					if !routed[taskType.ID] {
						projectsWithUnassigned++
						break
					}
				}
				continue
			}
			assigned := map[string]bool{}
			for _, wh := range allWebhooks {
				if wh.KitsuProjectID == proj.KitsuProjectID && strings.TrimSpace(wh.TaskType) != "" {
					assigned[wh.TaskType] = true
				}
			}
			if len(assigned) < len(allTaskTypes) {
				projectsWithUnassigned++
			}
		}

		statusChip := func(class, text string) string {
			return `<span class="status-pill ` + class + `">` + esc(text) + `</span>`
		}
		tileStatus := func(items ...string) string {
			var out strings.Builder
			out.WriteString(`<div class="tile-sub" style="display:flex;flex-wrap:wrap;gap:8px">`)
			for _, item := range items {
				if strings.TrimSpace(item) == "" {
					continue
				}
				out.WriteString(item)
			}
			out.WriteString(`</div>`)
			return out.String()
		}

		var projectsCard string
		if projectCount == 0 {
			projectsCard = fmt.Sprintf(`
<div class="section-card glass">
  <h3>%s</h3>
  %s
  <p class="hint" style="margin-top:12px">%s</p>
</div>`,
				esc(tr(lang, "dashboard.active_productions")),
				emptyState("\U0001F3AC", tr(lang, "dashboard.no_productions_configured"), tr(lang, "dashboard.use_new_connection_setup_to_configure")),
				esc(tr(lang, "dashboard.open_new_connection_setup_from_the")),
			)
		} else {
			var projectRows strings.Builder
			for _, proj := range projects {
				ps := pStats[proj.KitsuProjectID]
				projectRows.WriteString(fmt.Sprintf(`
<tr>
  <td><strong>%s</strong></td>
  <td>%s</td>
  <td style="text-align:center">%d</td>
  <td style="text-align:center">%d</td>
  <td><a class="btn-ghost" href="%s" style="font-size:.8rem">%s</a></td>
</tr>`,
					esc(proj.Name),
					esc(strings.ToUpper(proj.ProjectType)),
					ps.channelCount,
					ps.webhookCount,
					withLang("/bot/admin/projects?project="+url.QueryEscape(proj.KitsuProjectID), r),
					esc(tr(lang, "dashboard.manage")),
				))
			}
			projectsCard = fmt.Sprintf(`
<div class="section-card glass">
  <div class="page-heading" style="margin-bottom:14px">
    <h3 style="margin:0">%s</h3>
    <a class="btn-ghost" href="%s" style="font-size:.82rem">%s</a>
  </div>
  <div class="table-wrap">
    <table>
      <thead><tr>
        <th>%s</th><th>%s</th>
        <th style="text-align:center">%s</th>
        <th style="text-align:center">%s</th>
        <th></th>
      </tr></thead>
      <tbody>%s</tbody>
    </table>
  </div>
</div>`,
				esc(tr(lang, "dashboard.active_productions")),
				withLang("/bot/admin/projects", r),
				esc(tr(lang, "dashboard.open_connected_productions")),
				esc(tr(lang, "dashboard.text")),
				esc(tr(lang, "dashboard.template")),
				esc(tr(lang, "dashboard.channels")),
				esc(tr(lang, "dashboard.webhooks")),
				projectRows.String(),
			)
		}

		// ---- Warnings ----
		var warningsCard string
		if hasBrokenWebhook || hasPollErr {
			var warns strings.Builder
			warns.WriteString(`<div class="section-card glass" style="border-color:rgba(255,106,80,.35)">`)
			warns.WriteString(`<h3 style="color:var(--danger)">⚠ ` + esc(tr(lang, "dashboard.warnings")) + `</h3>`)
			warns.WriteString(`<div class="section-stack" style="gap:8px">`)
			if hasPollErr {
				warns.WriteString(fmt.Sprintf(
					`<div class="status-badge badge-err">%s: %s \u2014 <a href="%s" style="color:inherit">%s</a></div>`,
					esc(tr(lang, "dashboard.poller_error")),
					esc(pollErr),
					withLang("/bot/admin/health", r),
					esc(tr(lang, "wizard.details")),
				))
			}
			for _, entry := range unhealthy {
				label := tr(lang, "dashboard.webhook_failing")
				shown := entry.URL
				if len(shown) > 40 {
					shown = shown[:40] + "\u2026"
				}
				if productionID, ok := strings.CutPrefix(entry.URL, forum.HealthKeyPrefix); ok {
					label = tr(lang, "dashboard.forum_delivery_failing")
					shown = productionID
					if p := model.FindProjectByKitsuID(db, productionID); p != nil {
						shown = p.Name
					}
				}
				warns.WriteString(fmt.Sprintf(
					`<div class="status-badge badge-err">%s <code>%s</code> \u2014 %s %d \u2014 <a href="%s" style="color:inherit">%s</a></div>`,
					esc(label),
					esc(shown),
					esc(tr(lang, "dashboard.failures")),
					entry.FailureCount,
					withLang("/bot/admin/health", r),
					esc(tr(lang, "wizard.details")),
				))
			}
			warns.WriteString(`</div></div>`)
			warningsCard = warns.String()
		}

		// ---- Quick navigation ----
		var connectedStatus string
		switch {
		case projectCount == 0:
			connectedStatus = tileStatus(
				statusChip("bad", tr(lang, "dashboard.connected_0")),
				statusChip("warn", tr(lang, "dashboard.unset")),
			)
		case projectsWithUnassigned > 0:
			connectedStatus = tileStatus(
				statusChip("ok", trf(lang, "dashboard.connected", projectCount)),
				statusChip("warn", trf(lang, "dashboard.unassigned", projectsWithUnassigned)),
			)
		default:
			connectedStatus = tileStatus(
				statusChip("ok", trf(lang, "dashboard.connected", projectCount)),
				statusChip("ok", tr(lang, "dashboard.assigned")),
			)
		}

		projectsWithUserAssignments := 0
		projectsWithReviewerAssignments := 0
		for _, project := range projects {
			projectUserAssignments := len(model.ListProjectUserMaps(db, project.ID))
			projectReviewerAssignments := len(model.ListProjectCheckerMaps(db, project.ID))
			if projectUserAssignments > 0 {
				projectsWithUserAssignments++
			}
			if projectReviewerAssignments > 0 {
				projectsWithReviewerAssignments++
			}
		}
		usersStatus := tileStatus(
			statusChip(map[bool]string{true: "ok", false: "bad"}[projectsWithUserAssignments > 0], trf(lang, "dashboard.assigned_productions", projectsWithUserAssignments, projectCount)),
		)
		if projectCount == 0 {
			usersStatus = tileStatus(
				statusChip("bad", tr(lang, "dashboard.no_target")),
				statusChip("warn", tr(lang, "dashboard.unset")),
			)
		} else if projectsWithReviewerAssignments == 0 {
			usersStatus = tileStatus(
				statusChip(map[bool]string{true: "ok", false: "bad"}[projectsWithUserAssignments > 0], trf(lang, "dashboard.assigned_productions", projectsWithUserAssignments, projectCount)),
				statusChip("warn", trf(lang, "dashboard.reviewer_productions", projectsWithReviewerAssignments, projectCount)),
			)
		} else {
			usersStatus = tileStatus(
				statusChip(map[bool]string{true: "ok", false: "bad"}[projectsWithUserAssignments > 0], trf(lang, "dashboard.assigned_productions", projectsWithUserAssignments, projectCount)),
				statusChip("ok", trf(lang, "dashboard.reviewer_productions", projectsWithReviewerAssignments, projectCount)),
			)
		}

		effectiveHost := effectiveRuntimeKitsuEndpoint(db)
		sharedReadiness := sharedBotRuntimeReadiness(db, effectiveHost, storedRuntimeDiscordBotToken(db))
		botTokenConfigured := sharedReadiness.DiscordConfigured
		runtimeConfigured := sharedReadiness.KitsuConfigured
		botStatus := tileStatus(
			statusChip(map[bool]string{true: "ok", false: "bad"}[botTokenConfigured], t(lang, map[bool]string{true: "Bot設定済み", false: "Bot未設定"}[botTokenConfigured], map[bool]string{true: "Bot set", false: "Bot unset"}[botTokenConfigured])),
			statusChip(map[bool]string{true: "ok", false: "bad"}[runtimeConfigured], t(lang, map[bool]string{true: "Runtime設定済み", false: "Runtime未設定"}[runtimeConfigured], map[bool]string{true: "Runtime set", false: "Runtime unset"}[runtimeConfigured])),
		)

		systemStatus := tileStatus(
			statusChip(map[bool]string{true: "ok", false: "bad"}[pollingActive], t(lang, map[bool]string{true: "稼働中", false: "未ポーリング"}[pollingActive], map[bool]string{true: "Running", false: "No polls"}[pollingActive])),
		)
		switch {
		case hasBrokenWebhook:
			systemStatus = tileStatus(
				statusChip(map[bool]string{true: "ok", false: "bad"}[pollingActive], t(lang, map[bool]string{true: "稼働中", false: "未ポーリング"}[pollingActive], map[bool]string{true: "Running", false: "No polls"}[pollingActive])),
				statusChip("warn", trf(lang, "dashboard.warnings_2", len(unhealthy))),
			)
		case hasPollErr:
			systemStatus = tileStatus(
				statusChip("warn", tr(lang, "dashboard.warning")),
				statusChip("bad", tr(lang, "dashboard.poller_issue")),
			)
		case isHealthy:
			systemStatus = tileStatus(
				statusChip("ok", tr(lang, "dashboard.running")),
				statusChip("ok", tr(lang, "common.healthy")),
			)
		}

		auditCount := len(model.ListAuditLogs(db, 1))
		auditStatus := tileStatus(
			statusChip(map[bool]string{true: "ok", false: "bad"}[auditCount > 0], t(lang, map[bool]string{true: "履歴あり", false: "未記録"}[auditCount > 0], map[bool]string{true: "History present", false: "No history"}[auditCount > 0])),
		)

		type navLink struct {
			icon, href, titleJA, titleEN, statusHTML string
		}
		links := []navLink{
			{"\U0001F5C2", "/bot/admin/projects", "\u9023\u643a\u6e08\u307f\u30d7\u30ed\u30c0\u30af\u30b7\u30e7\u30f3\u7ba1\u7406", "Connected Productions", connectedStatus},
			{"\U0001F464", "/bot/admin/users", "\u30e6\u30fc\u30b6\u30fc\u5272\u308a\u5f53\u3066", "Users", usersStatus},
			{"\U0001F916", "/bot/admin/bot", "Bot\u8a2d\u5b9a", "Bot Settings", botStatus},
			{"\u2764", "/bot/admin/health", "\u30b7\u30b9\u30c6\u30e0\u72b6\u614b", "System Status", systemStatus},
			{"\U0001F9FE", "/bot/admin/audit", "\u76e3\u67fb\u30ed\u30b0", "Audit Log", auditStatus},
		}
		var navGrid strings.Builder
		navGrid.WriteString(`<div class="dashboard-grid">`)
		for _, lnk := range links {
			navGrid.WriteString(fmt.Sprintf(
				`<a class="tile glass" href="%s"><div class="tile-icon">%s</div><div class="tile-title">%s</div>%s</a>`,
				withLang(lnk.href, r), lnk.icon, t(lang, lnk.titleJA, lnk.titleEN), lnk.statusHTML,
			))
		}
		navGrid.WriteString(`</div>`)

		nextTitle := tr(lang, "dashboard.new_setup")
		nextCardTitle := tr(lang, "dashboard.open_new_connection_setup")
		nextCardBody := tr(lang, "dashboard.add_new_production_connections_from_new")
		nextPrimaryHref := withLang("/bot/setup", r)
		nextPrimaryLabel := tr(lang, "dashboard.open_new_connection_setup")
		nextBadge := `<span class="status-pill bad">` + esc(tr(lang, "dashboard.priority")) + `</span>`
		nextProjectList := ""
		if !hasIssues && projectCount == 0 {
			nextCardBody = tr(lang, "dashboard.start_the_first_production_connection_in")
			nextBadge = `<span class="status-pill warn">` + esc(tr(lang, "dashboard.setup")) + `</span>`
		} else if !hasIssues && projectCount > 0 {
			nextCardBody = tr(lang, "dashboard.add_new_production_connections_from_new_2")
			nextBadge = `<span class="status-pill ok">` + esc(tr(lang, "wizard.plan_ready")) + `</span>`
			var projectNameTags strings.Builder
			for _, proj := range projects {
				projectNameTags.WriteString(`<span class="tag">` + esc(proj.Name) + `</span>`)
			}
			nextProjectList = `<div style="display:flex;gap:8px;flex-wrap:wrap;margin-top:12px"><span class="hint" style="width:100%">` + esc(tr(lang, "dashboard.connected_productions")) + `</span>` + projectNameTags.String() + `</div>`
		}
		nextActionCard := fmt.Sprintf(`
<div class="section-card glass" style="border-color:rgba(255,141,72,.35);box-shadow:0 0 0 1px rgba(255,141,72,.14) inset">
  <div class="page-heading" style="margin-bottom:12px">
    <div>
      <h3 style="margin:0">%s</h3>
      <p class="hint" style="margin:6px 0 0">%s</p>
    </div>
    %s
  </div>
  %s
  <div class="button-row" style="margin-top:14px">
    <a class="btn" href="%s">%s</a>
  </div>
</div>`,
			esc(nextCardTitle),
			esc(nextCardBody),
			nextBadge,
			nextProjectList,
			nextPrimaryHref,
			esc(nextPrimaryLabel),
		)

		body := `<div class="section-stack">` +
			`<div><div class="eyebrow">NOW</div><h2 style="margin:6px 0 0">` + esc(tr(lang, "ia.overview")) + `</h2></div>` +
			statusBar + pollerCard + warningsCard + projectsCard +
			`<div><div class="eyebrow">NEXT</div><h2 style="margin:6px 0 0">` + esc(nextTitle) + `</h2></div>` +
			nextActionCard +
			`<div><div class="eyebrow">LATER</div><h2 style="margin:6px 0 0">` + esc(tr(lang, "dashboard.advanced_settings")) + `</h2></div>` +
			navGrid.String() +
			`</div>`

		fmt.Fprint(w, adminPage(lang, tr(lang, "ia.dashboard"), r, body))
	}
}

func AdminProjectsHandler(db *gorm.DB, fallbackGuildID, botToken string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		lang := currentLang(r)
		fallbackGuildID = strings.TrimSpace(fallbackGuildID)
		if r.Method == http.MethodPost && model.IsValidationOnlyProject(db, strings.TrimSpace(r.FormValue("project_id"))) {
			http.Error(w, "validation-only Production is read-only", http.StatusForbidden)
			return
		}
		if handleCurrentProductionUserMutation(w, r, db, botToken) {
			return
		}
		if handleProductionNotificationApply(w, r, lang, db, botToken) {
			return
		}
		if r.Method == http.MethodPost {
			if hasValidationOnlyProject(db) {
				http.Error(w, "validation-only profile is read-only", http.StatusForbidden)
				return
			}
			action := strings.TrimSpace(r.FormValue("action"))
			projectID := strings.TrimSpace(r.FormValue("project_id"))
			if action == "save_team_links" {
				safeLocalRedirect(w, r, saveTeamUserLinks(db, r, botToken), "/bot/admin/projects")
				return
			}
			if action == "hide_team_person" || action == "unhide_team_person" {
				if action == "hide_team_person" {
					if personID := strings.TrimSpace(r.FormValue("team_hide_kitsu_id")); personID != "" {
						_ = model.AddHiddenTeamPersonID(db, personID)
					}
				} else {
					if personID := strings.TrimSpace(r.FormValue("team_unhide_kitsu_id")); personID != "" {
						_ = model.RemoveHiddenTeamPersonID(db, personID)
					}
				}
				teamRedirectURL := withLang("/bot/admin/projects", r)
				if projectID != "" {
					teamRedirectURL = withLang("/bot/admin/projects?project="+url.QueryEscape(projectID)+"&tab=team", r)
				} else {
					teamRedirectURL += "&tab=team"
				}
				safeLocalRedirect(w, r, teamRedirectURL, "/bot/admin/projects")
				return
			}
			redirectURL := withLang("/bot/admin/projects", r)
			if projectID != "" {
				redirectURL += "&project=" + url.QueryEscape(projectID)
			}
			if action == "save_notification_language" {
				language := normalizedProductionNotificationLanguage(r.FormValue("notification_language"))
				var project model.Project
				result := db.Where("kitsu_project_id = ?", projectID).First(&project)
				if projectID != "" && result.Error == nil {
					project.Language = language
					result = db.Save(&project)
				}
				if projectID != "" && result.Error == nil {
					safeLocalRedirect(w, r, redirectURL+"&tab=notifications&msg=saved", "/bot/admin/projects")
					return
				}
				safeLocalRedirect(w, r, redirectURL+"&tab=notifications&msg=error", "/bot/admin/projects")
				return
			}
			if action == "save_morning_digest" {
				val := strings.ToLower(strings.TrimSpace(r.FormValue("app_morning_digest_enabled")))
				if val != MorningDigestEnabledOff {
					val = MorningDigestEnabledOn
				}
				if err := model.SetSettingWithError(db, AppMorningDigestEnabledSettingKey, val); err != nil {
					slog.Warn("App morning digest setting save failed", "error_class", "setting_persistence_failed")
					safeLocalRedirect(w, r, redirectURL+"&tab=notifications&msg=error", "/bot/admin/projects")
					return
				}
				safeLocalRedirect(w, r, redirectURL+"&tab=notifications&msg=saved", "/bot/admin/projects")
				return
			}
			switch action {
			case "execute_current_ia_discord_delete", "execute_validated_channel_delete", "complete_connection_cleanup", "remove_connection":
				if !botEditAllowed(r) {
					http.Redirect(w, r, recentBotAuthenticationLoginURL(r, lang), http.StatusSeeOther)
					return
				}
			}
			if action == "execute_current_ia_discord_delete" {
				expected := tr(lang, "admin.delete")
				if projectID == "" || strings.TrimSpace(r.FormValue("confirm_text")) != expected {
					safeLocalRedirect(w, r, redirectURL+"&msg=error", "/bot/admin/projects")
					return
				}
				project := model.FindProjectByKitsuID(db, projectID)
				if project == nil {
					http.Redirect(w, r, withLang("/bot/admin/projects", r)+"&msg=error", http.StatusSeeOther)
					return
				}
				effectiveGuildID := strings.TrimSpace(project.DiscordGuildID)
				if effectiveGuildID == "" {
					effectiveGuildID = fallbackGuildID
				}
				execResult := executeConnectedProductionStrongDelete(lang, *project, effectiveGuildID, botToken, db)
				writeAdminMutationAudit(db, r, "execute_current_ia_discord_delete", project.KitsuProjectID, project.Name, effectiveGuildID, project.Name, execResult.ConnectionDeleted, "")
				if !execResult.ConnectionDeleted {
					w.WriteHeader(http.StatusConflict)
				}
				fmt.Fprint(w, renderIAConnectedProductionDeleteResultRefined(lang, r, *project, execResult))
				return
			}
			if action == "preview_remove_connection_with_discord" {
				if projectID != "" {
					safeLocalRedirect(w, r, redirectURL+"&danger_preview=1", "/bot/admin/projects")
					return
				}
				http.Redirect(w, r, withLang("/bot/admin/projects", r)+"&msg=error", http.StatusSeeOther)
				return
			}
			if action == "validate_remove_connection_channels" {
				if projectID != "" {
					safeLocalRedirect(w, r, redirectURL+"&validated_channels=1", "/bot/admin/projects")
					return
				}
				http.Redirect(w, r, withLang("/bot/admin/projects", r)+"&msg=error", http.StatusSeeOther)
				return
			}
			if action == "execute_validated_channel_delete" {
				expected := tr(lang, "admin.delete_3")
				if projectID == "" || strings.TrimSpace(r.FormValue("confirm_text")) != expected {
					safeLocalRedirect(w, r, redirectURL+"&validated_channels=1&msg=error", "/bot/admin/projects")
					return
				}
				project := model.FindProjectByKitsuID(db, projectID)
				if project == nil {
					http.Redirect(w, r, withLang("/bot/admin/projects", r)+"&msg=error", http.StatusSeeOther)
					return
				}
				effectiveGuildID := strings.TrimSpace(project.DiscordGuildID)
				if effectiveGuildID == "" {
					effectiveGuildID = fallbackGuildID
				}
				execResult := executeConnectedProductionStrongDelete(lang, *project, effectiveGuildID, botToken, db)
				writeAdminMutationAudit(db, r, "execute_current_ia_discord_delete", project.KitsuProjectID, project.Name, effectiveGuildID, project.Name, execResult.ConnectionDeleted, "")
				if !execResult.ConnectionDeleted {
					w.WriteHeader(http.StatusConflict)
				}
				fmt.Fprint(w, renderConnectedProductionStrongDeleteResultPage(lang, r, *project, execResult))
				return
			}
			if action == "complete_connection_cleanup" {
				expected := tr(lang, "admin.delete_3")
				if projectID == "" || strings.TrimSpace(r.FormValue("confirm_text")) != expected {
					safeLocalRedirect(w, r, redirectURL+"&msg=error", "/bot/admin/projects")
					return
				}
				project := model.FindProjectByKitsuID(db, projectID)
				if project == nil {
					http.Redirect(w, r, withLang("/bot/admin/projects", r)+"&msg=error", http.StatusSeeOther)
					return
				}
				if err := deleteProjectConnectionOnlyIfNoWebhooks(projectID, db); err == nil {
					http.Redirect(w, r, withLang("/bot/admin/projects", r)+"&msg=saved", http.StatusSeeOther)
					return
				}
				safeLocalRedirect(w, r, redirectURL+"&msg=error", "/bot/admin/projects")
				return
			}
			if action == "remove_connection" {
				expected := tr(lang, "production.disconnect")
				if projectID != "" && strings.TrimSpace(r.FormValue("confirm_text")) == expected {
					project := model.FindProjectByKitsuID(db, projectID)
					projectName, guildID := "", ""
					if project != nil {
						projectName, guildID = project.Name, project.DiscordGuildID
					}
					if err := DeleteProjectConnectionOnly(projectID, db); err == nil {
						writeAdminMutationAudit(db, r, "remove_connection", projectID, projectName, guildID, projectName, true, "")
						http.Redirect(w, r, withLang("/bot/admin/projects", r)+"&msg=saved", http.StatusSeeOther)
						return
					}
				}
				safeLocalRedirect(w, r, redirectURL+"&msg=error", "/bot/admin/projects")
				return
			}
			guildID := strings.TrimSpace(r.FormValue("guild_id"))
			if projectID != "" {
				if err := model.UpdateProjectGuildID(db, projectID, guildID); err == nil {
					safeLocalRedirect(w, r, redirectURL+"&msg=saved", "/bot/admin/projects")
					return
				}
			}
			safeLocalRedirect(w, r, redirectURL+"&msg=error", "/bot/admin/projects")
			return
		}

		renderIAProductionList(w, r, db, fallbackGuildID, botToken)
	}
}

type connectedProductionChannelCandidate struct {
	ChannelID   string
	StoredNames []string
}

type connectedProductionChannelValidationResult struct {
	ChannelID     string
	StoredNames   []string
	CurrentName   string
	CurrentType   int
	CurrentParent string
	Reason        string
}

type connectedProductionChannelDeleteExecution struct {
	ValidationSummary   string
	Checks              []string
	Deleted             []connectedProductionChannelValidationResult
	Skipped             []connectedProductionChannelValidationResult
	Failed              []connectedProductionChannelValidationResult
	CleanupWarnings     []connectedProductionChannelValidationResult
	RemainingWebhooks   int
	CategoryDeleted     bool
	ConnectionDeleted   bool
	DeletedWebhookCount int
	CategoryError       string
	ConnectionError     string
}

// storedChannelRef is one Discord channel reference a Production stored, with
// the channel name it was stored under (empty when none was stored).
type storedChannelRef struct {
	ChannelID string
	Name      string
}

func buildConnectedProductionChannelCandidates(webhooks []model.ProjectWebhook) []connectedProductionChannelCandidate {
	refs := make([]storedChannelRef, 0, len(webhooks))
	for _, wh := range webhooks {
		refs = append(refs, storedChannelRef{ChannelID: wh.DiscordChannelID, Name: wh.ChannelName})
	}
	return buildStoredChannelCandidates(refs)
}

// buildConnectedProductionForumCandidates turns a Production's forum routes
// into deletion candidates: one per forum channel ID the routes store.
func buildConnectedProductionForumCandidates(routes []model.ProductionForumRoute) []connectedProductionChannelCandidate {
	refs := make([]storedChannelRef, 0, len(routes))
	for _, route := range routes {
		refs = append(refs, storedChannelRef{ChannelID: route.ForumChannelID, Name: route.ForumChannelName})
	}
	return buildStoredChannelCandidates(refs)
}

func buildStoredChannelCandidates(refs []storedChannelRef) []connectedProductionChannelCandidate {
	byID := map[string]map[string]bool{}
	for _, ref := range refs {
		channelID := strings.TrimSpace(ref.ChannelID)
		if channelID == "" {
			continue
		}
		if _, ok := byID[channelID]; !ok {
			byID[channelID] = map[string]bool{}
		}
		channelName := strings.TrimSpace(ref.Name)
		if channelName != "" {
			byID[channelID][channelName] = true
		}
	}
	ids := make([]string, 0, len(byID))
	for id := range byID {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]connectedProductionChannelCandidate, 0, len(ids))
	for _, id := range ids {
		names := make([]string, 0, len(byID[id]))
		for name := range byID[id] {
			names = append(names, name)
		}
		sort.Strings(names)
		out = append(out, connectedProductionChannelCandidate{ChannelID: id, StoredNames: names})
	}
	return out
}

func validateConnectedProductionChannelCandidates(lang string, project model.Project, effectiveGuildID, botToken string, allWebhooks []model.ProjectWebhook, candidates []connectedProductionChannelCandidate) ([]connectedProductionChannelValidationResult, []connectedProductionChannelValidationResult, string, []string) {
	checks := []string{
		tr(lang, "admin.candidate_channel_exists_in_the_current"),
		tr(lang, "admin.current_channel_type_is_text_channel"),
		tr(lang, "admin.channel_id_is_not_referenced_by"),
		tr(lang, "admin.current_parent_matches_the_recorded_project"),
		tr(lang, "admin.current_channel_name_matches_one_of"),
	}
	results := make([]connectedProductionChannelValidationResult, 0, len(candidates))
	for _, candidate := range candidates {
		results = append(results, connectedProductionChannelValidationResult{
			ChannelID:   candidate.ChannelID,
			StoredNames: append([]string(nil), candidate.StoredNames...),
		})
	}
	if len(results) == 0 {
		return nil, nil, tr(lang, "admin.no_stored_discord_channel_candidates_were"), checks
	}

	effectiveGuildID = strings.TrimSpace(effectiveGuildID)
	if effectiveGuildID == "" {
		for i := range results {
			results[i].Reason = tr(lang, "admin.skipped_no_discord_guild_id_is")
		}
		return nil, results, tr(lang, "admin.validation_could_not_confirm_candidates_because"), checks
	}
	trimmedToken := strings.TrimSpace(botToken)
	if trimmedToken == "" {
		for i := range results {
			results[i].Reason = tr(lang, "admin.skipped_discord_bot_token_is_not")
		}
		return nil, results, tr(lang, "admin.validation_could_not_contact_discord_because"), checks
	}

	body, status, err := botDo("GET", discordAPI+"/guilds/"+url.PathEscape(effectiveGuildID)+"/channels", nil, trimmedToken)
	if err != nil {
		slog.Warn("Connected production channel list check failed", "guild_id", effectiveGuildID, "error_class", connectionErrorClass(err), "err", err)
		for i := range results {
			results[i].Reason = tr(lang, "admin.skipped_failed_to_read_the_guild")
		}
		return nil, results, tr(lang, "admin.validation_could_not_read_the_current") + connectionErrorClass(err) + ").", checks
	}
	if status != http.StatusOK {
		for i := range results {
			results[i].Reason = trf(lang, "admin.skipped_discord_returned_http_while_listing", status)
		}
		return nil, results, trf(lang, "admin.validation_could_not_read_the_current_2", status), checks
	}

	var guildChannels []struct {
		ID       string `json:"id"`
		Name     string `json:"name"`
		Type     int    `json:"type"`
		ParentID string `json:"parent_id"`
	}
	if err := json.Unmarshal(body, &guildChannels); err != nil {
		for i := range results {
			results[i].Reason = tr(lang, "admin.skipped_discord_channel_list_response_could")
		}
		return nil, results, tr(lang, "admin.validation_could_not_parse_the_guild"), checks
	}

	channelsByID := make(map[string]struct {
		Name     string
		Type     int
		ParentID string
	}, len(guildChannels))
	for _, ch := range guildChannels {
		channelsByID[strings.TrimSpace(ch.ID)] = struct {
			Name     string
			Type     int
			ParentID string
		}{
			Name:     strings.TrimSpace(ch.Name),
			Type:     ch.Type,
			ParentID: strings.TrimSpace(ch.ParentID),
		}
	}

	otherProjectRefs := map[string][]string{}
	for _, wh := range allWebhooks {
		channelID := strings.TrimSpace(wh.DiscordChannelID)
		projectID := strings.TrimSpace(wh.KitsuProjectID)
		if channelID == "" || projectID == "" || projectID == project.KitsuProjectID {
			continue
		}
		otherProjectRefs[channelID] = append(otherProjectRefs[channelID], projectID)
	}
	for channelID, refs := range otherProjectRefs {
		sort.Strings(refs)
		otherProjectRefs[channelID] = compactSortedStrings(refs)
	}

	recordedCategoryID := strings.TrimSpace(project.DiscordCategoryID)
	deletable := make([]connectedProductionChannelValidationResult, 0, len(results))
	skipped := make([]connectedProductionChannelValidationResult, 0)
	for _, result := range results {
		current, ok := channelsByID[result.ChannelID]
		if !ok {
			result.Reason = tr(lang, "admin.skipped_current_channel_was_not_found")
			skipped = append(skipped, result)
			continue
		}
		result.CurrentName = current.Name
		result.CurrentType = current.Type
		result.CurrentParent = current.ParentID
		if current.Type != 0 {
			result.Reason = trf(lang, "admin.skipped_current_channel_type_is_not_2", current.Type)
			skipped = append(skipped, result)
			continue
		}
		if refs := otherProjectRefs[result.ChannelID]; len(refs) > 0 {
			result.Reason = tr(lang, "admin.skipped_the_same_discord_channel_id") + strings.Join(refs, ", ") + ")."
			skipped = append(skipped, result)
			continue
		}
		if recordedCategoryID != "" && strings.TrimSpace(current.ParentID) != recordedCategoryID {
			result.Reason = tr(lang, "admin.skipped_current_parent_category_no_longer")
			skipped = append(skipped, result)
			continue
		}
		if len(result.StoredNames) > 0 {
			matchesStoredName := false
			for _, name := range result.StoredNames {
				if strings.TrimSpace(name) == current.Name {
					matchesStoredName = true
					break
				}
			}
			if !matchesStoredName {
				result.Reason = tr(lang, "admin.skipped_current_channel_name_does_not")
				skipped = append(skipped, result)
				continue
			}
		}
		deletable = append(deletable, result)
	}

	summary := trf(lang, "admin.validated_stored_channel_candidate_s_against", len(results))
	return deletable, skipped, summary, checks
}

// discordGuildForumChannelType is Discord's channel type for a forum channel.
const discordGuildForumChannelType = 15

// validateConnectedProductionForumCandidates checks forum channel candidates
// against the current guild. A candidate is verified only when it is a forum
// channel in this guild, and it is not also referenced by another Production.
// The candidates are this Production's own stored route channel IDs, so the
// exact route match is the ownership proof; the recorded category is not
// needed to identify them. Anything unverifiable is skipped with a reason.
func validateConnectedProductionForumCandidates(lang string, project model.Project, effectiveGuildID, botToken string, allRoutes []model.ProductionForumRoute, candidates []connectedProductionChannelCandidate) ([]connectedProductionChannelValidationResult, []connectedProductionChannelValidationResult, string, []string) {
	checks := []string{
		tr(lang, "admin.stored_forum_channel_exists_in_the"),
		tr(lang, "admin.current_channel_type_is_forum_channel"),
		tr(lang, "admin.forum_channel_id_is_not_referenced"),
	}
	results := make([]connectedProductionChannelValidationResult, 0, len(candidates))
	for _, candidate := range candidates {
		results = append(results, connectedProductionChannelValidationResult{
			ChannelID:   candidate.ChannelID,
			StoredNames: append([]string(nil), candidate.StoredNames...),
		})
	}
	if len(results) == 0 {
		return nil, nil, "", nil
	}
	skipAll := func(reason string, summary string) ([]connectedProductionChannelValidationResult, []connectedProductionChannelValidationResult, string, []string) {
		for i := range results {
			results[i].Reason = reason
		}
		return nil, results, summary, checks
	}

	effectiveGuildID = strings.TrimSpace(effectiveGuildID)
	if effectiveGuildID == "" {
		return skipAll(tr(lang, "admin.skipped_no_discord_guild_id_is"), tr(lang, "admin.forum_channel_validation_could_not_run"))
	}
	trimmedToken := strings.TrimSpace(botToken)
	if trimmedToken == "" {
		return skipAll(tr(lang, "admin.skipped_discord_bot_token_is_not"), tr(lang, "admin.forum_channel_validation_could_not_contact"))
	}

	body, status, err := botDo("GET", discordAPI+"/guilds/"+url.PathEscape(effectiveGuildID)+"/channels", nil, trimmedToken)
	if err != nil {
		slog.Warn("Connected production forum channel list check failed", "guild_id", effectiveGuildID, "error_class", connectionErrorClass(err), "err", err)
		return skipAll(tr(lang, "admin.skipped_failed_to_read_the_guild"), tr(lang, "admin.forum_channel_validation_could_not_read_2"))
	}
	if status != http.StatusOK {
		return skipAll(trf(lang, "admin.skipped_discord_returned_http_while_listing", status), trf(lang, "admin.forum_channel_validation_could_not_read", status))
	}

	var guildChannels []struct {
		ID   string `json:"id"`
		Name string `json:"name"`
		Type int    `json:"type"`
	}
	if err := json.Unmarshal(body, &guildChannels); err != nil {
		return skipAll(tr(lang, "admin.skipped_discord_channel_list_response_could"), tr(lang, "admin.forum_channel_validation_could_not_parse"))
	}
	channelsByID := make(map[string]struct {
		Name string
		Type int
	}, len(guildChannels))
	for _, ch := range guildChannels {
		channelsByID[strings.TrimSpace(ch.ID)] = struct {
			Name string
			Type int
		}{Name: strings.TrimSpace(ch.Name), Type: ch.Type}
	}

	otherProductionRefs := map[string]bool{}
	for _, route := range allRoutes {
		if strings.TrimSpace(route.ProductionID) == project.KitsuProjectID {
			continue
		}
		if channelID := strings.TrimSpace(route.ForumChannelID); channelID != "" {
			otherProductionRefs[channelID] = true
		}
	}

	deletable := make([]connectedProductionChannelValidationResult, 0, len(results))
	skipped := make([]connectedProductionChannelValidationResult, 0)
	for _, result := range results {
		current, ok := channelsByID[result.ChannelID]
		if !ok {
			result.Reason = tr(lang, "admin.skipped_current_forum_channel_was_not")
			skipped = append(skipped, result)
			continue
		}
		result.CurrentName = current.Name
		result.CurrentType = current.Type
		if current.Type != discordGuildForumChannelType {
			result.Reason = trf(lang, "admin.skipped_current_channel_type_is_not", current.Type, discordGuildForumChannelType)
			skipped = append(skipped, result)
			continue
		}
		if otherProductionRefs[result.ChannelID] {
			result.Reason = tr(lang, "admin.skipped_the_same_forum_channel_id")
			skipped = append(skipped, result)
			continue
		}
		deletable = append(deletable, result)
	}

	summary := trf(lang, "admin.validated_stored_forum_channel_s_against", len(results))
	return deletable, skipped, summary, checks
}

func isDiscordNotFoundDeleteError(err error) bool {
	return err != nil && strings.Contains(err.Error(), "HTTP 404 Not Found")
}

func deleteOperationErrorClass(err error) string {
	if err == nil {
		return "unknown"
	}
	switch {
	case strings.Contains(err.Error(), "HTTP 401 Unauthorized"):
		return "authentication_failed"
	case strings.Contains(err.Error(), "HTTP 403 Forbidden"):
		return "permission_denied"
	case strings.Contains(err.Error(), "HTTP 404 Not Found"):
		return "resource_not_found"
	case strings.Contains(err.Error(), "HTTP 429"):
		return "rate_limited"
	case strings.Contains(err.Error(), "HTTP "):
		return "discord_api_error"
	default:
		return "operation_failed"
	}
}

func safeDeleteOperationMessage(lang, stage string, err error) string {
	class := deleteOperationErrorClass(err)
	slog.Warn("Connected Production delete failed", "stage", stage, "error_class", class)
	if class == "resource_not_found" {
		return tr(lang, "production_danger.the_discord_resource_was_already_missing")
	}
	if stage == "database_cleanup" {
		return tr(lang, "production_danger.kitsusync_connection_cleanup_failed_review_the")
	}
	return tr(lang, "production_danger.discord_resource_deletion_failed_check_the")
}

var (
	strongDeleteValidateCandidates = validateConnectedProductionChannelCandidates
	strongDeleteForumValidate      = validateConnectedProductionForumCandidates
	strongDeleteChannelDelete      = DeleteChannel
	strongDeleteConnectionCleanup  = deleteProjectConnectionOnlyForMutation
	strongDeleteInspectWebhook     = inspectRoutingWebhook
	strongDeleteInspectChannel     = inspectManagedDiscordChannel
)

type routingWebhookIdentity struct {
	ID        string `json:"id"`
	Type      int    `json:"type"`
	GuildID   string `json:"guild_id"`
	ChannelID string `json:"channel_id"`
}

func routingWebhookMatches(identity routingWebhookIdentity, id, guild, channel string) bool {
	return identity.Type == 1 && strings.TrimSpace(identity.ID) == strings.TrimSpace(id) &&
		strings.TrimSpace(identity.GuildID) == strings.TrimSpace(guild) && strings.TrimSpace(identity.ChannelID) == strings.TrimSpace(channel)
}

func discordWebhookID(raw string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Scheme != "https" || parsed.Host != "discord.com" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", errors.New("Discord webhook response was not a trusted URL")
	}
	parts := strings.Split(strings.Trim(parsed.Path, "/"), "/")
	if len(parts) != 4 || parts[0] != "api" || parts[1] != "webhooks" || strings.TrimSpace(parts[2]) == "" || strings.TrimSpace(parts[3]) == "" {
		return "", errors.New("Discord webhook response was incomplete")
	}
	return parts[2], nil
}

func inspectRoutingWebhook(raw string) (routingWebhookIdentity, bool, error) {
	var identity routingWebhookIdentity
	if _, err := discordWebhookID(raw); err != nil {
		return identity, true, nil
	}
	request, err := http.NewRequest(http.MethodGet, strings.TrimSpace(raw), nil)
	if err != nil {
		return identity, false, errors.New("managed webhook read could not be prepared")
	}
	client := &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	response, err := client.Do(request)
	if err != nil {
		return identity, false, errors.New("managed webhook could not be reached")
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusNotFound || response.StatusCode == http.StatusUnauthorized {
		return identity, true, nil
	}
	if response.StatusCode != http.StatusOK {
		return identity, false, errors.New("managed webhook read failed")
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 16<<10)).Decode(&identity); err != nil {
		return routingWebhookIdentity{}, false, errors.New("managed webhook response was invalid")
	}
	return identity, false, nil
}

type managedDiscordChannelIdentity struct {
	ID      string `json:"id"`
	GuildID string `json:"guild_id"`
	Type    int    `json:"type"`
}

func inspectManagedDiscordChannel(channelID, token string) (managedDiscordChannelIdentity, int, error) {
	var identity managedDiscordChannelIdentity
	body, status, err := botDo(http.MethodGet, discordAPI+"/channels/"+url.PathEscape(strings.TrimSpace(channelID)), nil, token)
	if err != nil {
		return identity, status, err
	}
	if status == http.StatusNotFound {
		return identity, status, nil
	}
	if status != http.StatusOK {
		return identity, status, fmt.Errorf("Discord channel read failed")
	}
	if err := json.Unmarshal(body, &identity); err != nil || strings.TrimSpace(identity.ID) != strings.TrimSpace(channelID) {
		return managedDiscordChannelIdentity{}, status, fmt.Errorf("Discord channel response was invalid")
	}
	return identity, status, nil
}

func listStrongDeleteWebhookInventory(db *gorm.DB, productionID string) ([]model.ProjectWebhook, []model.ProjectWebhook, error) {
	if db == nil || strings.TrimSpace(productionID) == "" {
		return nil, nil, gorm.ErrInvalidData
	}
	var all []model.ProjectWebhook
	if err := db.Order("kitsu_project_id asc, id asc").Find(&all).Error; err != nil {
		return nil, nil, err
	}
	var production []model.ProjectWebhook
	if err := db.Where("kitsu_project_id = ?", productionID).Order("id asc").Find(&production).Error; err != nil {
		return nil, nil, err
	}
	return all, production, nil
}

// listStrongDeleteForumInventory returns every forum route (all Productions, for
// the cross-Production reference check) and this Production's forum routes.
func listStrongDeleteForumInventory(db *gorm.DB, productionID string) ([]model.ProductionForumRoute, []model.ProductionForumRoute, error) {
	if db == nil || strings.TrimSpace(productionID) == "" {
		return nil, nil, gorm.ErrInvalidData
	}
	// Like DeleteProductionOperationalState, a database without the forum table
	// has no forum routes to delete.
	if !db.Migrator().HasTable(&model.ProductionForumRoute{}) {
		return nil, nil, nil
	}
	var all []model.ProductionForumRoute
	if err := db.Order("production_id asc, id asc").Find(&all).Error; err != nil {
		return nil, nil, err
	}
	production := make([]model.ProductionForumRoute, 0, len(all))
	for _, route := range all {
		if route.ProductionID == productionID {
			production = append(production, route)
		}
	}
	return all, production, nil
}

func recoverableStrongDeleteTargets(db *gorm.DB, project model.Project, channelID string, webhooks []model.ProjectWebhook, allWebhooks []model.ProjectWebhook, token string) ([]model.ManagedChannelDeletionTarget, bool) {
	targets := make([]model.ManagedChannelDeletionTarget, 0)
	rows := make([]model.ProjectWebhook, 0)
	for _, webhook := range webhooks {
		if strings.TrimSpace(webhook.DiscordChannelID) == strings.TrimSpace(channelID) {
			rows = append(rows, webhook)
		}
	}
	if len(rows) == 0 {
		return nil, false
	}
	for _, webhook := range allWebhooks {
		if strings.TrimSpace(webhook.DiscordChannelID) == strings.TrimSpace(channelID) && strings.TrimSpace(webhook.KitsuProjectID) != project.KitsuProjectID {
			return nil, false
		}
	}
	for _, webhook := range rows {
		tombstone, err := model.FindManagedChannelDeletion(db, webhook.ID)
		webhookID, idErr := discordWebhookID(webhook.WebhookURL)
		if err != nil || idErr != nil || tombstone == nil || tombstone.Disposition == model.ChannelDeletionComplete ||
			tombstone.ProductionID != project.KitsuProjectID || tombstone.GuildID != project.DiscordGuildID ||
			tombstone.ChannelID != channelID || tombstone.DiscordWebhookID != webhookID {
			return nil, false
		}
		targets = append(targets, model.ManagedChannelDeletionTarget{WebhookRowID: webhook.ID, GuildID: tombstone.GuildID, ChannelID: tombstone.ChannelID, DiscordWebhookID: tombstone.DiscordWebhookID})
	}
	_, status, err := strongDeleteInspectChannel(channelID, token)
	if err != nil || status != http.StatusNotFound {
		return nil, false
	}
	return targets, true
}

func executeConnectedProductionStrongDelete(lang string, project model.Project, effectiveGuildID, botToken string, db *gorm.DB) connectedProductionChannelDeleteExecution {
	unlockApply := lockProductionNotificationApply(project.KitsuProjectID)
	defer unlockApply()
	currentProject := model.FindProjectByKitsuID(db, project.KitsuProjectID)
	if currentProject == nil {
		return connectedProductionChannelDeleteExecution{ConnectionError: tr(lang, "production_danger.the_production_connection_changed_reload_and")}
	}
	project = *currentProject
	mutationToken, mutationErr := model.BeginProductionDeletionMutation(db, project.KitsuProjectID)
	if mutationErr != nil {
		return connectedProductionChannelDeleteExecution{ConnectionError: safeDeleteOperationMessage(lang, "database_cleanup", mutationErr)}
	}
	finishFailedMutation := func(result *connectedProductionChannelDeleteExecution) {
		if result.ConnectionDeleted {
			return
		}
		if err := model.FinishProductionDeletionMutation(db, project.KitsuProjectID, mutationToken, true); err != nil {
			result.ConnectionError = tr(lang, "production_danger.deletion_recovery_state_could_not_be_2")
		}
	}
	if strings.TrimSpace(project.DiscordGuildID) != "" {
		effectiveGuildID = strings.TrimSpace(project.DiscordGuildID)
	}
	allWebhooks, webhooks, inventoryErr := listStrongDeleteWebhookInventory(db, project.KitsuProjectID)
	var allForumRoutes, forumRoutes []model.ProductionForumRoute
	if inventoryErr == nil {
		allForumRoutes, forumRoutes, inventoryErr = listStrongDeleteForumInventory(db, project.KitsuProjectID)
	}
	if inventoryErr != nil {
		result := connectedProductionChannelDeleteExecution{ConnectionError: safeDeleteOperationMessage(lang, "database_cleanup", inventoryErr)}
		finishFailedMutation(&result)
		return result
	}
	candidates := buildConnectedProductionChannelCandidates(webhooks)
	deletable, skipped, summary, checks := strongDeleteValidateCandidates(lang, project, effectiveGuildID, botToken, allWebhooks, candidates)
	result := connectedProductionChannelDeleteExecution{
		ValidationSummary: summary,
		Checks:            checks,
		Skipped:           skipped,
	}
	webhookTargetsByChannel := make(map[string][]model.ManagedChannelDeletionTarget)
	verifiedDeletable := make([]connectedProductionChannelValidationResult, 0, len(deletable))
	recoveredDeletable := make([]connectedProductionChannelValidationResult, 0)
	for i := 0; i < len(skipped); {
		candidate := skipped[i]
		if targets, ok := recoverableStrongDeleteTargets(db, project, candidate.ChannelID, webhooks, allWebhooks, botToken); ok {
			webhookTargetsByChannel[candidate.ChannelID] = targets
			recoveredDeletable = append(recoveredDeletable, candidate)
			skipped = append(skipped[:i], skipped[i+1:]...)
			continue
		}
		i++
	}
	result.Skipped = skipped
	for _, candidate := range deletable {
		rows := make([]model.ProjectWebhook, 0)
		for _, webhook := range webhooks {
			if strings.TrimSpace(webhook.DiscordChannelID) == strings.TrimSpace(candidate.ChannelID) {
				rows = append(rows, webhook)
			}
		}
		if len(rows) == 0 {
			candidate.Reason = tr(lang, "production_danger.stored_webhook_identity_could_not_be")
			result.Skipped = append(result.Skipped, candidate)
			continue
		}
		verified := make([]model.ManagedChannelDeletionTarget, 0, len(rows))
		valid := true
		for _, webhook := range rows {
			webhookID, parseErr := discordWebhookID(webhook.WebhookURL)
			if parseErr != nil {
				valid = false
				break
			}
			identity, missing, inspectErr := strongDeleteInspectWebhook(webhook.WebhookURL)
			if inspectErr != nil || missing || !routingWebhookMatches(identity, webhookID, project.DiscordGuildID, candidate.ChannelID) {
				valid = false
				break
			}
			verified = append(verified, model.ManagedChannelDeletionTarget{WebhookRowID: webhook.ID, GuildID: project.DiscordGuildID, ChannelID: candidate.ChannelID, DiscordWebhookID: webhookID})
		}
		if !valid {
			candidate.Reason = tr(lang, "production_danger.discord_webhook_ownership_could_not_be")
			result.Skipped = append(result.Skipped, candidate)
			continue
		}
		webhookTargetsByChannel[candidate.ChannelID] = verified
		verifiedDeletable = append(verifiedDeletable, candidate)
	}
	verifiedDeletable = append(verifiedDeletable, recoveredDeletable...)
	deletable = verifiedDeletable
	var deletionTargets []model.ManagedChannelDeletionTarget
	for _, candidate := range deletable {
		deletionTargets = append(deletionTargets, webhookTargetsByChannel[candidate.ChannelID]...)
	}
	if len(deletionTargets) > 0 {
		allowLastRoute := len(result.Skipped) == 0 && len(deletable) == len(candidates)
		if err := model.BeginManagedChannelDeletionBatchForProductionTeardown(db, project.KitsuProjectID, deletionTargets, time.Now().UTC(), allowLastRoute, mutationToken); err != nil {
			for _, candidate := range deletable {
				candidate.Reason = safeDeleteOperationMessage(lang, "database_cleanup", err)
				result.Failed = append(result.Failed, candidate)
			}
			deletable = nil
		}
	}
	for _, candidate := range deletable {
		if err := strongDeleteChannelDelete(candidate.ChannelID, botToken); err != nil {
			failed := candidate
			failed.Reason = safeDeleteOperationMessage(lang, "channel_delete", err)
			for _, target := range webhookTargetsByChannel[candidate.ChannelID] {
				if stateErr := model.RecordManagedChannelDeletionFailure(db, target.WebhookRowID, "discord_channel_delete_failed"); stateErr != nil {
					failed.Reason = tr(lang, "production_danger.deletion_recovery_state_could_not_be")
				}
			}
			result.Failed = append(result.Failed, failed)
			continue
		}
		finalized := true
		for _, target := range webhookTargetsByChannel[candidate.ChannelID] {
			if err := model.FinalizeManagedChannelDeletionForProductionTeardown(db, target.WebhookRowID, time.Now().UTC(), mutationToken); err != nil {
				finalized = false
				break
			}
		}
		if !finalized {
			warn := candidate
			warn.Reason = tr(lang, "production_danger.database_finalization_failed_after_discord_delet")
			result.CleanupWarnings = append(result.CleanupWarnings, warn)
			continue
		}
		result.Deleted = append(result.Deleted, candidate)
		result.DeletedWebhookCount += len(webhookTargetsByChannel[candidate.ChannelID])
	}

	// Legacy issues are counted before forum candidates are appended, so the
	// legacy webhook lane keeps its own accounting.
	legacyIssues := len(result.Failed) + len(result.Skipped) + len(result.CleanupWarnings)
	forumCandidates := buildConnectedProductionForumCandidates(forumRoutes)
	forumDeletable, forumSkipped, forumSummary, forumChecks := strongDeleteForumValidate(lang, project, effectiveGuildID, botToken, allForumRoutes, forumCandidates)
	if forumSummary != "" {
		result.ValidationSummary = strings.TrimSpace(result.ValidationSummary + " " + forumSummary)
		result.Checks = append(result.Checks, forumChecks...)
	}
	forumIssues := len(forumSkipped)
	result.Skipped = append(result.Skipped, forumSkipped...)
	for _, candidate := range forumDeletable {
		if err := strongDeleteChannelDelete(candidate.ChannelID, botToken); err != nil {
			failed := candidate
			failed.Reason = safeDeleteOperationMessage(lang, "channel_delete", err)
			result.Failed = append(result.Failed, failed)
			forumIssues++
			continue
		}
		result.Deleted = append(result.Deleted, candidate)
	}

	categoryID := strings.TrimSpace(project.DiscordCategoryID)
	result.CategoryDeleted = categoryID == ""
	// Every forum candidate must be deleted. A legacy webhook-lane leftover only
	// stays reported (Skipped/Failed) and no longer blocks the connection cleanup
	// on a forum-era Production; it still blocks when a cleanup warning exists
	// or when the Production has no forum resources to prove the teardown.
	legacyTolerated := len(forumCandidates) > 0 && len(result.CleanupWarnings) == 0
	canRemoveConnection := forumIssues == 0 && (legacyIssues == 0 || legacyTolerated)
	if categoryID != "" && !canRemoveConnection {
		result.CategoryError = tr(lang, "production_danger.category_deletion_was_deferred_because_managed")
	}
	if canRemoveConnection && categoryID != "" {
		if err := strongDeleteChannelDelete(categoryID, botToken); err != nil {
			if isDiscordNotFoundDeleteError(err) {
				result.CategoryDeleted = true
			} else {
				result.CategoryError = safeDeleteOperationMessage(lang, "category_delete", err)
				canRemoveConnection = false
			}
		} else {
			result.CategoryDeleted = true
		}
	}
	if canRemoveConnection && result.CategoryDeleted {
		if err := strongDeleteConnectionCleanup(project.KitsuProjectID, db, mutationToken); err != nil {
			result.ConnectionError = safeDeleteOperationMessage(lang, "database_cleanup", err)
		} else {
			result.ConnectionDeleted = true
		}
	} else if result.CategoryError != "" {
		result.ConnectionError = tr(lang, "production_danger.connection_cleanup_was_skipped_because_discord")
	}
	_, remaining, remainingErr := listStrongDeleteWebhookInventory(db, project.KitsuProjectID)
	if remainingErr != nil {
		if result.ConnectionError == "" {
			result.ConnectionError = safeDeleteOperationMessage(lang, "database_cleanup", remainingErr)
		}
	} else {
		result.RemainingWebhooks = len(remaining)
	}
	finishFailedMutation(&result)
	return result
}

// strongDeleteRemovedNothing reports whether the delete left both the Discord
// side and the KitsuSync connection untouched, so result pages must not claim
// that anything was removed.
func strongDeleteRemovedNothing(project model.Project, result connectedProductionChannelDeleteExecution) bool {
	categoryRemoved := result.CategoryDeleted && strings.TrimSpace(project.DiscordCategoryID) != ""
	return !result.ConnectionDeleted && len(result.Deleted) == 0 && result.DeletedWebhookCount == 0 && !categoryRemoved
}

func renderConnectedProductionStrongDeleteResultPage(lang string, r *http.Request, project model.Project, result connectedProductionChannelDeleteExecution) string {
	renderList := func(items []connectedProductionChannelValidationResult, includeReason bool) string {
		if len(items) == 0 {
			return `<p class="field-help" style="margin:0">` + esc(tr(lang, "production_danger.none")) + `</p>`
		}
		var out strings.Builder
		out.WriteString(`<ul class="list-tight" style="margin:0;padding-left:18px">`)
		for _, item := range items {
			line := `<code>` + esc(item.ChannelID) + `</code>`
			if strings.TrimSpace(item.CurrentName) != "" {
				line += ` <span class="hint">(` + esc(item.CurrentName) + `)</span>`
			} else if len(item.StoredNames) > 0 {
				line += ` <span class="hint">(` + esc(strings.Join(item.StoredNames, ", ")) + `)</span>`
			}
			if includeReason && strings.TrimSpace(item.Reason) != "" {
				line += `<div class="field-help">` + esc(item.Reason) + `</div>`
			}
			out.WriteString(`<li>` + line + `</li>`)
		}
		out.WriteString(`</ul>`)
		return out.String()
	}

	statusLabel := tr(lang, "production_danger.delete_completed")
	statusClass := "ok"
	summary := tr(lang, "production_danger.this_delete_removed_the_connection_and")
	if result.ConnectionDeleted == false {
		statusLabel = tr(lang, "production_danger.review_required")
		statusClass = "warn"
		summary = tr(lang, "production_danger.delete_was_attempted_but_some_review")
		if strongDeleteRemovedNothing(project, result) {
			summary = tr(lang, "production_danger.nothing_was_removed_from_discord_or")
		}
	}

	completionBody, completionStatusClass, completionStatusLabel, completionSummary := renderConnectedProductionCompletionAction(lang, project, result)
	body := fmt.Sprintf(`
<div class="section-stack">
  <div class="section-card glass">
    <div class="page-heading" style="margin-bottom:14px">
      <div>
        <div class="eyebrow">%s</div>
        <h2 style="margin:6px 0 0">%s</h2>
        <p class="hint" style="margin:6px 0 0">%s</p>
      </div>
      <span class="status-pill %s">%s</span>
    </div>
    <div class="metric-grid">
      <div class="metric-card"><div class="metric-label">%s</div><div class="metric-value metric-value-host">%s</div></div>
      <div class="metric-card"><div class="metric-label">%s</div><div class="metric-value metric-value-host"><code>%s</code></div></div>
      <div class="metric-card"><div class="metric-label">%s</div><div class="metric-value">%d</div></div>
      <div class="metric-card"><div class="metric-label">%s</div><div class="metric-value">%d</div></div>
    </div>
    <p class="field-help" style="margin:12px 0 0">%s</p>
  </div>
  <div class="section-card glass">
    <div class="eyebrow">%s</div>
    %s
  </div>
  <div class="section-card glass">
    <div class="eyebrow">%s</div>
    %s
  </div>
  <div class="section-card glass">
    <div class="eyebrow">%s</div>
    %s
  </div>
  <div class="section-card glass" style="border-color:#ffd4a8">
    <div class="page-heading" style="margin-bottom:14px">
      <div>
        <div class="eyebrow">%s</div>
        <h3 style="margin:6px 0 0">%s</h3>
        <p class="hint" style="margin:6px 0 0">%s</p>
      </div>
      <span class="status-pill %s">%s</span>
    </div>
    %s
  </div>
  <div class="button-row">
    <a class="btn" href="%s">%s</a>
  </div>
</div>`,
		esc(tr(lang, "production_danger.connected_production")),
		esc(tr(lang, "production_danger.remove_connection_and_discord_channels")),
		esc(summary),
		statusClass,
		esc(statusLabel),
		esc(tr(lang, "wizard.production_label")),
		esc(project.Name),
		esc(tr(lang, "copy.production_id")),
		esc(project.KitsuProjectID),
		esc(tr(lang, "production_danger.channels_deleted_individually")),
		len(result.Deleted),
		esc(tr(lang, "production_danger.review_notes")),
		len(result.Failed)+len(result.CleanupWarnings)+len(result.Skipped),
		esc(result.ValidationSummary),
		esc(tr(lang, "production_danger.channels_deleted_individually_2")),
		renderList(result.Deleted, false),
		esc(tr(lang, "production_danger.channels_not_confirmed_individually")),
		renderList(result.Skipped, true),
		esc(tr(lang, "production_danger.delete_failures_db_notes")),
		renderList(append(append([]connectedProductionChannelValidationResult{}, result.Failed...), result.CleanupWarnings...), true),
		esc(tr(lang, "production_danger.delete_result")),
		esc(tr(lang, "production_danger.delete_result_2")),
		esc(completionSummary),
		completionStatusClass,
		esc(completionStatusLabel),
		completionBody,
		esc(withLang("/bot/admin/projects", r)),
		esc(tr(lang, "production_danger.back_to_connected_productions")),
	)
	return adminPage(lang, tr(lang, "ia.connected_productions"), r, body)
}

func renderConnectedProductionCompletionAction(lang string, project model.Project, result connectedProductionChannelDeleteExecution) (string, string, string, string) {
	if result.ConnectionDeleted {
		body := `<p class="field-help" style="margin:0 0 12px">` +
			esc(tr(lang, "admin.the_kitsusync_side_connection_data_was")) +
			`</p><p class="field-help" style="margin:0">` +
			esc(tr(lang, "admin.discord_channels_and_the_category_were")) +
			`</p>`
		return body, "ok", tr(lang, "admin.deleted"), tr(lang, "admin.you_can_set_this_production_up")
	}

	blockers := []string{}
	if result.CategoryError != "" {
		blockers = append(blockers, tr(lang, "admin.could_not_delete_the_discord_category")+result.CategoryError)
	}
	if result.ConnectionError != "" {
		blockers = append(blockers, result.ConnectionError)
	}
	if result.RemainingWebhooks > 0 {
		blockers = append(blockers, trf(lang, "admin.there_are_still_connection_rows_to", result.RemainingWebhooks))
	}
	if len(result.CleanupWarnings) > 0 {
		blockers = append(blockers, trf(lang, "admin.there_are_items_that_still_need", len(result.CleanupWarnings)))
	}
	if len(blockers) == 0 {
		blockers = append(blockers, tr(lang, "admin.some_parts_of_the_delete_did"))
	}
	var out strings.Builder
	out.WriteString(`<p class="field-help" style="margin:0 0 12px">` + esc(tr(lang, "admin.the_delete_was_attempted_but_some")) + `</p>`)
	out.WriteString(`<ul class="list-tight" style="margin:0;padding-left:18px">`)
	for _, blocker := range blockers {
		out.WriteString(`<li>` + esc(blocker) + `</li>`)
	}
	out.WriteString(`</ul>`)
	return out.String(), "warn", tr(lang, "status.needs_review"), tr(lang, "admin.please_review_the_remaining_delete_notes")
}

func compactSortedStrings(values []string) []string {
	if len(values) == 0 {
		return nil
	}
	out := []string{values[0]}
	for _, value := range values[1:] {
		if value != out[len(out)-1] {
			out = append(out, value)
		}
	}
	return out
}

// HealthHandler shows the runtime health dashboard.
// Level 1 (default): overall status + last sync.
// Level 2 (details accordion): polling, sends, forum settings table, resource usage.
// Forum settings issues auto-expand the details accordion.
// Legacy POST action=reconnect_webhook is rejected so repairs stay inside Notifications Apply.
func HealthHandler(db *gorm.DB, pollInterval time.Duration) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		lang := currentLang(r)
		if r.Method == http.MethodGet && r.URL.Query().Get("legacy") != "1" {
			buf := newHealthResponseBuffer()
			renderIAHealth(buf, r, db, pollInterval)
			htmlBody := buf.body.String()
			if extra := renderHealthAttentionSections(lang, r, db); extra != "" {
				htmlBody = injectHealthAttentionSections(htmlBody, extra)
			}
			for k, vals := range buf.header {
				for _, v := range vals {
					w.Header().Add(k, v)
				}
			}
			w.WriteHeader(buf.code)
			_, _ = io.WriteString(w, htmlBody)
			return
		}

		// Handle reconnect action
		if r.Method == http.MethodPost && r.FormValue("action") == "reconnect_webhook" {
			http.Error(w, tr(lang, "health.repair_this_destination_through_the_production"), http.StatusConflict)
			return
		}

		snap := Stats.Snapshot()
		uptime := time.Since(snap.StartTime).Round(time.Second)

		// Memory usage via runtime stats
		var mem runtime.MemStats
		runtime.ReadMemStats(&mem)
		memMB := mem.Alloc / 1024 / 1024

		fmtTime := func(t time.Time) string {
			if t.IsZero() {
				return "\u2014"
			}
			ago := time.Since(t).Round(time.Second)
			return t.Format("2006-01-02 15:04:05") + " (" + ago.String() + " ago)"
		}
		fmtAgo := func(ts time.Time) string {
			if ts.IsZero() {
				return tr(lang, "health.never")
			}
			ago := time.Since(ts).Round(time.Second)
			return ago.String() + " " + tr(lang, "health.ago")
		}

		// Overall health determination. Forum settings per Production replace the
		// old per-webhook health: /bot/admin/health must not assume ProjectWebhooks.
		type forumHealthRow struct {
			name     string
			routes   int
			roles    int
			tags     int
			missing  bool
			problems []model.ForumSettingsProblem
			check    string // automatic forum creation failure, if any
		}
		var forumRows []forumHealthRow
		forumIssueCount := 0
		for _, p := range model.ListProjects(db) {
			check := model.GetSetting(db, forumAutoCreateCheckKey(p.KitsuProjectID))
			settings, ok, err := model.LoadProductionForumSettings(db, p.KitsuProjectID)
			if err != nil || !ok {
				forumIssueCount++
				forumRows = append(forumRows, forumHealthRow{name: p.Name, missing: true, check: check})
				continue
			}
			problems := model.ForumSettingsProblems(settings)
			if len(problems) > 0 || check != "" {
				forumIssueCount++
			}
			forumRows = append(forumRows, forumHealthRow{name: p.Name, routes: len(settings.Routes), roles: len(settings.StatusRoles), tags: len(settings.Tags), problems: problems, check: check})
		}
		pollingActive := !snap.LastPollTime.IsZero()
		isHealthy := pollingActive && forumIssueCount == 0

		overallBadge := func() string {
			if isHealthy {
				return `<span class="status-pill ok" style="font-size:1rem;padding:10px 18px">` + esc(tr(lang, "common.healthy")) + `</span>`
			}
			return `<span class="status-pill bad" style="font-size:1rem;padding:10px 18px">✗ ` + esc(tr(lang, "dashboard.issues_detected")) + `</span>`
		}

		lastSyncText := func() string {
			if snap.LastPollTime.IsZero() {
				return tr(lang, "health.no_sync_yet")
			}
			return tr(lang, "health.last_sync") + " " + fmtAgo(snap.LastPollTime)
		}

		// Level 1: summary card
		summaryCard := fmt.Sprintf(`
<div class="section-card glass">
  <div style="display:flex;align-items:center;gap:16px;flex-wrap:wrap">
    %s
    <span style="color:var(--muted);font-size:.95rem;flex:1">%s</span>
    <a class="btn-ghost" href="%s" style="font-size:.85rem">%s</a>
  </div>
</div>`,
			overallBadge(),
			esc(lastSyncText()),
			withLang("/bot/admin/health", r), esc(tr(lang, "common.refresh_status")),
		)

		// --- Level 2: detailed sections (inside accordion) ---

		// Polling rows
		pollStatusBadge := `<span class="status-pill ok">` + esc(tr(lang, "health.active")) + `</span>`
		if !pollingActive {
			pollStatusBadge = `<span class="status-pill bad">` + esc(tr(lang, "health.no_polls_yet")) + `</span>`
		}
		pollRows := fmt.Sprintf(`
<tr><td>%s</td><td>%s</td></tr>
<tr><td>%s</td><td>%d</td></tr>
<tr><td>%s</td><td>%s</td></tr>
<tr><td>%s</td><td>%d</td></tr>`,
			esc(tr(lang, "health.polling_status")), pollStatusBadge,
			esc(tr(lang, "health.poll_count_since_startup")), snap.PollCount,
			esc(tr(lang, "dashboard.last_poll")), esc(fmtTime(snap.LastPollTime)),
			esc(tr(lang, "health.last_poll_task_count")), snap.LastPollTaskCount,
		)

		// Send rows
		sendStatusBadge := `<span class="status-pill ok">` + esc(tr(lang, "health.ok")) + `</span>`
		if snap.SendFailureTotal > 0 && snap.SendSuccessTotal == 0 {
			sendStatusBadge = `<span class="status-pill bad">` + esc(tr(lang, "health.failures")) + `</span>`
		}
		sendRows := fmt.Sprintf(`
<tr><td>%s</td><td>%s</td></tr>
<tr><td>%s</td><td>%d</td></tr>
<tr><td>%s</td><td>%d</td></tr>
<tr><td>%s</td><td>%s</td></tr>`,
			esc(tr(lang, "health.send_status")), sendStatusBadge,
			esc(tr(lang, "health.sent_since_startup")), snap.SendSuccessTotal,
			esc(tr(lang, "health.failed_since_startup")), snap.SendFailureTotal,
			esc(tr(lang, "health.last_send")), esc(fmtTime(snap.LastSendTime)),
		)

		// Forum settings health table
		var forumTableHTML string
		if len(forumRows) == 0 {
			forumTableHTML = `<p class="hint">` + esc(tr(lang, "health.no_connected_productions_shown_after_connection")) + `</p>`
		} else {
			var forumRowsHTML strings.Builder
			okForumCount := 0
			for _, row := range forumRows {
				var statusCell string
				if row.missing || len(row.problems) > 0 || row.check != "" {
					statusCell = `<span class="status-pill bad">` + esc(tr(lang, "health.attention")) + `</span>`
					if row.missing {
						statusCell += `<div style="font-size:.78rem;color:var(--muted-2);margin-top:3px">` + esc(tr(lang, "health.forum_settings_are_not_saved_yet")) + `</div>`
					}
					if row.check != "" {
						statusCell += `<div style="font-size:.78rem;color:var(--muted-2);margin-top:3px">` + esc(tr(lang, "health.automatic_forum_creation_after_connecting_failed")+row.check) + `</div>`
					}
					for _, problem := range row.problems {
						statusCell += `<div style="font-size:.78rem;color:var(--muted-2);margin-top:3px">` + esc(forumProblemText(lang, problem, nil)) + `</div>`
					}
				} else {
					okForumCount++
					statusCell = `<span class="status-pill ok">` + esc(tr(lang, "health.ok")) + `</span>`
				}
				forumRowsHTML.WriteString(fmt.Sprintf(`<tr><td>%s</td><td>%d</td><td>%d</td><td>%d</td><td>%s</td></tr>`,
					esc(row.name), row.routes, row.roles, row.tags, statusCell))
			}
			forumTableHTML = `<div class="button-row" style="margin:0 0 14px 0">` +
				`<span class="status-pill ok">` + esc(trf(lang, "health.healthy", okForumCount)) + `</span>` +
				`<span class="status-pill bad">` + esc(trf(lang, "health.attention_2", forumIssueCount)) + `</span>` +
				`</div>` +
				`<div class="table-wrap"><table><thead><tr>` +
				`<th>` + esc(tr(lang, "health.project")) + `</th>` +
				`<th>` + esc(tr(lang, "health.forums")) + `</th>` +
				`<th>` + esc(tr(lang, "health.status_roles")) + `</th>` +
				`<th>` + esc(tr(lang, "health.tags")) + `</th>` +
				`<th>` + esc(tr(lang, "production_routing.status")) + `</th>` +
				`</tr></thead><tbody>` + forumRowsHTML.String() + `</tbody></table></div>`
			if forumIssueCount > 0 {
				forumTableHTML += `<p class="hint" style="color:#ff6a50;margin-top:10px">` +
					esc(tr(lang, "health.some_forum_settings_need_attention_review")) + `</p>`
			}
		}

		// Resource usage card
		resourceRows := fmt.Sprintf(`
<tr><td>%s</td><td>%s</td></tr>
<tr><td>%s</td><td>%d MB</td></tr>
<tr><td>%s</td><td>%s</td></tr>`,
			esc(tr(lang, "health.started")), esc(snap.StartTime.Format("2006-01-02 15:04:05")),
			esc(tr(lang, "health.memory_usage")), memMB,
			esc(tr(lang, "health.uptime")), esc(uptime.String()),
		)

		// auto-open accordion when broken
		detailsOpen := ""
		if forumIssueCount > 0 || !pollingActive {
			detailsOpen = " open"
		}

		detailsAccordion := fmt.Sprintf(`
<details class="accordion"%s>
  <summary>
    <div class="accordion-summary-main">
      <div class="tile-title">%s</div>
      <div class="tile-sub">%s</div>
    </div>
    <div class="accordion-summary-side">
      <span class="accordion-caret">⌄</span>
    </div>
  </summary>
  <div class="accordion-body section-stack" style="padding-top:16px">
    <div class="section-card glass">
      <h3>%s</h3>
      <div class="table-wrap"><table><tbody>%s</tbody></table></div>
    </div>
    <div class="section-card glass">
      <h3>%s</h3>
      <div class="table-wrap"><table><tbody>%s</tbody></table></div>
    </div>
    <div class="section-card glass">
      <h3>%s</h3>
      %s
    </div>
    <div class="section-card glass">
      <h3>%s</h3>
      <div class="table-wrap"><table><tbody>%s</tbody></table></div>
    </div>
  </div>
</details>`,
			detailsOpen,
			esc(tr(lang, "health.runtime_details")),
			esc(tr(lang, "health.polling_discord_sends_forum_settings_resources")),
			esc(tr(lang, "health.polling")), pollRows,
			esc(tr(lang, "health.discord_sends")), sendRows,
			esc(tr(lang, "health.forum_settings")), forumTableHTML,
			esc(tr(lang, "health.resources")), resourceRows,
		)

		diagnosticsSection := `<div class="section-card glass"><div class="page-heading" style="margin-bottom:16px"><div><h3 style="margin:0">` +
			esc(tr(lang, "health.delivery_diagnostics")) +
			`</h3><p class="hint" style="margin:8px 0 0">` +
			esc(tr(lang, "health.review_delivery_verification_with_the_current")) +
			`</p></div></div>` +
			renderDiagnosticsPanel(lang, r, db, func() (string, string, string, string) {
				return model.GetSetting(db, "kitsu.hostname"), storedRuntimeDiscordBotToken(db), "", model.GetSetting(db, "discord.webhook_url")
			}, withLang("/bot/admin/health", r), false) +
			`</div>`

		body := `<div class="section-stack">` + summaryCard + detailsAccordion + diagnosticsSection + `</div>` +
			`<div class="button-row" style="margin-top:16px">` +
			`<a class="btn-ghost" href="` + withLang("/bot/admin", r) + `">` + esc(tr(lang, "diagnostics.back_to_admin")) + `</a>` +
			`</div>`

		fmt.Fprint(w, adminPage(lang, tr(lang, "ia.system_status"), r, body))
	}
}

func UsersHandler(db *gorm.DB, kitsuHostname string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		lang := currentLang(r)
		if r.URL.Query().Get("legacy") == "1" {
			if projectID := strings.TrimSpace(r.URL.Query().Get("project")); projectID != "" {
				if model.FindProjectByKitsuID(db, projectID) != nil {
					target := withLang("/bot/admin/projects?project="+url.QueryEscape(projectID)+"&tab=users", r)
					safeLocalRedirect(w, r, target, "/bot/admin/users")
					return
				}
			}
			http.Redirect(w, r, withLang("/bot/admin/users?msg=legacy-user-settings", r), http.StatusSeeOther)
			return
		}
		if r.URL.Query().Get("legacy") != "1" && strings.TrimSpace(r.URL.Query().Get("project")) == "" && r.Method == http.MethodPost {
			if r.FormValue("action") == "save_display_name_sync" {
				enabled := strings.TrimSpace(r.FormValue("display_name_sync_enabled")) != ""
				val := "false"
				if enabled {
					val = "true"
				}
				if err := model.SetSettingWithError(db, model.SettingDisplayNameSyncEnabled, val); err != nil {
					slog.Error("Display name sync setting save failed", "error_class", "setting_persistence_failed", "error", err)
					safeLocalRedirect(w, r, globalUserLinkingURL(r, userLinkingGuildForRedirect(db, r), "error"), "/bot/admin/users")
					return
				}
				writeAdminMutationAudit(db, r, "save_display_name_sync", "", "", "", val, true, "")
				safeLocalRedirect(w, r, globalUserLinkingURL(r, userLinkingGuildForRedirect(db, r), "display_name_sync_saved"), "/bot/admin/users")
				return
			}
			if r.FormValue("action") == "save_display_name_sync_members" {
				restoreID := strings.TrimSpace(r.FormValue("restore_kitsu_id"))
				msg, ok := saveDisplayNameSyncMembers(db, r)
				writeAdminMutationAudit(db, r, "save_display_name_sync_members", "", "", "", restoreID, ok, "")
				safeLocalRedirect(w, r, globalUserLinkingURL(r, userLinkingGuildForRedirect(db, r), msg), "/bot/admin/users")
				return
			}
			if r.FormValue("action") == "save_global_links" {
				if unlinkID := parseUint(r.FormValue("unlink_user_id")); unlinkID > 0 {
					if user := model.FindUserMapByID(db, unlinkID); user != nil {
						if err := clearGlobalUserLink(db, user); err != nil {
							slog.Error("Global user unlink failed", "error_class", "user_map_write_failed", "user_id", unlinkID, "error", err)
							safeLocalRedirect(w, r, globalUserLinkingURL(r, userLinkingGuildForRedirect(db, r), "error"), "/bot/admin/users")
							return
						}
						writeAdminMutationAudit(db, r, "unlink_global_user", "", "", "", strconv.FormatUint(uint64(unlinkID), 10), true, "")
					}
					safeLocalRedirect(w, r, globalUserLinkingURL(r, userLinkingGuildForRedirect(db, r), "saved"), "/bot/admin/users")
					return
				}
				redirect := saveGlobalUserLinks(db, r)
				writeAdminMutationAudit(db, r, "save_global_links", "", "", "", "", !strings.Contains(redirect, "msg=error"), "")
				safeLocalRedirect(w, r, redirect, "/bot/admin/users")
				return
			}
			id := parseUint(r.FormValue("user_id"))
			action := r.FormValue("action")
			saved := false
			redirectURL := withLang("/bot/admin/users?msg=error", r)
			selectedGuildID := ""
			if action == "remove_global_link" && id > 0 {
				selectedGuildID = userLinkingGuildForRedirect(db, r)
				if user := model.FindUserMapByID(db, id); user != nil {
					if err := clearGlobalUserLink(db, user); err != nil {
						slog.Error("Global user link removal failed", "error_class", "user_map_write_failed", "user_id", id, "error", err)
					} else {
						saved = true
						writeAdminMutationAudit(db, r, "remove_global_link", "", "", "", strconv.FormatUint(uint64(id), 10), true, "")
					}
				}
			} else if action == "save_global_link" {
				saved, redirectURL = saveGlobalUserLink(db, r)
				if saved {
					writeAdminMutationAudit(db, r, "save_global_link", "", "", "", strconv.FormatUint(uint64(id), 10), true, "")
				}
			}
			msg := "error"
			if saved {
				msg = "saved"
			}
			if action == "remove_global_link" {
				redirectURL = globalUserLinkingURL(r, selectedGuildID, msg)
			} else if action == "save_global_link" && !saved && redirectURL != "" {
				separator := "?"
				if strings.Contains(redirectURL, "?") {
					separator = "&"
				}
				redirectURL += separator + "msg=error"
			}
			if redirectURL == "" {
				redirectURL = withLang("/bot/admin/users?msg=error", r)
			}
			safeLocalRedirect(w, r, redirectURL, "/bot/admin/users")
			return
		}
		if r.Method == http.MethodGet && r.URL.Query().Get("legacy") != "1" && r.URL.Query().Get("project") == "" {
			if id := parseUint(r.URL.Query().Get("edit")); id > 0 {
				if user := model.FindUserMapByID(db, id); user != nil {
					renderGlobalUserLinkForm(w, r, db, user)
					return
				}
			}
			renderGlobalUserLinking(w, r, db)
			return
		}
		selectedProjectID := strings.TrimSpace(r.URL.Query().Get("project"))
		if r.Method == http.MethodPost {
			if formProjectID := strings.TrimSpace(r.FormValue("assignment_project_id")); formProjectID != "" {
				selectedProjectID = formProjectID
			}
		}
		projects := model.ListProjects(db)
		project := configuredAssignmentProject(db, selectedProjectID)
		useProjectScoped := project != nil
		activeProjectID := ""
		if project != nil {
			activeProjectID = project.KitsuProjectID
		}
		usersPageURL := withLang("/bot/admin/users", r)
		if activeProjectID != "" {
			usersPageURL += "&project=" + url.QueryEscape(activeProjectID)
		}
		botEmail := botAccountEmail(db)
		kitsuPeople := filterAssignablePersons(ListKitsuPersons(kitsuHostname), botEmail)
		if project != nil && strings.TrimSpace(project.KitsuProjectID) != "" {
			if projectPeople := ListKitsuProjectParticipants(project.KitsuProjectID); len(projectPeople) > 0 {
				kitsuPeople = filterAssignablePersons(projectPeople, botEmail)
			}
		}
		projectUserRows := []model.ProjectUserMap{}
		legacyUserRows := model.ListUserMap(db)
		if useProjectScoped {
			projectUserRows = model.ListProjectUserMaps(db, project.ID)
		}

		if r.Method == http.MethodPost {
			if hasValidationOnlyProject(db) {
				http.Error(w, "validation-only profile is read-only", http.StatusForbidden)
				return
			}
			id := parseUint(r.FormValue("user_id"))
			name := strings.TrimSpace(r.FormValue("kitsu_name"))
			email := strings.TrimSpace(r.FormValue("kitsu_email"))
			discordID := strings.TrimSpace(r.FormValue("discord_id"))
			discordDisplayName := strings.TrimSpace(r.FormValue("discord_display_name"))
			previousName, previousEmail := "", ""
			if id > 0 {
				if useProjectScoped {
					if existing := model.FindProjectUserMapByID(db, id); existing != nil {
						previousName = strings.TrimSpace(existing.KitsuName)
						previousEmail = strings.TrimSpace(existing.KitsuEmail)
					}
				} else {
					if existing := model.FindUserMapByID(db, id); existing != nil {
						previousName = strings.TrimSpace(existing.KitsuName)
						previousEmail = strings.TrimSpace(existing.KitsuEmail)
					}
				}
			}
			redirectMsg := "saved"
			switch r.FormValue("action") {
			case "delete":
				if useProjectScoped {
					model.DeleteProjectUserMapByID(db, id)
					deleteProjectCheckerAssignmentsForUser(db, project.ID, name, email)
				} else {
					model.DeleteUserMapByID(db, id)
					deleteLegacyCheckerAssignmentsForUser(db, name, email)
				}
				writeAdminMutationAudit(db, r, "delete_user_link", activeProjectID, "", "", name, true, "")
			default:
				if name != "" && (discordID == "" || discordIDRegexp.MatchString(discordID)) {
					if useProjectScoped {
						if id > 0 {
							model.UpdateProjectUserMap(db, id, name, email, discordID)
						} else {
							model.UpsertProjectUserMap(db, project.ID, name, email, discordID)
						}
						if previousName != "" {
							syncProjectCheckerAssignmentUserIdentity(db, project.ID, previousName, previousEmail, name, email, discordID)
						}
					} else {
						if id > 0 {
							if err := model.UpdateUserMap(db, id, name, email, discordID); err != nil {
								slog.Error("User map update failed", "error_class", "user_map_write_failed", "user_id", id, "error", err)
								redirectMsg = "error"
							} else if err := model.UpdateUserMapDisplayName(db, id, discordDisplayName); err != nil {
								slog.Error("User map display name update failed", "error_class", "user_map_write_failed", "user_id", id, "error", err)
								redirectMsg = "error"
							}
						} else {
							model.UpsertUserMapWithEmail(db, name, email, discordID)
							var created model.UserMap
							if db.Where("kitsu_name = ?", name).First(&created).Error == nil {
								if err := model.UpdateUserMapDisplayName(db, created.ID, discordDisplayName); err != nil {
									slog.Error("User map display name update failed", "error_class", "user_map_write_failed", "user_id", created.ID, "error", err)
									redirectMsg = "error"
								}
							}
						}
						if previousName != "" && redirectMsg == "saved" {
							syncLegacyCheckerAssignmentUserIdentity(db, previousName, previousEmail, name, email)
						}
					}
					writeAdminMutationAudit(db, r, "save_user_link", activeProjectID, "", "", name, redirectMsg == "saved", "")
				}
			}
			http.Redirect(w, r, usersPageURL+"&msg="+redirectMsg, http.StatusSeeOther)
			return
		}

		if r.Method == http.MethodGet && r.URL.Query().Get("legacy") != "1" && r.URL.Query().Get("project") == "" {
			renderIAUsers(w, r, db)
			return
		}

		editID := parseUint(r.URL.Query().Get("edit"))
		selectedName, selectedEmail, selectedDiscordID, selectedDiscordDisplayName := "", "", "", ""
		if editID > 0 {
			if useProjectScoped {
				if editUser := model.FindProjectUserMapByID(db, editID); editUser != nil {
					selectedName = editUser.KitsuName
					selectedEmail = editUser.KitsuEmail
					selectedDiscordID = editUser.DiscordUserID
				}
			} else {
				if editUser := model.FindUserMapByID(db, editID); editUser != nil {
					selectedName = editUser.KitsuName
					selectedEmail = editUser.KitsuEmail
					selectedDiscordID = editUser.DiscordID
					selectedDiscordDisplayName = editUser.DiscordDisplayName
				}
			}
		}
		personOptions := buildAssignmentPersonOptions(kitsuAssignmentOptions(kitsuPeople), selectedName, selectedEmail, lang)

		var rows strings.Builder
		assignments := buildUnifiedAssignments(projectUserRows, legacyUserRows, useProjectScoped)
		for _, user := range assignments {
			discordID := `<span class="status-pill bad">` + tr(lang, "admin.no_id") + `</span>`
			if strings.TrimSpace(user.DiscordID) != "" {
				discordID = `<code>` + esc(user.DiscordID) + `</code>`
			}
			actionHTML := `<span class="muted">` + tr(lang, "admin.create_a_user_assignment_first") + `</span>`
			if user.RowID > 0 {
				actionHTML = fmt.Sprintf(`<div class="inline-actions"><a class="btn-ghost" href="%s">%s</a><form method="POST" class="delete-form" data-confirm="%s" data-require-text="%s"><input type="hidden" name="action" value="delete"><input type="hidden" name="assignment_project_id" value="%s"><input type="hidden" name="user_id" value="%d"><input type="hidden" name="kitsu_name" value="%s"><input type="hidden" name="kitsu_email" value="%s"><button class="btn-danger" type="submit">%s</button></form></div>`,
					usersPageURL+"&edit="+strconv.FormatUint(uint64(user.RowID), 10), tr(lang, "common.edit"), esc(user.KitsuName), tr(lang, "admin.delete_3"), esc(activeProjectID), user.RowID, esc(user.KitsuName), esc(user.KitsuEmail), tr(lang, "admin.delete_2"))
			}
			rows.WriteString(fmt.Sprintf(`<tr><td>%s</td><td>%s</td><td>%s</td></tr>`,
				esc(user.KitsuName), discordID, actionHTML))
		}
		if rows.Len() == 0 {
			rows.WriteString(`<tr><td colspan="3" class="muted">` + tr(lang, "admin.no_user_assignments_yet") + `</td></tr>`)
		}

		formTitle := tr(lang, "admin.add_user_assignment")
		userID := uint(0)
		if editID > 0 && (selectedName != "" || selectedEmail != "" || selectedDiscordID != "") {
			formTitle = tr(lang, "admin.edit_user_assignment")
			userID = editID
		}
		scopeHint := ""
		selectorCard := ""
		if useProjectScoped {
			scopeHint = `<p class="field-help">` + tr(lang, "admin.currently_editing_production") + `<strong>` + esc(project.Name) + `</strong></p>`
			var projectOptions strings.Builder
			for _, candidate := range projects {
				selected := ""
				if candidate.KitsuProjectID == activeProjectID {
					selected = ` selected`
				}
				projectOptions.WriteString(fmt.Sprintf(`<option value="%s"%s>%s</option>`, esc(candidate.KitsuProjectID), selected, esc(candidate.Name)))
			}
			selectorCard = `<div class="section-card glass"><h3>` + tr(lang, "admin.editing_production") + `</h3><p class="hint">` + tr(lang, "admin.switch_the_production_here_to_edit") + `</p><form method="GET" action="/bot/admin/users"><input type="hidden" name="lang" value="` + esc(lang) + `"><div class="form-grid"><div><label>` + tr(lang, "wizard.production_label") + `</label><select name="project">` + projectOptions.String() + `</select></div></div><div class="button-row"><button type="submit" class="btn">` + tr(lang, "admin.switch_production") + `</button></div></form></div>`
		}
		assignmentActionRow := `<div class="button-row"><a class="btn-ghost" href="` + esc(usersPageURL) + `">` + tr(lang, "common.cancel") + `</a><button type="submit" class="btn">` + tr(lang, "common.save") + `</button></div>`
		body := fmt.Sprintf(`
<div class="section-stack">
  %s
  <form method="POST" class="section-stack" style="margin:0">
    <div class="section-card glass">
      <h3>%s</h3>
      <p class="hint">%s</p>
      %s
      <input type="hidden" name="user_id" value="%d">
      <input type="hidden" name="assignment_project_id" value="%s">
      <input type="hidden" id="kitsuNameInput" name="kitsu_name" value="%s">
      <input type="hidden" id="kitsuEmailInput" name="kitsu_email" value="%s">
      <div class="form-grid">
        <div><label>%s</label><select id="personSelect" onchange="syncPersonSelect()" required>%s</select></div>
        <div><label>%s</label><input type="text" name="discord_id" value="%s" placeholder="123456789012345678"><div class="field-help">%s</div></div>
        <div><label>%s</label><input type="text" name="discord_display_name" value="%s"><div class="field-help">%s</div></div>
      </div>
      %s
    </div>
    <div class="section-card glass"><h3>%s</h3><div class="table-wrap"><table><thead><tr><th>%s</th><th>Discord ID</th><th>%s</th></tr></thead><tbody>%s</tbody></table></div></div>
  </form>
</div>
<script>
function syncPersonSelect(){
  var sel = document.getElementById('personSelect');
  var opt = sel && sel.options ? sel.options[sel.selectedIndex] : null;
  document.getElementById('kitsuNameInput').value = opt ? (opt.getAttribute('data-name') || '') : '';
  document.getElementById('kitsuEmailInput').value = opt ? (opt.getAttribute('data-email') || '') : '';
}
document.addEventListener('DOMContentLoaded', syncPersonSelect);
</script>`,
			selectorCard,
			formTitle,
			tr(lang, "admin.user_mentioned_when_a_task_is"),
			scopeHint,
			userID, esc(activeProjectID), esc(selectedName), esc(selectedEmail),
			tr(lang, "user_linking.kitsu_user"), personOptions,
			tr(lang, "admin.discord_user_id"), esc(selectedDiscordID), tr(lang, "admin.if_empty_the_ui_will_show"),
			tr(lang, "admin.discord_display_name"), esc(selectedDiscordDisplayName), tr(lang, "admin.the_normal_ui_shows_this_name"), assignmentActionRow,
			tr(lang, "admin.current_assignments"), tr(lang, "admin.name"), tr(lang, "admin.actions"), rows.String(),
		)
		fmt.Fprint(w, adminPage(lang, tr(lang, "admin.user_assignment"), r, body))
	}
}

func DriveHandler(db *gorm.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		projectID := strings.TrimSpace(r.FormValue("kitsu_project_id"))
		if projectID == "" {
			http.Error(w, "a connected Production is required", http.StatusBadRequest)
			return
		}
		if model.IsValidationOnlyProject(db, projectID) {
			http.Error(w, "validation-only Production is read-only", http.StatusForbidden)
			return
		}
		storageURL := strings.TrimSpace(r.FormValue("storage_url"))
		if storageURL != "" && !validConfiguredStorageURL(storageURL) {
			http.Error(w, "storage URL must be an absolute HTTP or HTTPS URL", http.StatusBadRequest)
			return
		}
		if err := model.SetProjectStorageURL(db, projectID, storageURL); err != nil {
			target := withLang("/bot/admin/projects?project="+url.QueryEscape(projectID)+"&tab=storage-settings&drive_error=save", r)
			safeLocalRedirect(w, r, target, "/bot/admin/projects")
			return
		}
		if model.GetProjectStorageURL(db, projectID) != storageURL {
			target := withLang("/bot/admin/projects?project="+url.QueryEscape(projectID)+"&tab=storage-settings&drive_error=readback", r)
			safeLocalRedirect(w, r, target, "/bot/admin/projects")
			return
		}
		target := withLang("/bot/admin/projects?project="+url.QueryEscape(projectID)+"&tab=storage-settings&drive_saved=1", r)
		safeLocalRedirect(w, r, target, "/bot/admin/projects")
		return
	}
}

func validConfiguredStorageURL(raw string) bool {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.Contains(raw, "YOUR_FOLDER_ID") {
		return false
	}
	parsed, err := url.Parse(raw)
	return err == nil && parsed.Scheme == "https" && strings.EqualFold(parsed.Host, "drive.google.com") && parsed.User == nil
}

type connectionStatus struct {
	Class string
	Label string
}

func connectionSecretStatus(value, lang string) connectionStatus {
	if strings.TrimSpace(value) == "" {
		return connectionStatus{Class: "warning", Label: tr(lang, "wizard.not_configured")}
	}
	return connectionStatus{Class: "muted", Label: tr(lang, "connections.saved")}
}

const connectionSecretMask = "••••••••••••••••••••"

// connectionValueRow is one compact read-only Connections row: the setting
// name on the left, its current value on the right. A saved secret is only
// ever described as configured.
func connectionValueRow(label, value string, unset bool) string {
	class := "v"
	if unset {
		class = "v is-unset"
	}
	return `<div class="conn-kvrow"><span class="k">` + esc(label) + `</span><span class="` + class + `">` + esc(value) + `</span></div>`
}

// connectionSecretField shows a saved connection secret the way an empty
// password field looks: a read-only mask in a field-shaped box. The secret is
// never rendered, and the box stays non-editable so editing stays in the edit
// view.
func connectionSecretField(label, lang string, configured bool) string {
	body := `<div class="conn-robox is-unset">` + esc(tr(lang, "wizard.not_configured")) + `</div>`
	if configured {
		body = `<div class="conn-robox"><span aria-hidden="true">` + esc(connectionSecretMask) + `</span><span class="sr-only">` + esc(tr(lang, "connections.status_configured")) + `</span></div>`
	}
	return `<div class="conn-secret-field"><span class="conn-field-label">` + esc(label) + `</span>` + body + `</div>`
}

// connectionFieldHead labels an editable connection control and states the
// value that is currently saved, so the saved state stays readable next to
// the control that changes it.
func connectionFieldHead(label, forID, value string, unset bool) string {
	class := "conn-field-state"
	if unset {
		class += " is-unset"
	}
	forAttr := ""
	if forID != "" {
		forAttr = ` for="` + esc(forID) + `"`
	}
	return `<div class="conn-field-head"><label class="conn-field-label"` + forAttr + `>` + esc(label) + `</label><span class="` + class + `">` + esc(value) + `</span></div>`
}

// connectionTokenState is the configured/not-configured wording of a saved
// connection secret.
func connectionTokenState(lang string, configured bool) (string, bool) {
	if configured {
		return tr(lang, "connections.status_configured"), false
	}
	return tr(lang, "wizard.not_configured"), true
}

// discordChannelStateText resolves the saved ops-alert channel ID to a readable
// `#name` from the cached guild channel list, falling back to the ID itself.
func discordChannelStateText(db *gorm.DB, channelID string) string {
	channelID = strings.TrimSpace(channelID)
	if channelID == "" || db == nil {
		return ""
	}
	guildID := strings.TrimSpace(model.GetSetting(db, "discord.guildID"))
	botToken := storedRuntimeDiscordBotToken(db)
	if guildID != "" && botToken != "" {
		if view := guildChannelListCache.view(guildID, botToken); view.hasData() {
			if channels, err := decodeGuildChannelsBody(view.body); err == nil {
				for _, ch := range channels {
					if strings.TrimSpace(ch.ID) != channelID {
						continue
					}
					if name := strings.TrimSpace(ch.Name); name != "" {
						return "#" + name
					}
					break
				}
			}
		}
	}
	return channelID
}

// discordAccountUsername resolves a saved Discord user ID to the Discord
// account username (the handle). It reads the cached member directory and never
// waits on the network; the server display name is deliberately not used.
func discordAccountUsername(db *gorm.DB, userID string) string {
	userID = strings.TrimSpace(userID)
	if userID == "" || db == nil {
		return ""
	}
	guildID := strings.TrimSpace(model.GetSetting(db, "discord.guildID"))
	botToken := storedRuntimeDiscordBotToken(db)
	if guildID == "" || botToken == "" {
		return ""
	}
	members, status, err := cachedGuildMembers(guildID, botToken)
	if err != nil || status != guildDirectoryReady {
		return ""
	}
	for _, member := range members {
		if strings.TrimSpace(member.User.ID) != userID {
			continue
		}
		return strings.TrimSpace(member.User.Username)
	}
	return ""
}

// opsAlertDMUserLabel is the one visible name of a saved DM recipient: the
// Discord username of the linked account, else the linked Kitsu user name, else
// the saved ID so an unresolved recipient is still identifiable. The Discord
// server display name is never shown.
func opsAlertDMUserLabel(db *gorm.DB, userID string) string {
	userID = strings.TrimSpace(userID)
	if userID == "" || db == nil {
		return ""
	}
	if username := discordAccountUsername(db, userID); username != "" {
		return "@" + username
	}
	for _, linked := range model.ListUserMap(db) {
		if strings.TrimSpace(linked.DiscordID) != userID {
			continue
		}
		if name := strings.TrimSpace(linked.KitsuName); name != "" {
			return name
		}
		break
	}
	return userID
}

// discordUserStateText resolves a saved Discord user ID to its visible user
// name, falling back to the ID itself.
func discordUserStateText(db *gorm.DB, userID string) string {
	return opsAlertDMUserLabel(db, userID)
}

func connectionHealthStatus(lang string, configured, healthy bool) connectionStatus {
	if !configured {
		return connectionStatus{Class: "warning", Label: tr(lang, "wizard.not_configured")}
	}
	if healthy {
		return connectionStatus{Class: "ok", Label: tr(lang, "wizard.connected")}
	}
	return connectionStatus{Class: "warn", Label: tr(lang, "status.needs_review")}
}

func connectionSaveLabel(lang string, configured bool) string {
	if configured {
		return tr(lang, "connections.check_connection")
	}
	return tr(lang, "connections.save_connection")
}

func canonicalConnectionHealthStatus(lang string, configured, healthy bool) connectionStatus {
	if !configured {
		return connectionStatus{Class: "warning", Label: tr(lang, "wizard.not_configured")}
	}
	if healthy {
		return connectionStatus{Class: "ok", Label: tr(lang, "wizard.connected")}
	}
	return connectionStatus{Class: "warn", Label: tr(lang, "status.needs_review")}
}

func canonicalConnectionPageStatus(lang string, readiness SharedBotRuntimeReadiness, kitsuHealthy, discordHealthy bool) connectionStatus {
	if !readiness.KitsuConfigured || !readiness.DiscordConfigured {
		return canonicalConnectionHealthStatus(lang, false, false)
	}
	return canonicalConnectionHealthStatus(lang, true, kitsuHealthy && discordHealthy)
}

func canonicalConnectionStatusesWithDiscord(lang string, db *gorm.DB, readiness SharedBotRuntimeReadiness, runtimeHealthy func() bool) (connectionStatus, connectionStatus, DiscordStatusInfo) {
	kitsuHealthy := false
	if runtimeHealthy != nil {
		kitsuHealthy = runtimeHealthy()
	} else {
		kitsuHealthy = cachedAdminKitsuStatus(normalizeKitsuHostname(adminKitsuHostForUI(db))).Authenticated
	}
	botToken := storedRuntimeDiscordBotToken(db)
	discord := checkDiscordStatus(botToken, "")
	discordHealthy := discord.BotValid
	return canonicalConnectionHealthStatus(lang, readiness.KitsuConfigured, kitsuHealthy), canonicalConnectionHealthStatus(lang, readiness.DiscordConfigured, discordHealthy), discord
}

func canonicalConnectionStatuses(lang string, db *gorm.DB, readiness SharedBotRuntimeReadiness, runtimeHealthy func() bool) (connectionStatus, connectionStatus) {
	kitsuHealthy := false
	if runtimeHealthy != nil {
		kitsuHealthy = runtimeHealthy()
	} else {
		kitsuHealthy = cachedAdminKitsuStatus(normalizeKitsuHostname(adminKitsuHostForUI(db))).Authenticated
	}
	discordHealthy := false
	if readiness.DiscordConfigured {
		if observed, ok := probeDiscordHealthy(Stats.Snapshot(), time.Now()); ok {
			discordHealthy = observed
		} else {
			discordHealthy = checkDiscordStatus(storedRuntimeDiscordBotToken(db), "").BotValid
		}
	}
	return canonicalConnectionHealthStatus(lang, readiness.KitsuConfigured, kitsuHealthy), canonicalConnectionHealthStatus(lang, readiness.DiscordConfigured, discordHealthy)
}

func probeDiscordHealthy(stats RuntimeSnapshot, asOf time.Time) (bool, bool) {
	items := stats.APIObservations["discord"]
	if len(items) == 0 || apiObservationIsStale(items, asOf) {
		return false, false
	}
	return items[len(items)-1].Success, true
}

func connectionStatusPill(value connectionStatus) string {
	return `<span class="status-pill ` + esc(value.Class) + `" role="status">` + esc(value.Label) + `</span>`
}

func renderConnectionsPageSafeWithRuntime(w http.ResponseWriter, r *http.Request, db *gorm.DB, runtimeHealthy func() bool) {
	lang := currentLang(r)
	hostRaw := strings.TrimSpace(adminKitsuHostForUI(db))
	host := safeKitsuHostDisplay(hostRaw)
	readinessHost := normalizeKitsuHostname(hostRaw)
	if host == "" {
		host = tr(lang, "wizard.not_configured")
	}
	botToken := storedRuntimeDiscordBotToken(db)
	readiness := sharedBotRuntimeReadiness(db, readinessHost, botToken)
	kitsuStatus, discordStatus, discordInfo := canonicalConnectionStatusesWithDiscord(lang, db, readiness, runtimeHealthy)
	kitsuHealthy := kitsuStatus.Class == "ok"
	discordHealthy := discordStatus.Class == "ok"
	pageStatus := canonicalConnectionPageStatus(lang, readiness, kitsuHealthy, discordHealthy)
	statusClass, statusLabel := pageStatus.Class, pageStatus.Label
	statusHint := tr(lang, "connections.review_the_kitsu_and_discord_bot")
	if !readiness.KitsuConfigured || !readiness.DiscordConfigured {
		statusHint = tr(lang, "admin.configure_the_required_connections")
	} else if !kitsuHealthy || !discordHealthy {
		statusHint = tr(lang, "connections.check_the_kitsu_or_discord_bot")
	}
	if r.URL.Query().Get("legacy") != "1" {
		body := renderConnectionsDisplayBodyWithBotIdentity(lang, r, db, statusHint, statusClass, statusLabel, host, botToken, kitsuHealthy, discordHealthy, discordInfo.BotName, discordInfo.BotID)
		fmt.Fprint(w, adminPage(lang, tr(lang, "connections.title"), r, body))
		return
	}
	body := `<div class="section-card glass connections-card"><div class="page-heading connections-card-header"><div><p class="hint">` + esc(statusHint) + `</p></div><span class="status-pill ` + esc(statusClass) + `" role="status">` + esc(statusLabel) + `</span></div><div class="settings-block connections-section"><h2>` + esc(tr(lang, "connections.kitsu")) + `</h2><dl class="status-list"><dt>` + esc(tr(lang, "connections.host")) + `</dt><dd><code>` + esc(host) + `</code></dd><dt>` + esc(tr(lang, "connections.account")) + `</dt><dd>` + connectionStatusPill(connectionSecretStatus(storedRuntimeKitsuEmail(db), lang)) + `</dd></dl></div><div class="settings-block connections-section"><h2>` + esc(tr(lang, "connections.discord")) + `</h2><dl class="status-list"><dt>Discord Bot Token</dt><dd>` + connectionStatusPill(connectionSecretStatus(botToken, lang)) + `</dd></dl></div><div class="button-row connections-actions"><a class="btn-ghost" href="` + esc(withLang("/bot/admin/bot?edit=1", r)) + `">` + esc(tr(lang, "connections.edit")) + `</a><a class="btn" href="` + esc(withLang("/bot/setup", r)) + `">` + esc(tr(lang, "ia.new_connection")) + `</a></div></div>`
	fmt.Fprint(w, adminPage(lang, tr(lang, "connections.title"), r, body))
}

const discordBotInvitePermissions int64 = (1 << 4) | (1 << 10) | (1 << 11) | (1 << 14) | (1 << 16) | (1 << 34) | (1 << 38)

var botGuildLister = ListBotGuilds

var botGuildChannelLister = ListGuildChannels

// saveOpsAlertChannelSetting validates and persists or clears the ops-alert
// Discord channel ID, writing an HTTP error response and returning false on failure.
func saveOpsAlertChannelSetting(w http.ResponseWriter, lang string, db *gorm.DB, rawChannelID string) bool {
	channelID := strings.TrimSpace(rawChannelID)
	if channelID != "" && !isDiscordSnowflake(channelID) {
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprint(w, renderKitsuConnectionError(lang, tr(lang, "connections.ops_alert_channel_invalid")))
		return false
	}
	if channelID == "" {
		if err := model.DeleteSettingWithError(db, AppOpsAlertChannelIDSettingKey); err != nil {
			slog.Warn("Ops alert channel delete failed", "error_class", "setting_persistence_failed")
			w.WriteHeader(http.StatusInternalServerError)
			fmt.Fprint(w, renderKitsuConnectionError(lang, tr(lang, "common.could_not_save")))
			return false
		}
		return true
	}
	if err := model.SetSettingWithError(db, AppOpsAlertChannelIDSettingKey, channelID); err != nil {
		slog.Warn("Ops alert channel save failed", "error_class", "setting_persistence_failed")
		w.WriteHeader(http.StatusInternalServerError)
		fmt.Fprint(w, renderKitsuConnectionError(lang, tr(lang, "common.could_not_save")))
		return false
	}
	return true
}

func renderOpsAlertChannelDisplayRow(lang string, db *gorm.DB) string {
	channelID := AppOpsAlertChannelID(db)
	value := discordChannelStateText(db, channelID)
	if value == "" {
		return connectionValueRow(tr(lang, "connections.ops_alert_channel"), tr(lang, "wizard.not_configured"), true)
	}
	return connectionValueRow(tr(lang, "connections.ops_alert_channel"), value, false)
}

// opsAlertChannelChoices returns the channels an operator can pick as the ops
// alert destination. The live guild channel list is preferred; when Discord
// cannot be read, the last snapshot the channel cache holds still fills the
// control, so the field is always a selection instead of free text.
func opsAlertChannelChoices(db *gorm.DB, discordConfigured, discordHealthy bool) []DiscordGuildChannel {
	if db == nil {
		return nil
	}
	savedGuildID := strings.TrimSpace(model.GetSetting(db, "discord.guildID"))
	botToken := storedRuntimeDiscordBotToken(db)
	if savedGuildID == "" || botToken == "" {
		return nil
	}
	if discordConfigured && discordHealthy {
		channels, err := botGuildChannelLister(savedGuildID, botToken)
		if err == nil {
			return channels
		}
		slog.Warn("Discord ops alert channel list fetch failed", "error_class", connectionErrorClass(err), "err", err)
	}
	if view := guildChannelListCache.view(savedGuildID, botToken); view.hasData() {
		if channels, err := decodeGuildChannelsBody(view.body); err == nil {
			return channels
		}
	}
	return nil
}

// renderOpsAlertChannelField renders the ops alert channel as a selection of
// the guild's text channels, matching the DM recipient control: choosing a
// channel saves it, and clearing it saves "not configured".
func renderOpsAlertChannelField(lang string, db *gorm.DB, discordConfigured, discordHealthy bool) string {
	savedChannelID := AppOpsAlertChannelID(db)
	var options strings.Builder
	options.WriteString(`<option value="">` + esc(tr(lang, "wizard.not_configured")) + `</option>`)
	foundSelected := false
	selectable := 0
	for _, ch := range opsAlertChannelChoices(db, discordConfigured, discordHealthy) {
		if ch.Type != 0 && ch.Type != 5 {
			continue
		}
		cid := strings.TrimSpace(ch.ID)
		if cid == "" {
			continue
		}
		selectable++
		sel := ""
		if cid == savedChannelID {
			sel = " selected"
			foundSelected = true
		}
		label := strings.TrimSpace(ch.Name)
		if label == "" {
			label = cid
		} else {
			label = "#" + label + " (" + cid + ")"
		}
		options.WriteString(`<option value="` + esc(cid) + `"` + sel + `>` + esc(label) + `</option>`)
	}
	if savedChannelID != "" && !foundSelected {
		options.WriteString(`<option value="` + esc(savedChannelID) + `" selected>` + esc(savedChannelID) + `</option>`)
	}
	note := ""
	if selectable == 0 && savedChannelID == "" {
		note = `<p class="conn-note" role="status">` + esc(tr(lang, "connections.ops_alert_channel_unavailable")) + `</p>`
	}
	return `<div class="connection-form-field">` + opsAlertChannelHead(lang, db, savedChannelID) +
		`<select id="ops-alert-channel-id" name="app_ops_alert_channel_id" onchange="this.form.submit()">` + options.String() + `</select>` + note + `</div>`
}

// opsAlertChannelHead states the saved ops-alert channel above its control.
func opsAlertChannelHead(lang string, db *gorm.DB, channelID string) string {
	value := discordChannelStateText(db, channelID)
	if value == "" {
		return connectionFieldHead(tr(lang, "connections.ops_alert_channel"), "ops-alert-channel-id", tr(lang, "wizard.not_configured"), true)
	}
	return connectionFieldHead(tr(lang, "connections.ops_alert_channel"), "ops-alert-channel-id", value, false)
}

// saveOpsAlertDMUserSetting validates and persists or clears the ops-alert
// Discord DM recipient user ID, writing an HTTP error response and returning
// false on failure.
func saveOpsAlertDMUserSetting(w http.ResponseWriter, lang string, db *gorm.DB, rawUserID string) bool {
	userID := strings.TrimSpace(rawUserID)
	if userID != "" && !isDiscordSnowflake(userID) {
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprint(w, renderKitsuConnectionError(lang, tr(lang, "connections.ops_alert_dm_user_invalid")))
		return false
	}
	if userID == "" {
		if err := model.DeleteSettingWithError(db, AppOpsAlertDMUserIDSettingKey); err != nil {
			slog.Warn("Ops alert DM user delete failed", "error_class", "setting_persistence_failed")
			w.WriteHeader(http.StatusInternalServerError)
			fmt.Fprint(w, renderKitsuConnectionError(lang, tr(lang, "common.could_not_save")))
			return false
		}
		return true
	}
	if err := model.SetSettingWithError(db, AppOpsAlertDMUserIDSettingKey, userID); err != nil {
		slog.Warn("Ops alert DM user save failed", "error_class", "setting_persistence_failed")
		w.WriteHeader(http.StatusInternalServerError)
		fmt.Fprint(w, renderKitsuConnectionError(lang, tr(lang, "common.could_not_save")))
		return false
	}
	return true
}

func renderOpsAlertDMUserDisplayRow(lang string, db *gorm.DB) string {
	userID := AppOpsAlertDMUserID(db)
	value := discordUserStateText(db, userID)
	if value == "" {
		return connectionValueRow(tr(lang, "connections.ops_alert_dm_user"), tr(lang, "wizard.not_configured"), true)
	}
	return connectionValueRow(tr(lang, "connections.ops_alert_dm_user"), value, false)
}

func renderOpsAlertDMUserField(lang string, db *gorm.DB) string {
	savedUserID := AppOpsAlertDMUserID(db)
	if db != nil {
		type dmUserOption struct {
			id    string
			label string
		}
		users := filterAssignableUsers(model.ListUserMap(db), botAccountEmail(db))
		seen := make(map[string]bool, len(users))
		opts := make([]dmUserOption, 0, len(users))
		for _, u := range users {
			did := strings.TrimSpace(u.DiscordID)
			if did == "" || seen[did] {
				continue
			}
			seen[did] = true
			label := opsAlertDMUserLabel(db, did)
			opts = append(opts, dmUserOption{id: did, label: label})
		}
		if len(opts) > 0 {
			var options strings.Builder
			options.WriteString(`<option value="">` + esc(tr(lang, "wizard.not_configured")) + `</option>`)
			foundSelected := false
			for _, opt := range opts {
				sel := ""
				if opt.id == savedUserID {
					sel = " selected"
					foundSelected = true
				}
				options.WriteString(`<option value="` + esc(opt.id) + `"` + sel + `>` + esc(opt.label) + `</option>`)
			}
			if savedUserID != "" && !foundSelected {
				options.WriteString(`<option value="` + esc(savedUserID) + `" selected>` + esc(savedUserID) + `</option>`)
			}
			return `<div class="connection-form-field">` + opsAlertDMUserHead(lang, db, savedUserID) +
				`<select id="ops-alert-dm-user-id" name="app_ops_alert_dm_user_id" onchange="this.form.submit()">` + options.String() + `</select></div>`
		}
	}
	return `<div class="connection-form-field">` + opsAlertDMUserHead(lang, db, savedUserID) +
		`<input id="ops-alert-dm-user-id" type="text" name="app_ops_alert_dm_user_id" value="` + esc(savedUserID) + `" autocomplete="off" spellcheck="false"></div>`
}

// opsAlertDMUserHead states the saved DM recipient above its control.
func opsAlertDMUserHead(lang string, db *gorm.DB, userID string) string {
	value := discordUserStateText(db, userID)
	if value == "" {
		return connectionFieldHead(tr(lang, "connections.ops_alert_dm_user"), "ops-alert-dm-user-id", tr(lang, "wizard.not_configured"), true)
	}
	return connectionFieldHead(tr(lang, "connections.ops_alert_dm_user"), "ops-alert-dm-user-id", value, false)
}

func discordBotInviteURL(botID string) string {
	botID = strings.TrimSpace(botID)
	if !isDiscordSnowflake(botID) {
		return ""
	}
	return "https://discord.com/oauth2/authorize?client_id=" + url.QueryEscape(botID) + "&permissions=" + strconv.FormatInt(discordBotInvitePermissions, 10) + "&scope=bot"
}

func renderDiscordInviteBlock(lang, botID string) string {
	inviteURL := discordBotInviteURL(botID)
	if inviteURL == "" {
		return ""
	}
	// The localized permission sentence is "label: list". The disclosure
	// summary carries the label and the body carries the list, so the label is
	// not repeated. Split on either colon form so every locale is covered.
	permsLabel := tr(lang, "admin.required_permissions_manage_channels_view_channe")
	permsList := permsLabel
	for _, sep := range []string{": ", "："} {
		if label, list, ok := strings.Cut(permsLabel, sep); ok {
			permsLabel, permsList = strings.TrimSpace(label), strings.TrimSpace(list)
			break
		}
	}
	copyLabel := t(lang, "Bot招待URLをコピー", "Copy Bot invite URL")
	return `<div class="conn-invite-block">` +
		`<div class="conn-field-label">` + esc(tr(lang, "admin.bot_invite_url")) + `</div>` +
		`<div class="conn-invite-line">` +
		`<a class="conn-invite-link" href="` + esc(inviteURL) + `" target="_blank" rel="noopener noreferrer" title="` + esc(inviteURL) + `">` + esc(inviteURL) + `</a>` +
		`<button type="button" class="btn-ghost conn-copy-btn" data-copy-value="` + esc(inviteURL) + `" data-copied-label="` + esc(tr(lang, "production.copied")) + `" data-copy-failed-label="` + esc(tr(lang, "production.copy_unavailable")) + `" aria-label="` + esc(copyLabel) + `">` + esc(tr(lang, "production.copy")) + `</button>` +
		`</div>` +
		`<details class="conn-invite-perms"><summary>` + esc(permsLabel) + ` <span class="chev">▸</span></summary>` +
		`<p class="conn-note">` + esc(permsList) + `</p></details></div>` +
		`<script>(function(){var buttons=document.querySelectorAll('.conn-copy-btn');buttons.forEach(function(button){button.addEventListener('click',async function(){var value=button.getAttribute('data-copy-value')||'';var copied=false;try{if(navigator.clipboard&&navigator.clipboard.writeText){await navigator.clipboard.writeText(value);copied=true}else{var field=document.createElement('textarea');field.value=value;field.setAttribute('readonly','');field.style.position='fixed';field.style.opacity='0';document.body.appendChild(field);field.select();try{copied=document.execCommand('copy')}finally{field.remove()}}}catch(_){}var label=copied?button.getAttribute('data-copied-label'):button.getAttribute('data-copy-failed-label');button.textContent=label;button.setAttribute('aria-label',label)})})})();</script>`
}

func renderDiscordGuildField(lang string, db *gorm.DB, discordConfigured, discordHealthy bool) string {
	if !discordConfigured || !discordHealthy {
		return ""
	}
	botToken := storedRuntimeDiscordBotToken(db)
	savedGuildID := ""
	if db != nil {
		savedGuildID = strings.TrimSpace(model.GetSetting(db, "discord.guildID"))
	}
	guilds, err := botGuildLister(botToken)
	if err != nil {
		slog.Warn("Discord bot guild list fetch failed", "error_class", connectionErrorClass(err), "err", err)
		return `<div class="connection-form-field" style="margin-top:10px;">` +
			`<label class="conn-field-label" for="discord-guild-id">` + esc(tr(lang, "admin.discord_server_id")) + `</label>` +
			`<input id="discord-guild-id" type="text" name="discord_guild_id" value="` + esc(savedGuildID) + `" autocomplete="off" spellcheck="false">` +
			`<p class="conn-note">` + esc(tr(lang, "admin.could_not_fetch_the_bot_s")) + `</p></div>`
	}
	selectedID := savedGuildID
	if selectedID == "" && len(guilds) == 1 {
		selectedID = strings.TrimSpace(guilds[0].ID)
	}
	var options strings.Builder
	options.WriteString(`<option value="">` + esc(tr(lang, "admin.select_a_server")) + `</option>`)
	foundSelected := false
	for _, g := range guilds {
		gid := strings.TrimSpace(g.ID)
		if gid == "" {
			continue
		}
		sel := ""
		if gid == selectedID {
			sel = " selected"
			foundSelected = true
		}
		label := strings.TrimSpace(g.Name)
		if label == "" {
			label = gid
		} else {
			label = label + " (" + gid + ")"
		}
		options.WriteString(`<option value="` + esc(gid) + `"` + sel + `>` + esc(label) + `</option>`)
	}
	if selectedID != "" && !foundSelected {
		options.WriteString(`<option value="` + esc(selectedID) + `" selected>` + esc(selectedID) + `</option>`)
	}
	return `<div class="connection-form-field" style="margin-top:10px;">` +
		`<label class="conn-field-label" for="discord-guild-id">` + esc(tr(lang, "admin.discord_server")) + `</label>` +
		`<select id="discord-guild-id" name="discord_guild_id">` + options.String() + `</select></div>`
}

type publicRouteState struct {
	ConfiguredURL string
	ObservedURL   string
	LastPingAt    time.Time
	HasPing       bool
	URLMismatch   bool
	NeedsRoute    bool
}

func evaluatePublicRouteState(db *gorm.DB) publicRouteState {
	state := publicRouteState{
		ConfiguredURL: strings.TrimRight(AppExternalURL(db), "/"),
		ObservedURL:   strings.TrimRight(AppObservedPublicURL(db), "/"),
		NeedsRoute:    AppOperationPattern(db) != OperationPatternInternal,
	}
	state.LastPingAt, state.HasPing = DiscordInteractionsLastPingAt(db)
	if state.ConfiguredURL != "" && state.ObservedURL != "" {
		state.URLMismatch = !strings.EqualFold(state.ConfiguredURL, state.ObservedURL)
	}
	return state
}

func renderDiscordButtonReceiverStatusRows(lang string, db *gorm.DB) string {
	if AppOperationPattern(db) == OperationPatternInternal {
		return `<p class="conn-note" style="margin-top:0;">` + esc(tr(lang, "admin.button_receiver_disabled_internal_operation")) + `</p>`
	}
	state := evaluatePublicRouteState(db)
	receiverLine := tr(lang, "admin.button_receiver_not_configured")
	if DiscordApplicationPublicKey(db) != "" {
		receiverLine = tr(lang, "admin.button_receiver_configured")
	}
	portalLine := tr(lang, "admin.portal_check_not_confirmed")
	if state.HasPing {
		ts := state.LastPingAt.Format("2006-01-02 15:04")
		portalLine = t(lang, "ポータルの確認：確認済み（"+ts+"）", "Portal check: confirmed ("+ts+")")
	}
	configuredLabel := state.ConfiguredURL
	if configuredLabel == "" {
		configuredLabel = tr(lang, "admin.not_set")
	}
	observedLabel := state.ObservedURL
	if observedLabel == "" {
		observedLabel = tr(lang, "admin.not_observed")
	}
	routeLine := tr(lang, "admin.configured_url") + configuredLabel + tr(lang, "admin.observed_url") + observedLabel
	if state.URLMismatch {
		routeLine += tr(lang, "admin.mismatch")
	}
	sep := tr(lang, "admin.text")
	return `<p class="conn-note" style="margin-top:0;">` + esc(receiverLine+sep+portalLine) + `</p>` +
		`<p class="conn-note" style="margin-top:4px;">` + esc(routeLine) + `</p>`
}

func renderDiscordButtonReceiverSection(lang string, r *http.Request, db *gorm.DB, edit bool) string {
	heading := `<div class="page-heading connections-card-header"><h2>` + esc(tr(lang, "admin.button_receiver")) + `</h2></div>`
	statusRow := renderDiscordButtonReceiverStatusRows(lang, db)
	if !edit || AppOperationPattern(db) == OperationPatternInternal {
		return `<section class="section-card glass connections-card connections-receiver-section" id="button-receiver-section">` + heading + statusRow + `</section>`
	}
	appExternalURLValue := AppExternalURL(db)
	if appExternalURLValue == "" {
		appExternalURLValue = AppObservedPublicURL(db)
	}
	return `<section class="section-card glass connections-card connections-receiver-section" id="button-receiver-section">` + heading + statusRow +
		`<form method="POST" id="discord-receiver-form" class="connection-save-form"><input type="hidden" name="action" value="save_discord_receiver">` +
		`<div class="connections-receiver-fields-grid">` +
		`<div class="connection-form-field"><label class="conn-field-label" for="discord-application-public-key">Public Key</label><input id="discord-application-public-key" type="text" name="application_public_key" value="` + esc(DiscordApplicationPublicKey(db)) + `" autocomplete="off" spellcheck="false"></div>` +
		`<div class="connection-form-field"><label class="conn-field-label" for="discord-app-external-url">` + esc(tr(lang, "admin.kitsusync_public_url")) + `</label><input id="discord-app-external-url" type="text" name="app_external_url" value="` + esc(appExternalURLValue) + `" autocomplete="off" spellcheck="false"></div>` +
		`</div>` +
		`<div class="connection-form-field"><label class="conn-field-label">Interactions Endpoint URL</label><div class="hostrow"><code class="hostval">` + esc(discordInteractionsEndpointURL(db, r)) + `</code></div></div>` +
		`<details class="connection-advanced-details"><summary><span>` + esc(tr(lang, "admin.how_to_configure")) + `</span><span class="chev">▸</span></summary>` +
		`<p class="conn-note">` + esc(tr(lang, "admin.the_public_key_is_in_discord")) + `</p></details>` +
		`<div class="button-row connections-actions conn-card-actions"><button id="discord-receiver-save" type="submit" class="btn">` + esc(tr(lang, "admin.save_receiver")) + `</button></div>` +
		`</form></section>`
}

func requestEffectiveSchemeAndHost(r *http.Request) (string, string) {
	if r == nil {
		return "", ""
	}
	scheme := strings.ToLower(strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Proto"), ",")[0]))
	if scheme == "" {
		if r.TLS != nil {
			scheme = "https"
		} else {
			scheme = "http"
		}
	}
	host := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Host"), ",")[0])
	if host == "" {
		host = strings.TrimSpace(r.Host)
	}
	return scheme, host
}

func isPublicLookingHost(host string) bool {
	hostname := strings.TrimSpace(host)
	if hostname == "" {
		return false
	}
	if h, _, err := net.SplitHostPort(hostname); err == nil {
		hostname = h
	} else {
		hostname = strings.TrimPrefix(hostname, "[")
		hostname = strings.TrimSuffix(hostname, "]")
	}
	hostname = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(hostname), "."))
	if hostname == "" {
		return false
	}
	if ip := net.ParseIP(hostname); ip != nil {
		return !ip.IsLoopback() && !ip.IsPrivate() && !ip.IsLinkLocalUnicast() && !ip.IsLinkLocalMulticast() && !ip.IsUnspecified() && !ip.IsMulticast()
	}
	if hostname == "localhost" || strings.HasSuffix(hostname, ".localhost") || strings.HasSuffix(hostname, ".ts.net") || strings.HasSuffix(hostname, ".local") {
		return false
	}
	return true
}

// ObservePublicURLFromRequest records `<scheme>://<host>` in app.observed_public_url
// when the request's effective host is public-looking. Non-public hosts never
// overwrite a stored value, and persistence errors are ignored.
func ObservePublicURLFromRequest(db *gorm.DB, r *http.Request) {
	if db == nil || r == nil {
		return
	}
	scheme, host := requestEffectiveSchemeAndHost(r)
	if scheme == "" || host == "" || !isPublicLookingHost(host) {
		return
	}
	observed := scheme + "://" + host
	if AppObservedPublicURL(db) == observed {
		return
	}
	_ = model.SetSettingWithError(db, AppObservedPublicURLSettingKey, observed)
}

// ObservePublicURLMiddleware records the observed public URL on admin requests
// before delegating to next.
func ObservePublicURLMiddleware(db *gorm.DB, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ObservePublicURLFromRequest(db, r)
		next(w, r)
	}
}

func discordInteractionsEndpointURL(db *gorm.DB, r *http.Request) string {
	if ext := strings.TrimRight(AppExternalURL(db), "/"); ext != "" {
		return ext + "/interactions"
	}
	if obs := strings.TrimRight(AppObservedPublicURL(db), "/"); obs != "" {
		return obs + "/interactions"
	}
	scheme, host := requestEffectiveSchemeAndHost(r)
	if host == "" {
		return "/interactions"
	}
	return scheme + "://" + host + "/interactions"
}

func renderConnectionsDisplayBodyWithHealthRaw(lang string, r *http.Request, db *gorm.DB, statusHint, statusClass, statusLabel, host, botToken string, kitsuHealthy, discordHealthy bool) string {
	return renderConnectionsDisplayBodyWithBotIdentity(lang, r, db, statusHint, statusClass, statusLabel, host, botToken, kitsuHealthy, discordHealthy, "", "")
}

// discordStatusNoteRow is the supporting sentence under the Discord status
// badge. It is empty while the badge already states the state as it is, so a
// healthy connection is not described twice.
func discordStatusNoteRow(lang string, configured, healthy bool) string {
	note := ""
	switch {
	case !configured:
		note = tr(lang, "connections.bot_token_is_not_configured_yet")
	case !healthy:
		note = tr(lang, "connections.check_the_discord_bot_connection")
	}
	if note == "" {
		return ""
	}
	return `<p class="conn-note conn-status-note">` + esc(note) + `</p>`
}

func renderConnectionsDisplayBodyWithBotIdentity(lang string, r *http.Request, db *gorm.DB, statusHint, statusClass, statusLabel, host, botToken string, kitsuHealthy, discordHealthy bool, botUsername, botID string) string {
	kitsuConfigured := strings.TrimSpace(StoredRuntimeKitsuToken(db)) != ""
	discordConfigured := strings.TrimSpace(botToken) != ""
	kitsuStatus := canonicalConnectionHealthStatus(lang, kitsuConfigured, kitsuHealthy)
	discordStatus := canonicalConnectionHealthStatus(lang, discordConfigured, discordHealthy)
	editURL := withLang("/bot/admin/bot?edit=1", r)
	linkURL := host
	apiBaseURL := ""
	if db != nil {
		if pub := strings.TrimSpace(PublicKitsuURL(db)); pub != "" {
			linkURL = pub
		}
		apiBaseURL = strings.TrimSpace(model.GetSetting(db, KitsuAPIBaseURLSettingKey))
	}
	if strings.TrimSpace(linkURL) == "" {
		linkURL = tr(lang, "wizard.not_configured")
	}
	endpointModeLabel := tr(lang, "connections.automatic")
	apiBaseRow := ""
	if apiBaseURL != "" {
		apiBaseRow = `<label class="conn-field-label">` + esc(tr(lang, "connections.api_base_url")) + `</label><div class="hostrow"><span class="hostval">` + esc(apiBaseURL) + `</span></div>`
	}
	discordNoteRow := discordStatusNoteRow(lang, discordConfigured, discordHealthy)
	botIdentityRow := ""
	if discordConfigured && discordHealthy && strings.TrimSpace(botUsername) != "" && strings.TrimSpace(botID) != "" {
		botIdentityRow = connectionValueRow(tr(lang, "connections.bot"), strings.TrimSpace(botUsername)+" ("+strings.TrimSpace(botID)+")", false)
	}
	inviteBlock := ""
	if discordConfigured && discordHealthy {
		inviteBlock = renderDiscordInviteBlock(lang, botID)
	}
	commentsDegradedRow := ""
	if db != nil {
		if commentsErr := strings.TrimSpace(model.GetSetting(db, RuntimeKitsuCommentsErrorSettingKey)); commentsErr != "" {
			commentsDegradedRow = `<p class="conn-note" style="color:var(--warning,#f59e0b);" role="status">` + esc(botTokenCommentsDegradedMessage(lang, commentsErr)) + `</p>`
		}
	}
	backupUnitNote := `<p class="conn-note" data-backup-unit-note style="margin-top:12px;">` + esc(tr(lang, "connections.backup_unit_back_up_the_sqlite")) + `</p>`
	return `<div class="connections-summary-grid">` +
		`<section class="section-card glass connections-card"><div class="page-heading connections-card-header"><h2>` + esc(tr(lang, "connections.kitsu")) + `</h2><span class="status-pill ` + esc(kitsuStatus.Class) + `" role="status">` + esc(kitsuStatus.Label) + `</span></div>` +
		connectionSecretField(tr(lang, "connections.kitsu_bot_api_token"), lang, kitsuConfigured) + commentsDegradedRow +
		`<label class="conn-field-label">` + esc(tr(lang, "connections.kitsu_address_your_team_opens")) + `</label>` +
		`<div class="hostrow"><span class="hostval">` + esc(linkURL) + `</span></div>` +
		`<p class="conn-note">` + esc(tr(lang, "connections.used_for_links_and_card_images")) + `</p>` +
		`<details class="connection-advanced-details"><summary><span>` + esc(tr(lang, "ia.advanced")) + `</span><span class="v">` + esc(tr(lang, "connections.api_endpoint")) + esc(endpointModeLabel) + ` <span class="chev">▸</span></span></summary>` +
		`<div style="margin-top:10px;"><label class="conn-field-label">` + esc(tr(lang, "connections.kitsu_endpoint_for_api")) + `</label><div class="hostrow"><span class="hostval">` + esc(host) + `</span></div>` + apiBaseRow + `</div></details></section>` +
		`<section class="section-card glass connections-card"><div class="page-heading connections-card-header"><h2>` + esc(tr(lang, "connections.discord")) + `</h2><span class="status-pill ` + esc(discordStatus.Class) + `" role="status">` + esc(discordStatus.Label) + `</span></div>` +
		discordNoteRow +
		connectionSecretField(tr(lang, "connections.discord_bot_token"), lang, discordConfigured) +
		renderOpsAlertChannelDisplayRow(lang, db) +
		renderOpsAlertDMUserDisplayRow(lang, db) + botIdentityRow + inviteBlock + `</section>` +
		`</div>` + renderDiscordButtonReceiverSection(lang, r, db, false) + backupUnitNote +
		`<div class="button-row connections-actions"><a class="btn" href="` + esc(editURL) + `">` + esc(tr(lang, "connections.edit_connection_settings")) + `</a><a class="btn-ghost" href="` + esc(withLang("/bot/admin/projects", r)) + `">` + esc(tr(lang, "production.unconnected.back")) + `</a></div>` +
		renderConnectionsSubpageCards(lang, r)
}

func renderConnectionsSubpageCards(lang string, r *http.Request) string {
	cards := []struct {
		title, desc, href, action string
	}{
		{
			title:  tr(lang, "common.task_statuses"),
			desc:   tr(lang, "connections.assign_kitsu_task_statuses_to_waiting"),
			href:   withLang("/bot/admin/bot/statuses", r),
			action: tr(lang, "connections.open_task_statuses"),
		},
		{
			title:  tr(lang, "connections.handoff_wiring"),
			desc:   tr(lang, "connections.configure_default_handoff_wiring_between_task"),
			href:   withLang("/bot/admin/bot/wiring", r),
			action: tr(lang, "connections.open_handoff_wiring"),
		},
	}
	var b strings.Builder
	b.WriteString(`<div class="section-stack" style="margin-top:24px;">`)
	for _, card := range cards {
		b.WriteString(`<section class="section-card glass"><div class="page-heading"><div><h2>` + esc(card.title) + `</h2><p class="hint">` + esc(card.desc) + `</p></div><div class="button-row"><a class="btn" href="` + esc(card.href) + `">` + esc(card.action) + `</a></div></div></section>`)
	}
	b.WriteString(`</div>`)
	return b.String()
}

func renderConnectionsDisplayBodyWithHealth(lang string, r *http.Request, db *gorm.DB, statusHint, statusClass, statusLabel, host, botToken string, kitsuHealthy, discordHealthy bool) string {
	return renderConnectionsDisplayBodyWithHealthRaw(lang, r, db, statusHint, statusClass, statusLabel, host, botToken, kitsuHealthy, discordHealthy)
}

func renderConnectionsEditFormWithIdentityRows(lang string, r *http.Request, db *gorm.DB, statusHint, statusClass, statusLabel, runtimeHost string, kitsuHealthy, discordHealthy bool, discordBotName string) string {
	externalURL := ExternalKitsuURL(db)
	return renderConnectionsEditFormWithExternalURLStateAndBotID(lang, r, db, statusHint, statusClass, statusLabel, runtimeHost, kitsuHealthy, discordHealthy, discordBotName, "", externalURL, externalURL, "")
}

func renderConnectionsEditFormWithExternalURLState(lang string, r *http.Request, db *gorm.DB, statusHint, statusClass, statusLabel, runtimeHost string, kitsuHealthy, discordHealthy bool, discordBotName, externalURLDraft, externalURLInitialValue, externalURLSaveError string) string {
	return renderConnectionsEditFormWithExternalURLStateAndBotID(lang, r, db, statusHint, statusClass, statusLabel, runtimeHost, kitsuHealthy, discordHealthy, discordBotName, "", externalURLDraft, externalURLInitialValue, externalURLSaveError)
}

func renderConnectionsEditFormWithExternalURLStateAndBotID(lang string, r *http.Request, db *gorm.DB, statusHint, statusClass, statusLabel, runtimeHost string, kitsuHealthy, discordHealthy bool, discordBotName, discordBotID, externalURLDraft, externalURLInitialValue, externalURLSaveError string) string {
	resolvedHost := safeKitsuHostDisplay(runtimeHost)
	displayHost := resolvedHost
	if displayHost == "" {
		displayHost = tr(lang, "wizard.not_configured")
	}
	notice := ""
	if r.URL.Query().Get("msg") == "kitsu_bot_saved" {
		notice = `<div class="notice notice-success" role="status">` + esc(tr(lang, "connections.kitsu_connection_saved")) + `</div>`
	} else if r.URL.Query().Get("msg") == "kitsu_bot_saved_comments_degraded" {
		commentsErr := ""
		if db != nil {
			commentsErr = strings.TrimSpace(model.GetSetting(db, RuntimeKitsuCommentsErrorSettingKey))
		}
		notice = `<div class="notice notice-warning" role="status">` + esc(tr(lang, "connections.kitsu_connection_saved")) + ` ` + esc(botTokenCommentsDegradedMessage(lang, commentsErr)) + `</div>`
	} else if r.URL.Query().Get("msg") == "discord_saved" {
		notice = `<div class="notice notice-success" role="status">` + esc(tr(lang, "connections.discord_bot_connection_saved")) + `</div>`
	} else if r.URL.Query().Get("msg") == "external_kitsu_url_saved" {
		notice = `<div class="notice notice-success" role="status">` + esc(tr(lang, "connections.external_kitsu_url_saved")) + `</div>`
	} else if r.URL.Query().Get("msg") == "operation_pattern_saved" {
		notice = `<div class="notice notice-success" role="status">` + esc(tr(lang, "connections.operation_pattern_saved")) + `</div>`
	} else if r.URL.Query().Get("msg") == "discord_receiver_saved" {
		notice = `<div class="notice notice-success" role="status">` + esc(tr(lang, "connections.button_receiver_settings_saved")) + `</div>`
	} else if r.URL.Query().Get("msg") == "ops_alert_channel_saved" {
		notice = `<div class="notice notice-success" role="status">` + esc(tr(lang, "connections.ops_alert_channel_saved")) + `</div>`
	} else if r.URL.Query().Get("msg") == "ops_alert_dm_user_saved" {
		notice = `<div class="notice notice-success" role="status">` + esc(tr(lang, "connections.ops_alert_dm_user_saved")) + `</div>`
	}
	kitsuConfigured := strings.TrimSpace(StoredRuntimeKitsuToken(db)) != ""
	discordConfigured := strings.TrimSpace(storedRuntimeDiscordBotToken(db)) != ""
	kitsuStatus := connectionHealthStatus(lang, kitsuConfigured, kitsuHealthy)
	discordStatus := connectionHealthStatus(lang, discordConfigured, discordHealthy)
	identity := strings.TrimSpace(discordBotName)
	if identity == "" {
		identity = tr(lang, "connections.not_detected")
	}
	effectiveURL := PublicKitsuURL(db)
	checkLink := ""
	if effectiveURL != "" {
		checkLink = `<a class="btn-ghost" href="` + esc(effectiveURL) + `" target="_blank" rel="noopener noreferrer">` + esc(tr(lang, "connections.check_link")) + `</a>`
	}
	apiBaseURL := ""
	if db != nil {
		apiBaseURL = strings.TrimSpace(model.GetSetting(db, KitsuAPIBaseURLSettingKey))
	}
	externalURLSaveDisabled := ""
	if externalURLDraft == externalURLInitialValue {
		externalURLSaveDisabled = " disabled"
	}
	externalURLField := `<div class="connection-form-field"><label class="conn-field-label" for="kitsu-external-url">` + esc(tr(lang, "connections.kitsu_address_your_team_opens")) + `</label><div class="connection-external-url-controls"><input id="kitsu-external-url" type="url" name="kitsu_external_url" form="external-kitsu-url-form" value="` + esc(externalURLDraft) + `" data-initial-value="` + esc(externalURLInitialValue) + `" aria-describedby="external-kitsu-url-help` + func() string {
		if externalURLSaveError != "" {
			return ` external-kitsu-url-error`
		}
		return ""
	}() + `">` + checkLink + `<button id="save-external-kitsu-url" type="submit" form="external-kitsu-url-form" class="btn sm"` + externalURLSaveDisabled + `>` + esc(tr(lang, "common.save")) + `</button></div><p id="external-kitsu-url-help" class="conn-note">` + esc(tr(lang, "connections.used_for_links_and_card_images")) + `</p>` + func() string {
		if externalURLSaveError == "" {
			return ""
		}
		return `<p id="external-kitsu-url-error" class="conn-note" style="color:var(--danger)" role="alert">` + esc(externalURLSaveError) + `</p>`
	}() + `</div>`
	manualMode := resolvedHost == ""
	detailsOpen := ""
	if r != nil && r.URL != nil {
		switch strings.TrimSpace(r.URL.Query().Get("endpoint_mode")) {
		case "manual":
			manualMode = true
			detailsOpen = " open"
		case "auto":
			manualMode = false
			detailsOpen = " open"
		}
	}
	autoSelectedClass := " on"
	manualSelectedClass := ""
	if manualMode {
		autoSelectedClass = ""
		manualSelectedClass = " on"
	}
	endpointPanel := `<div data-kitsu-endpoint-auto><input type="hidden" id="kitsu-hostname-auto" name="kitsu_hostname" form="kitsu-connection-form" value="` + esc(resolvedHost) + `" data-kitsu-host-auto><p class="conn-note"><code>` + esc(displayHost) + `</code></p></div>`
	if manualMode {
		endpointPanel = `<div class="connection-host-manual" data-kitsu-endpoint-manual>` +
			`<div class="connection-form-field"><label class="conn-field-label" for="kitsu-hostname">` + esc(tr(lang, "connections.host")) + `</label><input id="kitsu-hostname" type="url" name="kitsu_hostname" form="kitsu-connection-form" value="` + esc(resolvedHost) + `" data-initial-value="` + esc(resolvedHost) + `"></div>` +
			`<div class="connection-form-field" data-kitsu-internal-endpoint hidden><label class="conn-field-label" for="kitsu-internal-url">` + esc(tr(lang, "connections.internal_kitsu_url")) + `</label><input id="kitsu-internal-url" type="url" name="kitsu_internal_url" form="kitsu-connection-form" autocomplete="url"></div>` +
			`<div class="connection-form-field"><label class="conn-field-label" for="kitsu-api-base-url">` + esc(tr(lang, "connections.api_base_url")) + `</label><input id="kitsu-api-base-url" type="url" name="kitsu_api_base_url" form="kitsu-connection-form" value="` + esc(apiBaseURL) + `" autocomplete="url"></div>` +
			`</div>`
	}
	advancedDetails := `<details class="connection-advanced-details" id="connections-advanced"` + detailsOpen + `><summary><span>` + esc(tr(lang, "ia.advanced")) + `</span><span class="chev">▸</span></summary>` +
		`<div style="margin-top:12px;">` +
		`<label class="conn-field-label">` + esc(tr(lang, "connections.kitsu_endpoint_for_api")) + `</label>` +
		`<div class="seg" role="group" aria-label="` + esc(tr(lang, "connections.kitsu_endpoint_for_api")) + `">` +
		`<a class="` + strings.TrimSpace(autoSelectedClass) + `" href="` + esc(withLang("/bot/admin/bot?edit=1&endpoint_mode=auto", r)) + `" data-endpoint-mode="auto">` + esc(tr(lang, "connections.automatic")) + `</a>` +
		`<a class="` + strings.TrimSpace(manualSelectedClass) + `" href="` + esc(withLang("/bot/admin/bot?edit=1&endpoint_mode=manual", r)) + `" data-endpoint-mode="manual">` + esc(tr(lang, "connections.manual_setup")) + `</a>` +
		`</div>` +
		endpointPanel +
		`</div></details>`
	kitsuTokenInput := `<input id="kitsu-bot-token" type="password" name="kitsu_bot_token" autocomplete="new-password" aria-describedby="kitsu-token-help" data-token-input="kitsu"` + func() string {
		if kitsuConfigured {
			return ` placeholder="` + esc(connectionSecretMask) + `"`
		}
		return ""
	}() + `>`
	discordTokenInput := `<input id="discord-bot-token" type="password" name="bot_token" autocomplete="new-password" aria-describedby="discord-token-help" data-token-input="discord"` + func() string {
		if discordConfigured {
			return ` placeholder="` + esc(connectionSecretMask) + `"`
		}
		return ""
	}() + `>`
	discordStatusNoteRow := discordStatusNoteRow(lang, discordConfigured, discordHealthy)
	discordGuildField := renderDiscordGuildField(lang, db, discordConfigured, discordHealthy)
	discordInviteBlock := ""
	if discordConfigured && discordHealthy {
		discordInviteBlock = renderDiscordInviteBlock(lang, discordBotID)
	}
	kitsuTokenValue, kitsuTokenUnset := connectionTokenState(lang, kitsuConfigured)
	discordTokenValue, discordTokenUnset := connectionTokenState(lang, discordConfigured)
	body := `<div class="section-stack connections-edit-stack" id="connections-edit">` + notice +
		`<div class="connections-edit-grid">` +
		`<section class="section-card glass connections-card"><div class="page-heading connections-card-header"><h2>` + esc(tr(lang, "connections.kitsu")) + `</h2><span class="status-pill ` + esc(kitsuStatus.Class) + `" role="status">` + esc(kitsuStatus.Label) + `</span></div>` +
		`<form method="POST" class="connection-save-form" id="kitsu-connection-form"><input type="hidden" name="action" value="save_kitsu"><div class="connection-form-field">` + connectionFieldHead(tr(lang, "connections.kitsu_bot_api_token"), "kitsu-bot-token", kitsuTokenValue, kitsuTokenUnset) + kitsuTokenInput + `</div>` + externalURLField + advancedDetails + `<div class="button-row connections-actions conn-card-actions"><button id="kitsu-recheck" type="submit" class="btn">` + esc(connectionSaveLabel(lang, kitsuConfigured)) + `</button></div></form>` +
		`<form method="POST" id="external-kitsu-url-form" hidden><input type="hidden" name="action" value="save_external_kitsu_url"></form></section>` +
		`<section class="section-card glass connections-card"><div class="page-heading connections-card-header"><h2>` + esc(tr(lang, "connections.discord")) + `</h2><span class="status-pill ` + esc(discordStatus.Class) + `" role="status">` + esc(discordStatus.Label) + `</span></div>` +
		discordStatusNoteRow +
		`<form method="POST" class="connection-save-form"><input type="hidden" name="action" value="save_discord"><div class="connection-form-field">` + connectionFieldHead(tr(lang, "connections.discord_bot_token"), "discord-bot-token", discordTokenValue, discordTokenUnset) + discordTokenInput + `</div>` + discordGuildField + renderOpsAlertChannelField(lang, db, discordConfigured, discordHealthy) + renderOpsAlertDMUserField(lang, db) + connectionValueRow(tr(lang, "connections.bot"), identity, false) + discordInviteBlock + `<div class="button-row connections-actions conn-card-actions"><button id="discord-recheck" type="submit" class="btn">` + esc(connectionSaveLabel(lang, discordConfigured)) + `</button></div></form></section>` +
		`</div>` + renderDiscordButtonReceiverSection(lang, r, db, true) + `<div class="button-row connections-navigation connections-footer"><a class="btn-ghost" href="` + esc(withLang("/bot/admin/bot", r)) + `">` + esc(tr(lang, "common.back_to_connections")) + `</a></div><script>(function(){var saveText='` + esc(tr(lang, "connections.save_changes")) + `';var host=document.getElementById('kitsu-hostname');var hostSubmit=document.getElementById('kitsu-recheck');if(host&&hostSubmit){host.addEventListener('input',function(){if(host.value!==host.getAttribute('data-initial-value'))hostSubmit.textContent=saveText;});}var externalURL=document.getElementById('kitsu-external-url'),externalURLSaveButton=document.getElementById('save-external-kitsu-url');if(externalURL&&externalURLSaveButton){function updateExternalURLSaveState(){externalURLSaveButton.disabled=externalURL.value===externalURL.getAttribute('data-initial-value');}externalURL.addEventListener('input',updateExternalURLSaveState);updateExternalURLSaveState();}}());</script></div>`
	return body
}

func renderConnectionsEditFormWithHealthRaw(lang string, r *http.Request, db *gorm.DB, statusHint, statusClass, statusLabel, runtimeHost string, kitsuHealthy, discordHealthy bool, discordBotName string) string {
	body := renderConnectionsEditFormWithIdentityRows(lang, r, db, statusHint, statusClass, statusLabel, runtimeHost, kitsuHealthy, discordHealthy, discordBotName)
	botLabel := esc(tr(lang, "connections.bot"))
	kitsuName := strings.TrimSpace(model.GetSetting(db, RuntimeKitsuBotNameSettingKey))
	if kitsuName == "" {
		kitsuName = tr(lang, "connections.not_detected")
	}
	discordName := strings.TrimSpace(discordBotName)
	if discordName == "" {
		discordName = tr(lang, "connections.not_detected")
	}
	for i := 0; i < 2; i++ {
		start := strings.Index(body, `<div class="connection-field-row"><dt>`+botLabel+`</dt><dd>`)
		if start < 0 {
			break
		}
		relEnd := strings.Index(body[start:], `</div>`)
		if relEnd < 0 {
			break
		}
		body = body[:start] + body[start+relEnd+len(`</div>`):]
	}
	return body
}

func renderConnectionsEditFormWithHealth(lang string, r *http.Request, db *gorm.DB, statusHint, statusClass, statusLabel, runtimeHost string, kitsuHealthy, discordHealthy bool, discordBotName string) string {
	return renderConnectionsEditFormWithHealthRaw(lang, r, db, statusHint, statusClass, statusLabel, runtimeHost, kitsuHealthy, discordHealthy, discordBotName)
}

func renderConnectionsEditFormWithBotIdentity(lang string, r *http.Request, db *gorm.DB, statusHint, statusClass, statusLabel, runtimeHost string, kitsuHealthy, discordHealthy bool, discordBotName, discordBotID string) string {
	externalURL := ExternalKitsuURL(db)
	body := renderConnectionsEditFormWithExternalURLStateAndBotID(lang, r, db, statusHint, statusClass, statusLabel, runtimeHost, kitsuHealthy, discordHealthy, discordBotName, discordBotID, externalURL, externalURL, "")
	botLabel := esc(tr(lang, "connections.bot"))
	for i := 0; i < 2; i++ {
		start := strings.Index(body, `<div class="connection-field-row"><dt>`+botLabel+`</dt><dd>`)
		if start < 0 {
			break
		}
		relEnd := strings.Index(body[start:], `</div>`)
		if relEnd < 0 {
			break
		}
		body = body[:start] + body[start+relEnd+len(`</div>`):]
	}
	return body
}

func BotHandler(db *gorm.DB, kitsuReconnect func()) http.HandlerFunc {
	return BotHandlerWithRuntime(db, kitsuReconnect, nil)
}

// botMutationRequiresRecentAuthentication asks for a step-up only when the
// request actually submits a new credential. Viewing the page and ordinary
// edits (hostname, guild, display settings) never require re-authentication.
func botMutationRequiresRecentAuthentication(r *http.Request, action string) bool {
	if r == nil || r.Method != http.MethodPost {
		return false
	}
	switch action {
	case "save_kitsu":
		return strings.TrimSpace(r.FormValue("kitsu_bot_token")) != ""
	case "save_discord":
		return strings.TrimSpace(r.FormValue("bot_token")) != ""
	default:
		if r.URL.Query().Get("legacy") != "1" {
			return false
		}
		return strings.TrimSpace(r.FormValue("kitsu_runtime_password")) != "" ||
			strings.TrimSpace(r.FormValue("bot_token")) != ""
	}
}

func recentBotAuthenticationLoginURL(r *http.Request, lang string) string {
	nextQuery := url.Values{"edit": {"1"}}
	if r != nil && r.URL.Query().Get("legacy") == "1" {
		nextQuery.Set("legacy", "1")
	}
	if lang != "" {
		nextQuery.Set("lang", lang)
	}
	next := "/bot/admin/bot?" + nextQuery.Encode()
	return appendLang("/bot/login?next="+url.QueryEscape(next), lang)
}

func BotHandlerWithRuntime(db *gorm.DB, kitsuReconnect func(), runtimeHealthy func() bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		logSanitizer := strings.NewReplacer("\n", "\\n", "\r", "\\r")
		slog.Debug("BotHandler entered", "method", logSanitizer.Replace(r.Method), "path", logSanitizer.Replace(r.URL.Path))
		ObservePublicURLFromRequest(db, r)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		lang := currentLang(r)
		path := strings.TrimRight(r.URL.Path, "/")
		isStatusesSubpage := strings.HasSuffix(path, "/statuses")
		isWiringSubpage := strings.HasSuffix(path, "/wiring")
		if r.Method == http.MethodGet && r.URL.Query().Get("legacy") != "1" {
			if isStatusesSubpage {
				notice := ""
				if r.URL.Query().Get("msg") == "saved" {
					notice = `<div class="notice notice-success" role="status">` + esc(tr(lang, "connections.task_statuses_saved")) + `</div>`
				}
				content := renderStatusRolesSection(db, lang, r)
				if content == "" {
					content = `<section class="section-card glass"><p class="hint">` + esc(tr(lang, "connections.no_task_statuses_are_available")) + `</p><div class="button-row"><a class="btn-ghost" href="` + esc(withLang("/bot/admin/bot", r)) + `">` + esc(tr(lang, "common.back_to_connections")) + `</a></div></section>`
				}
				fmt.Fprint(w, adminPage(lang, tr(lang, "common.task_statuses"), r, `<div class="section-stack">`+notice+content+`</div>`))
				return
			}
			if isWiringSubpage {
				notice := ""
				if r.URL.Query().Get("msg") == "saved" {
					notice = `<div class="notice notice-success" role="status">` + esc(tr(lang, "connections.handoff_wiring_saved")) + `</div>`
				}
				content := renderStudioRoutesSection(db, lang, r)
				if content == "" {
					content = `<section class="section-card glass"><p class="hint">` + esc(tr(lang, "connections.no_task_types_are_available")) + `</p><div class="button-row"><a class="btn-ghost" href="` + esc(withLang("/bot/admin/bot", r)) + `">` + esc(tr(lang, "common.back_to_connections")) + `</a></div></section>`
				}
				fmt.Fprint(w, adminPage(lang, tr(lang, "connections.handoff_wiring"), r, `<div class="section-stack">`+notice+content+`</div>`))
				return
			}
			if r.URL.Query().Get("edit") != "1" {
				renderConnectionsPageSafeWithRuntime(w, r, db, runtimeHealthy)
				return
			}
		}
		effectiveHost := adminKitsuHostForUI(db)
		editMode := r.URL.Query().Get("edit") == "1"
		var parseErr error
		if r.Method == http.MethodPost {
			parseErr = r.ParseForm()
		}
		action := strings.TrimSpace(r.FormValue("action"))
		actionClass := "empty"
		if action == "save_kitsu" {
			actionClass = "save_kitsu"
		} else if action != "" {
			actionClass = "other"
		}
		slog.Debug("BotHandler request parsed",
			"method", r.Method,
			"edit_query_present", editMode,
			"query_action_present", strings.TrimSpace(r.URL.Query().Get("action")) != "",
			"parse_error", parseErr != nil,
			"action_class", actionClass,
		)
		if botMutationRequiresRecentAuthentication(r, action) && !botEditAllowed(r) {
			http.Redirect(w, r, recentBotAuthenticationLoginURL(r, lang), http.StatusSeeOther)
			return
		}
		if r.Method == http.MethodPost {
			if action == "save_status_roles" {
				if err := saveStatusRoles(db, r); err != nil {
					w.WriteHeader(http.StatusBadRequest)
					fmt.Fprint(w, adminPage(lang, tr(lang, "common.task_statuses"), r, `<div class="section-stack"><div class="notice notice-error" role="alert"><strong>`+esc(tr(lang, "common.could_not_save"))+`</strong>`+forumSaveErrorMarkup(lang, err, nil)+`</div></div>`))
					return
				}
				writeAdminMutationAudit(db, r, "save_status_roles", "", "", "", "studio_status_roles", true, "")
				if r.FormValue("return_to") == wizardReturnToSetup {
					http.Redirect(w, r, setupWizardURL(r, wizardStepStatuses, "", "", false)+"&msg=saved", http.StatusSeeOther)
					return
				}
				http.Redirect(w, r, withLang("/bot/admin/bot/statuses", r)+"&msg=saved", http.StatusSeeOther)
				return
			}
			if action == "save_studio_routes" {
				if err := saveStudioRoutes(db, r); err != nil {
					slog.Warn("Studio handoff wiring save failed", "err", err)
					errMsg := tr(lang, "connections.could_not_save_handoff_wiring")
					if errors.Is(err, errHandoffRoutesInvalid) {
						errMsg = tr(lang, "connections.invalid_handoff_wiring_selection_check_the")
					}
					w.WriteHeader(http.StatusBadRequest)
					fmt.Fprint(w, adminPage(lang, tr(lang, "connections.handoff_wiring"), r, `<div class="section-stack"><div class="notice notice-error" role="alert"><strong>`+esc(tr(lang, "common.could_not_save"))+`</strong><p>`+esc(errMsg)+`</p></div></div>`))
					return
				}
				writeAdminMutationAudit(db, r, "save_studio_routes", "", "", "", "studio_handoff_routes", true, "")
				http.Redirect(w, r, withLang("/bot/admin/bot/wiring", r)+"&msg=saved", http.StatusSeeOther)
				return
			}
			if action == "save_operation_pattern" {
				pattern := strings.TrimSpace(r.FormValue("app_operation_pattern"))
				if pattern != OperationPatternInternal && pattern != OperationPatternExternal {
					if err := model.DeleteSettingWithError(db, AppOperationPatternSettingKey); err != nil {
						slog.Warn("App operation pattern delete failed", "error_class", "setting_persistence_failed")
						w.WriteHeader(http.StatusInternalServerError)
						fmt.Fprint(w, renderKitsuConnectionError(lang, tr(lang, "connections.the_operation_pattern_setting_could_not")))
						return
					}
				} else if err := model.SetSettingWithError(db, AppOperationPatternSettingKey, pattern); err != nil {
					slog.Warn("App operation pattern save failed", "error_class", "setting_persistence_failed")
					w.WriteHeader(http.StatusInternalServerError)
					fmt.Fprint(w, renderKitsuConnectionError(lang, tr(lang, "connections.the_operation_pattern_setting_could_not")))
					return
				}
				http.Redirect(w, r, withLang("/bot/admin/bot?edit=1", r)+"&msg=operation_pattern_saved", http.StatusSeeOther)
				return
			}
			if action == "save_external_kitsu_url" {
				draft, present := r.PostForm["kitsu_external_url"]
				if !present || len(draft) != 1 {
					renderExternalKitsuURLSaveError(w, r, db, http.StatusBadRequest, "", tr(lang, "connections.enter_an_external_kitsu_url_or"))
					return
				}
				externalURLDraft := draft[0]
				externalURL := strings.TrimSpace(externalURLDraft)
				if externalURL != "" {
					normalizedExternalURL, err := validateKitsuEndpoint(externalURL)
					if err != nil {
						renderExternalKitsuURLSaveError(w, r, db, http.StatusBadRequest, externalURLDraft, tr(lang, "connections.check_the_external_kitsu_url"))
						return
					}
					externalURL = strings.TrimRight(normalizedExternalURL, "/")
				}
				if err := persistExternalKitsuURL(db, externalURL); err != nil {
					slog.Warn("External Kitsu URL persistence failed", "error_class", "external_url_persistence_failed")
					renderExternalKitsuURLSaveError(w, r, db, http.StatusInternalServerError, externalURLDraft, tr(lang, "connections.the_external_kitsu_url_could_not"))
					return
				}
				http.Redirect(w, r, withLang("/bot/admin/bot?edit=1", r)+"&msg=external_kitsu_url_saved", http.StatusSeeOther)
				return
			}
			if action == "save_kitsu" {
				displayedHost := strings.TrimSpace(r.FormValue("kitsu_hostname"))
				slog.Debug("Kitsu save_kitsu handler reached",
					"handler_reached", true,
					"hostname_present", displayedHost != "",
					"email_present", strings.TrimSpace(r.FormValue("kitsu_runtime_email")) != "",
					"submitted_password_present", strings.TrimSpace(r.FormValue("kitsu_runtime_password")) != "",
				)
				hostForAuth, endpointErr := runtimeEndpointFromDisplay(db, displayedHost)
				if internalRaw := strings.TrimSpace(r.FormValue("kitsu_internal_url")); internalRaw != "" {
					if err := enforceKitsuHTTPScheme(internalRaw); err != nil {
						endpointErr = err
					} else if normalized, err := NormalizeKitsuURL(internalRaw, APISourceExplicit); err != nil {
						endpointErr = err
					} else {
						hostForAuth = normalized.DisplayBaseURL
					}
				}
				if endpointErr != nil {
					w.WriteHeader(http.StatusBadRequest)
					fmt.Fprint(w, renderKitsuConnectionError(lang, tr(lang, "connections.enter_the_kitsu_host")))
					return
				}
				if kitsuEndpointChangeBlocked(hostForAuth) {
					rejectPinnedKitsuEndpointChange(w, lang, "admin_save_kitsu")
					return
				}
				apiOverride := strings.TrimSpace(r.FormValue("kitsu_api_base_url"))
				if kitsuAPIOverrideBlocked(apiOverride) {
					rejectPinnedKitsuEndpointChange(w, lang, "admin_save_kitsu_api_override")
					return
				}
				connection, connectionErr := ResolveKitsuConnection(context.Background(), hostForAuth, apiOverride)
				if connectionErr != nil {
					w.WriteHeader(http.StatusBadRequest)
					fmt.Fprint(w, renderKitsuConnectionError(lang, tr(lang, "connections.the_kitsu_api_url_could_not")))
					return
				}
				if apiOverride != "" {
					apiOverride = connection.ResolvedAPIBaseURL
				}
				externalURLToSave := ""
				externalURLWasSubmitted := false
				publicRaw, externalPresent := r.PostForm["kitsu_external_url"]
				if !externalPresent {
					// Accept the previous field name for bookmarked/forms from older
					// installations, while storing the value under the new key.
					publicRaw, externalPresent = r.PostForm["kitsu_public_url"]
				}
				if externalPresent {
					externalURLWasSubmitted = true
					externalURL := ""
					if len(publicRaw) > 0 {
						externalURL = strings.TrimSpace(publicRaw[0])
					}
					if externalURL != "" {
						normalizedExternalURL, err := validateKitsuEndpoint(externalURL)
						if err != nil {
							w.WriteHeader(http.StatusBadRequest)
							fmt.Fprint(w, renderKitsuConnectionError(lang, tr(lang, "connections.check_the_external_kitsu_url")))
							return
						}
						externalURLToSave = normalizedExternalURL
					}
				}
				submittedBotToken := strings.TrimSpace(r.FormValue("kitsu_bot_token"))
				botToken := submittedBotToken
				if botToken == "" {
					botToken = StoredRuntimeKitsuToken(db)
				}
				if botToken != "" {
					validation := ValidateKitsuBotToken(db, strings.TrimSuffix(connection.ResolvedAPIBaseURL, "/api"), botToken, true)
					slog.Info("Kitsu Bot token validation result",
						"classification", validation.Classification,
						"stage", validation.Stage,
						"authenticated", validation.Authenticated,
						"compatible", validation.Compatible(),
						"failure_endpoint", strings.NewReplacer("\n", "\\n", "\r", "\\r").Replace(validation.Failure.Endpoint),
						"failure_status", validation.Failure.StatusCode,
						"failure_error_class", validation.Failure.ErrorClass,
					)
					if !validation.Compatible() {
						w.WriteHeader(http.StatusBadRequest)
						fmt.Fprint(w, renderKitsuConnectionError(lang, botTokenValidationUserMessageSafe(lang, validation)))
						return
					}
					RecordKitsuCommentsVerificationState(db, validation)
					previousHost := effectiveRuntimeKitsuEndpoint(db)
					if err := persistKitsuConnection(db, submittedBotToken, validation, externalURLWasSubmitted, externalURLToSave, displayedHost, hostForAuth, apiOverride); err != nil {
						slog.Warn("Kitsu connection persistence failed", "error_class", "connection_persistence_failed")
						w.WriteHeader(http.StatusInternalServerError)
						fmt.Fprint(w, renderKitsuConnectionError(lang, tr(lang, "connections.the_kitsu_connection_settings_could_not")))
						return
					}
					if apiOverride != "" {
						os.Setenv("KITSU_API_BASE_URL", apiOverride)
					} else {
						os.Unsetenv("KITSU_API_BASE_URL")
					}
					if _, pinned := operatorPinnedKitsuHost(); !pinned {
						SetAppManagedKitsuHostname(hostForAuth)
						logKitsuEndpointChange("admin_save_kitsu", previousHost, hostForAuth)
					}
					if kitsuReconnect != nil {
						go kitsuReconnect()
					}
					writeAdminMutationAudit(db, r, "save_kitsu", "", "", "", hostForAuth, true, "")
					if validation.HasCommentsFailure() {
						http.Redirect(w, r, withLang("/bot/admin/bot?edit=1", r)+"&msg=kitsu_bot_saved_comments_degraded", http.StatusSeeOther)
						return
					}
					http.Redirect(w, r, withLang("/bot/admin/bot", r)+"&msg=kitsu_bot_saved", http.StatusSeeOther)
					return
				}
				w.WriteHeader(http.StatusBadRequest)
				fmt.Fprint(w, renderKitsuConnectionError(lang, r, tr(lang, "connections.enter_a_kitsu_bot_api_token")))
				return
			}
			if action == "save_ops_alert_channel" {
				if !saveOpsAlertChannelSetting(w, lang, db, r.FormValue("app_ops_alert_channel_id")) {
					return
				}
				http.Redirect(w, r, withLang("/bot/admin/bot?edit=1", r)+"&msg=ops_alert_channel_saved", http.StatusSeeOther)
				return
			}
			if action == "save_ops_alert_dm_user" {
				if !saveOpsAlertDMUserSetting(w, lang, db, r.FormValue("app_ops_alert_dm_user_id")) {
					return
				}
				http.Redirect(w, r, withLang("/bot/admin/bot?edit=1", r)+"&msg=ops_alert_dm_user_saved", http.StatusSeeOther)
				return
			}
			if action == "save_discord_receiver" {
				if values, present := r.PostForm["application_public_key"]; present && len(values) > 0 {
					publicKey := strings.TrimSpace(values[0])
					if publicKey == "" {
						if err := model.DeleteSettingWithError(db, DiscordApplicationPublicKeySettingKey); err != nil {
							slog.Warn("Discord application public key delete failed", "error_class", "setting_persistence_failed")
							w.WriteHeader(http.StatusInternalServerError)
							fmt.Fprint(w, renderKitsuConnectionError(lang, tr(lang, "connections.the_button_receiver_setting_could_not")))
							return
						}
					} else if err := model.SetSettingWithError(db, DiscordApplicationPublicKeySettingKey, publicKey); err != nil {
						slog.Warn("Discord application public key save failed", "error_class", "setting_persistence_failed")
						w.WriteHeader(http.StatusInternalServerError)
						fmt.Fprint(w, renderKitsuConnectionError(lang, tr(lang, "connections.the_button_receiver_setting_could_not")))
						return
					}
				}
				if values, present := r.PostForm["app_external_url"]; present && len(values) > 0 {
					externalURL := strings.TrimSpace(values[0])
					if externalURL == "" {
						if err := model.DeleteSettingWithError(db, AppExternalURLSettingKey); err != nil {
							slog.Warn("App external URL delete failed", "error_class", "setting_persistence_failed")
							w.WriteHeader(http.StatusInternalServerError)
							fmt.Fprint(w, renderKitsuConnectionError(lang, tr(lang, "connections.the_external_url_setting_could_not")))
							return
						}
					} else if err := model.SetSettingWithError(db, AppExternalURLSettingKey, externalURL); err != nil {
						slog.Warn("App external URL save failed", "error_class", "setting_persistence_failed")
						w.WriteHeader(http.StatusInternalServerError)
						fmt.Fprint(w, renderKitsuConnectionError(lang, tr(lang, "connections.the_external_url_setting_could_not")))
						return
					}
				}
				http.Redirect(w, r, withLang("/bot/admin/bot?edit=1", r)+"&msg=discord_receiver_saved", http.StatusSeeOther)
				return
			}
			if action == "save_discord" {
				token := strings.TrimSpace(r.FormValue("bot_token"))
				if token == "" {
					token = storedRuntimeDiscordBotToken(db)
				}
				slog.Info("Discord save token received",
					"token_present", token != "",
				)
				if token == "" {
					w.WriteHeader(http.StatusBadRequest)
					fmt.Fprint(w, renderKitsuConnectionError(lang, tr(lang, "connections.enter_the_discord_bot_token")))
					return
				}
				if err := validateDiscordBotTokenForSave(token); err != nil {
					w.WriteHeader(http.StatusBadRequest)
					fmt.Fprint(w, renderKitsuConnectionError(lang, tr(lang, "connections.discord_bot_connection_failed_check_the")))
					return
				}
				// Validate every ID field before persisting anything, so one
				// invalid field cannot leave a partially applied save behind.
				for _, field := range []struct {
					formKey string
					errKey  string
				}{
					{"discord_guild_id", "connections.the_discord_server_id_format_is"},
					{"app_ops_alert_channel_id", "connections.ops_alert_channel_invalid"},
					{"app_ops_alert_dm_user_id", "connections.ops_alert_dm_user_invalid"},
				} {
					if values, present := r.PostForm[field.formKey]; present && len(values) > 0 {
						if v := strings.TrimSpace(values[0]); v != "" && !isDiscordSnowflake(v) {
							w.WriteHeader(http.StatusBadRequest)
							fmt.Fprint(w, renderKitsuConnectionError(lang, tr(lang, field.errKey)))
							return
						}
					}
				}
				if err := setRuntimeDiscordBotToken(db, token); err != nil {
					slog.Warn("Discord save token persistence failed", "error_class", "credential_persistence_failed")
					w.WriteHeader(http.StatusInternalServerError)
					fmt.Fprint(w, renderKitsuConnectionError(lang, tr(lang, "connections.the_discord_bot_token_could_not")))
					return
				}
				if values, present := r.PostForm["discord_guild_id"]; present && len(values) > 0 {
					guildID := strings.TrimSpace(values[0])
					if guildID != "" && !isDiscordSnowflake(guildID) {
						w.WriteHeader(http.StatusBadRequest)
						fmt.Fprint(w, renderKitsuConnectionError(lang, tr(lang, "connections.the_discord_server_id_format_is")))
						return
					}
					if guildID == "" {
						_ = model.DeleteSettingWithError(db, "discord.guildID")
					} else if err := model.SetSettingWithError(db, "discord.guildID", guildID); err != nil {
						slog.Warn("Discord guild ID persistence failed", "error_class", "setting_persistence_failed")
						w.WriteHeader(http.StatusInternalServerError)
						fmt.Fprint(w, renderKitsuConnectionError(lang, tr(lang, "connections.the_discord_server_id_could_not")))
						return
					}
				}
				if values, present := r.PostForm["app_ops_alert_channel_id"]; present && len(values) > 0 {
					if !saveOpsAlertChannelSetting(w, lang, db, values[0]) {
						return
					}
				}
				if values, present := r.PostForm["app_ops_alert_dm_user_id"]; present && len(values) > 0 {
					if !saveOpsAlertDMUserSetting(w, lang, db, values[0]) {
						return
					}
				}
				storedToken := storedRuntimeDiscordBotToken(db)
				slog.Info("Discord save token persisted",
					"stored_token_present", storedToken != "",
					"fingerprint_match", storedToken == token,
				)
				writeAdminMutationAudit(db, r, "save_discord", "", "", "", "discord_bot_token", true, "")
				http.Redirect(w, r, withLang("/bot/admin/bot", r)+"&msg=discord_saved", http.StatusSeeOther)
				return
			}
			if r.URL.Query().Get("legacy") != "1" {
				slog.Warn("BotHandler rejected POST", "stage", "unrecognized_action", "status", http.StatusBadRequest)
				w.WriteHeader(http.StatusBadRequest)
				fmt.Fprint(w, renderKitsuConnectionError(lang, tr(lang, "connections.choose_which_connection_to_save")))
				return
			}
			kitsuChanged := false
			runtimeEmail := strings.TrimSpace(r.FormValue("kitsu_runtime_email"))
			runtimePassword := r.FormValue("kitsu_runtime_password")
			submittedHosts, hasSubmittedHost := r.PostForm["kitsu_hostname"]
			displayedHost := ""
			if len(submittedHosts) > 0 {
				displayedHost = strings.TrimSpace(submittedHosts[0])
			}
			if runtimeEmail != "" || strings.TrimSpace(runtimePassword) != "" {
				if runtimeEmail == "" || strings.TrimSpace(runtimePassword) == "" {
					w.WriteHeader(http.StatusBadRequest)
					fmt.Fprint(w, renderKitsuConnectionError(lang, tr(lang, "connections.enter_both_the_kitsu_runtime_email")))
					return
				}
				if !hasSubmittedHost || displayedHost == "" {
					w.WriteHeader(http.StatusBadRequest)
					fmt.Fprint(w, renderKitsuConnectionError(lang, tr(lang, "connections.the_kitsu_connection_endpoint_is_missing")))
					return
				}
				hostForAuth, endpointErr := runtimeEndpointFromDisplay(db, displayedHost)
				if endpointErr != nil {
					w.WriteHeader(http.StatusBadRequest)
					fmt.Fprint(w, renderKitsuConnectionError(lang, tr(lang, "connections.the_kitsu_connection_endpoint_is_invalid")))
					return
				}
				if kitsuEndpointChangeBlocked(hostForAuth) {
					rejectPinnedKitsuEndpointChange(w, lang, "admin_legacy_save")
					return
				}
				if !allowSetupProbe(r) {
					w.WriteHeader(http.StatusTooManyRequests)
					fmt.Fprint(w, renderKitsuConnectionError(lang, tr(lang, "connections.too_many_attempts_wait_about_a")))
					return
				}
				if err := RecoverRuntimeCredentials(db, hostForAuth, runtimeEmail, runtimePassword); err != nil {
					slog.Warn("Legacy Kitsu runtime credential recovery failed", "error_class", connectionErrorClass(err), "err", err)
					w.WriteHeader(http.StatusBadRequest)
					fmt.Fprint(w, renderKitsuConnectionError(lang, tr(lang, "connections.kitsu_authentication_could_not_be_verified")+" ("+connectionErrorClass(err)+")"))
					return
				}
				if _, pinned := operatorPinnedKitsuHost(); !pinned && model.GetSetting(db, "kitsu.hostname") != hostForAuth {
					logKitsuEndpointChange("admin_legacy_save", model.GetSetting(db, "kitsu.hostname"), hostForAuth)
					model.SetSetting(db, "kitsu.hostname", hostForAuth)
				}
				kitsuChanged = true
			}
			if _, pinned := operatorPinnedKitsuHost(); !pinned {
				if runtimeHost := effectiveRuntimeKitsuEndpoint(db); runtimeHost != "" {
					SetAppManagedKitsuHostname(runtimeHost)
				}
			}
			if value := strings.TrimSpace(r.FormValue("bot_token")); value != "" {
				if err := setRuntimeDiscordBotToken(db, value); err != nil {
					slog.Warn("legacy Discord save token persistence failed", "error_class", "credential_persistence_failed")
					w.WriteHeader(http.StatusInternalServerError)
					fmt.Fprint(w, adminPage(lang, tr(lang, "connections.save_failed"), r, `<div class="section-card glass"><p>`+tr(lang, "connections.the_discord_bot_token_could_not")+`</p></div>`))
					return
				}
			}
			if value := strings.TrimSpace(r.FormValue("kitsu_runtime_email")); value != "" {
				setRuntimeKitsuEmail(db, value)
				kitsuChanged = true
			}
			if value := strings.TrimSpace(r.FormValue("kitsu_runtime_password")); value != "" {
				if err := setRuntimeKitsuPassword(db, value); err != nil {
					w.WriteHeader(http.StatusInternalServerError)
					fmt.Fprint(w, adminPage(lang, tr(lang, "connections.save_failed"), r, `<div class="section-card glass"><p>`+tr(lang, "connections.could_not_safely_store_the_runtime")+`</p></div>`))
					return
				}
				kitsuChanged = true
			}
			if kitsuChanged {
				invalidateKitsuListCaches()
				if kitsuReconnect != nil {
					go kitsuReconnect()
				}
			}
			http.Redirect(w, r, withLang("/bot/admin/bot", r)+"&msg=saved", http.StatusSeeOther)
			return
		}

		sharedReadiness := sharedBotRuntimeReadiness(db, effectiveHost, storedRuntimeDiscordBotToken(db))
		kitsuHealthy := false
		if runtimeHealthy != nil {
			kitsuHealthy = runtimeHealthy()
		} else {
			kitsuHealthy = cachedAdminKitsuStatus(normalizeKitsuHostname(effectiveHost)).Authenticated
		}
		discordStatus := checkDiscordStatus(storedRuntimeDiscordBotToken(db), "")
		discordHealthy := discordStatus.BotValid
		kitsuConfigured := strings.TrimSpace(StoredRuntimeKitsuToken(db)) != ""
		discordConfigured := strings.TrimSpace(storedRuntimeDiscordBotToken(db)) != ""
		pageStatus := canonicalConnectionHealthStatus(lang, kitsuConfigured && discordConfigured, kitsuHealthy && discordHealthy)
		statusClass, statusLabel := pageStatus.Class, pageStatus.Label
		primaryAction := tr(lang, "bot_runtime.complete_setup")
		if discordConfigured {
			primaryAction = tr(lang, "bot_runtime.reauthenticate")
		}
		statusHint := tr(lang, "admin.review_kitsu_and_discord_bot_connections")
		if !sharedReadiness.KitsuConfigured {
			statusHint = tr(lang, "connections.complete_the_kitsu_connection_first")
		} else if !sharedReadiness.DiscordConfigured {
			statusHint = tr(lang, "connections.complete_the_discord_bot_connection")
		}
		view := fmt.Sprintf(`
<div class="section-stack">
  <div class="section-card glass">
	    <div class="page-heading"><div><h3>%s</h3><p class="hint">%s</p></div><span class="status-pill %s">%s</span></div>
    <div class="metric-grid">
	      <div class="metric-card"><div class="metric-label">Kitsu hostname</div><div class="metric-value metric-value-host"><code>%s</code></div></div>
      <div class="metric-card"><div class="metric-label">%s</div><div class="metric-value">%s</div></div>
    </div>
    <div class="button-row"><a class="btn" data-edit-lock-link="1" href="%s">%s</a><a class="btn-ghost" href="%s">%s</a><a class="btn-ghost" href="%s">%s</a></div>
  </div>
</div>`,
			tr(lang, "connections.shared_bot_runtime"), tr(lang, "connections.review_and_update_the_shared_bot"), statusClass, statusLabel, esc(effectiveHost), tr(lang, "connections.bot_token"), secretStatus(storedRuntimeDiscordBotToken(db), lang), withLang("/bot/admin/bot?edit=1", r), primaryAction, withLang("/bot/setup", r), tr(lang, "connections.back_to_new_connection_setup"), withLang("/bot/admin/projects", r), tr(lang, "copy.open_connected_productions"))
		view = strings.Replace(view, "<div class=\"metric-label\">Kitsu hostname</div>", "<div class=\"metric-label\">"+esc(tr(lang, "bot_runtime.kitsu_hostname"))+"</div>", 1)
		view = strings.Replace(view, ">Bot Token<", ">"+esc(tr(lang, "bot_runtime.bot_token"))+"<", 1)
		if !editMode {
			fmt.Fprint(w, adminPage(lang, tr(lang, "connections.shared_bot_runtime"), r, view))
			return
		}
		form := renderConnectionsEditFormWithBotIdentity(lang, r, db, statusHint, statusClass, statusLabel, effectiveHost, kitsuHealthy, discordHealthy, discordStatus.BotName, discordStatus.BotID)
		fmt.Fprint(w, adminPage(lang, tr(lang, "connections.title"), r, form))
		return
	}
}

func AuditLogHandler(db *gorm.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		lang := currentLang(r)
		if r.URL.Query().Get("legacy") != "1" {
			renderIAAudit(w, r, db)
			return
		}
		groups := map[string][]model.AuditLog{}
		var names []string
		for _, log := range model.ListAuditLogs(db, 200) {
			name := fallbackText(log.ProjectName, tr(lang, "audit.unassigned"))
			if _, ok := groups[name]; !ok {
				names = append(names, name)
			}
			groups[name] = append(groups[name], log)
		}
		sort.Strings(names)
		var body strings.Builder
		body.WriteString(`<div class="section-stack">`)
		for _, name := range names {
			var rows strings.Builder
			for _, log := range groups[name] {
				result := `<span class="status-pill ok">` + tr(lang, "audit.ok") + `</span>`
				if !log.Success {
					result = `<span class="status-pill bad">` + tr(lang, "copy.failed") + `</span>`
				}
				rows.WriteString(fmt.Sprintf(`<tr><td>%s</td><td>%s</td><td>%s</td><td>%s → %s</td><td><code>%s</code></td><td>%s</td></tr>`,
					log.CreatedAt.Format("2006-01-02 15:04:05"), esc(log.EntityName), esc(log.TaskType), fallbackText(log.OldStatus, "-"), fallbackText(log.NewStatus, "-"), esc(log.DiscordMsgID), result))
			}
			body.WriteString(fmt.Sprintf(`<details class="accordion" open><summary><div><div class="eyebrow">PRODUCTION</div><div class="tile-title">%s</div><div class="tile-sub">%d logs</div></div><span class="accordion-caret">⌄</span></summary><div class="accordion-body"><div class="table-wrap"><table><thead><tr><th>%s</th><th>%s</th><th>%s</th><th>%s</th><th>Message</th><th>%s</th></tr></thead><tbody>%s</tbody></table></div></div></details>`,
				esc(name), len(groups[name]), tr(lang, "audit.time"), tr(lang, "audit.target"), tr(lang, "audit.task_type"), tr(lang, "production_routing.status"), tr(lang, "wizard.result"), rows.String()))
		}
		if len(names) == 0 {
			body.WriteString(emptyState("🧾", tr(lang, "audit.no_audit_logs_yet"), ""))
		}
		body.WriteString(`</div>`)
		fmt.Fprint(w, adminPage(lang, tr(lang, "ia.audit_log"), r, body.String()))
	}
}

type assignmentUserOption struct {
	RowID      uint
	KitsuName  string
	KitsuEmail string
	DiscordID  string
}

type kitsuConnectionPersistence struct {
	storeToken    func(*gorm.DB, string) error
	storeMetadata func(*gorm.DB, BotTokenValidationResult) error
	set           func(*gorm.DB, string, string) error
	delete        func(*gorm.DB, string) error
}

type externalKitsuURLPersistence struct {
	set    func(*gorm.DB, string, string) error
	delete func(*gorm.DB, string) error
}

func persistExternalKitsuURL(db *gorm.DB, externalURL string) error {
	return persistExternalKitsuURLWith(db, externalKitsuURLPersistence{model.SetSettingWithError, model.DeleteSettingWithError}, externalURL)
}

func persistExternalKitsuURLWith(db *gorm.DB, persistence externalKitsuURLPersistence, externalURL string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if externalURL == "" {
			if err := persistence.delete(tx, ExternalKitsuURLSettingKey); err != nil {
				return err
			}
			return persistence.delete(tx, PublicKitsuURLSettingKey)
		}
		if err := persistence.set(tx, ExternalKitsuURLSettingKey, externalURL); err != nil {
			return err
		}
		return persistence.delete(tx, PublicKitsuURLSettingKey)
	})
}

func renderExternalKitsuURLSaveError(w http.ResponseWriter, r *http.Request, db *gorm.DB, status int, draft, message string) {
	lang := currentLang(r)
	host := adminKitsuHostForUI(db)
	readiness := sharedBotRuntimeReadiness(db, normalizeKitsuHostname(host), storedRuntimeDiscordBotToken(db))
	kitsuStatus := connectionHealthStatus(lang, readiness.KitsuConfigured, false)
	discordStatus := connectionHealthStatus(lang, readiness.DiscordConfigured, false)
	pageStatus := canonicalConnectionPageStatus(lang, readiness, false, false)
	statusHint := tr(lang, "admin.configure_the_required_connections")
	if readiness.KitsuConfigured && readiness.DiscordConfigured {
		statusHint = tr(lang, "admin.review_kitsu_and_discord_bot_connections")
	}
	externalURLInitialValue := ExternalKitsuURL(db)
	form := renderConnectionsEditFormWithExternalURLState(lang, r, db, statusHint, pageStatus.Class, pageStatus.Label, host, kitsuStatus.Class == "ok", discordStatus.Class == "ok", "", draft, externalURLInitialValue, message)
	w.WriteHeader(status)
	fmt.Fprint(w, adminPage(lang, tr(lang, "connections.title"), r, form))
}

func defaultKitsuConnectionPersistence() kitsuConnectionPersistence {
	return kitsuConnectionPersistence{setRuntimeKitsuToken, StoreValidatedKitsuBotMetadata, model.SetSettingWithError, model.DeleteSettingWithError}
}

func persistKitsuConnection(db *gorm.DB, submittedToken string, validation BotTokenValidationResult, externalSubmitted bool, externalURL, displayHost, runtimeHost, apiOverride string) error {
	if err := persistKitsuConnectionWith(db, defaultKitsuConnectionPersistence(), submittedToken, validation, externalSubmitted, externalURL, displayHost, runtimeHost, apiOverride); err != nil {
		return err
	}
	invalidateKitsuListCaches()
	return nil
}

func persistKitsuConnectionWith(db *gorm.DB, persistence kitsuConnectionPersistence, submittedToken string, validation BotTokenValidationResult, externalSubmitted bool, externalURL, displayHost, runtimeHost, apiOverride string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if submittedToken != "" {
			if err := persistence.storeToken(tx, submittedToken); err != nil {
				return err
			}
		}
		if err := persistence.storeMetadata(tx, validation); err != nil {
			return err
		}
		if externalSubmitted {
			if externalURL == "" {
				if err := persistence.delete(tx, ExternalKitsuURLSettingKey); err != nil {
					return err
				}
				if err := persistence.delete(tx, PublicKitsuURLSettingKey); err != nil {
					return err
				}
			} else if err := persistence.set(tx, ExternalKitsuURLSettingKey, externalURL); err != nil {
				return err
			}
		}
		for _, setting := range []struct{ key, value string }{
			{KitsuDisplayURLSettingKey, displayHost},
			{"kitsu.hostname", runtimeHost},
		} {
			if err := persistence.set(tx, setting.key, setting.value); err != nil {
				return err
			}
		}
		if apiOverride == "" {
			return persistence.delete(tx, KitsuAPIBaseURLSettingKey)
		}
		return persistence.set(tx, KitsuAPIBaseURLSettingKey, apiOverride)
	})
}

func botAccountEmail(db *gorm.DB) string {
	return strings.ToLower(storedRuntimeKitsuEmail(db))
}

func filterAssignablePersons(persons []KitsuPerson, botEmail string) []KitsuPerson {
	filtered := make([]KitsuPerson, 0, len(persons))
	for _, person := range persons {
		if !person.Active || person.Archived || person.IsBot {
			continue
		}
		if shouldExcludeBotPerson(person, botEmail) {
			continue
		}
		filtered = append(filtered, person)
	}
	return filtered
}

func shouldExcludeBotPerson(person KitsuPerson, botEmail string) bool {
	if person.IsBot {
		return true
	}
	return strings.TrimSpace(botEmail) != "" && strings.EqualFold(strings.TrimSpace(person.Email), strings.TrimSpace(botEmail))
}

func filterAssignableUsers(users []model.UserMap, botEmail string) []model.UserMap {
	if botEmail == "" {
		return users
	}
	filtered := make([]model.UserMap, 0, len(users))
	for _, user := range users {
		if !strings.EqualFold(strings.TrimSpace(user.KitsuEmail), botEmail) {
			filtered = append(filtered, user)
		}
	}
	return filtered
}

func configuredAssignmentProject(db *gorm.DB, selectedProjectID string) *model.Project {
	projects := model.ListProjects(db)
	if len(projects) == 0 {
		return nil
	}
	selectedProjectID = strings.TrimSpace(selectedProjectID)
	if selectedProjectID != "" {
		for _, project := range projects {
			if project.KitsuProjectID == selectedProjectID {
				copyProject := project
				return &copyProject
			}
		}
	}
	return &projects[0]
}

type unifiedAssignmentRow struct {
	RowID      uint
	KitsuName  string
	KitsuEmail string
	DiscordID  string
}

func assignmentIdentityKey(name, email string) string {
	email = strings.ToLower(strings.TrimSpace(email))
	if email != "" {
		return "email:" + email
	}
	return "name:" + strings.ToLower(strings.TrimSpace(name))
}

func buildAssignmentPersonOptions(users []assignmentUserOption, selectedName, selectedEmail, lang string) string {
	var out strings.Builder
	out.WriteString(`<option value="">` + tr(lang, "admin.select_user") + `</option>`)
	for _, user := range users {
		isSelected := (selectedEmail != "" && user.KitsuEmail == selectedEmail) || (selectedEmail == "" && selectedName != "" && user.KitsuName == selectedName)
		out.WriteString(fmt.Sprintf(`<option value="%s" data-name="%s" data-email="%s" %s>%s</option>`, esc(user.KitsuEmail), esc(user.KitsuName), esc(user.KitsuEmail), selectedAttr(isSelected), esc(user.KitsuName)))
	}
	return out.String()
}

func kitsuAssignmentOptions(persons []KitsuPerson) []assignmentUserOption {
	options := make([]assignmentUserOption, 0, len(persons))
	for _, person := range persons {
		options = append(options, assignmentUserOption{
			KitsuName:  strings.TrimSpace(person.FullName),
			KitsuEmail: strings.TrimSpace(person.Email),
		})
	}
	return options
}

func buildUnifiedAssignments(projectUsers []model.ProjectUserMap, legacyUsers []model.UserMap, useProjectScoped bool) []unifiedAssignmentRow {
	rows := map[string]unifiedAssignmentRow{}
	addBase := func(rowID uint, name, email, discordID string) {
		key := assignmentIdentityKey(name, email)
		current := rows[key]
		current.RowID = rowID
		current.KitsuName = strings.TrimSpace(name)
		current.KitsuEmail = strings.TrimSpace(email)
		current.DiscordID = strings.TrimSpace(discordID)
		rows[key] = current
	}
	if useProjectScoped {
		for _, row := range projectUsers {
			addBase(row.ID, row.KitsuName, row.KitsuEmail, row.DiscordUserID)
		}
	} else {
		for _, row := range legacyUsers {
			addBase(row.ID, row.KitsuName, row.KitsuEmail, row.DiscordID)
		}
	}
	out := make([]unifiedAssignmentRow, 0, len(rows))
	for _, row := range rows {
		out = append(out, row)
	}
	sort.Slice(out, func(i, j int) bool {
		return strings.ToLower(out[i].KitsuName) < strings.ToLower(out[j].KitsuName)
	})
	return out
}

func syncProjectCheckerAssignmentUserIdentity(db *gorm.DB, projectRowID uint, previousName, previousEmail, name, email, discordID string) {
	previousIdentity := assignmentIdentityKey(previousName, previousEmail)
	for _, row := range model.ListProjectCheckerMaps(db, projectRowID) {
		if assignmentIdentityKey(row.KitsuName, row.KitsuEmail) != previousIdentity {
			continue
		}
		model.UpdateProjectCheckerMapWithUser(db, row.ID, row.TaskType, name, email, discordID, row.OverrideDiscordID)
	}
}

func syncLegacyCheckerAssignmentUserIdentity(db *gorm.DB, previousName, previousEmail, name, email string) {
	previousIdentity := assignmentIdentityKey(previousName, previousEmail)
	for _, row := range model.ListCheckerMap(db) {
		if assignmentIdentityKey(row.KitsuName, row.KitsuEmail) != previousIdentity {
			continue
		}
		model.UpdateCheckerMapWithOverride(db, row.ID, row.TaskType, name, email, row.OverrideDiscordID)
	}
}

func deleteProjectCheckerAssignmentsForUser(db *gorm.DB, projectRowID uint, name, email string) {
	for _, row := range model.ListProjectCheckerMaps(db, projectRowID) {
		if assignmentIdentityKey(row.KitsuName, row.KitsuEmail) == assignmentIdentityKey(name, email) {
			model.DeleteProjectCheckerMapByID(db, row.ID)
		}
	}
}

func deleteLegacyCheckerAssignmentsForUser(db *gorm.DB, name, email string) {
	for _, row := range model.ListCheckerMap(db) {
		if assignmentIdentityKey(row.KitsuName, row.KitsuEmail) == assignmentIdentityKey(name, email) {
			model.DeleteCheckerEntryByID(db, row.ID)
		}
	}
}

func parseUint(value string) uint {
	n, _ := strconv.ParseUint(strings.TrimSpace(value), 10, 0)
	return uint(n)
}

func secretStatus(value, lang string) string {
	if strings.TrimSpace(value) == "" {
		return `<span class="status-pill bad">` + tr(lang, "wizard.not_configured") + `</span>`
	}
	return `<span class="status-pill ok">` + tr(lang, "admin.configured_hidden") + `</span>`
}

func esc(s string) string { return html.EscapeString(s) }

func emptyState(icon, title, sub string) string {
	return `<div class="empty"><div class="tile-icon" style="margin:0 auto 14px">` + esc(icon) + `</div><h3>` + esc(title) + `</h3><p class="hint">` + esc(sub) + `</p></div>`
}

func fallbackText(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return esc(value)
}

func adminPage(lang, title string, r *http.Request, body string) string {
	message := ""
	if r != nil {
		msg := strings.TrimSpace(r.URL.Query().Get("msg"))
		switch {
		case msg == "error":
			message = `<div class="toast toast-error glass" role="alert" aria-live="assertive">` + esc(tr(lang, "admin.save_failed")) + `</div>`
		case msg == "saved" || msg == "forums_created" || strings.HasSuffix(msg, "_saved"):
			message = `<div class="toast glass" role="status" aria-live="polite">` + esc(tr(lang, "admin.saved")) + `</div>`
		}
	}
	nav := `<div class="nav-card">` + iaNav(lang, r) + `</div>`
	pageHeading := ""
	if strings.TrimSpace(title) != "" {
		pageHeading = `<div class="page-heading"><div><h1>` + esc(title) + `</h1></div></div>`
	}
	content := `<div class="page-card glass editorial-workbench">` + pageHeading +
		message + body + `</div>` +
		`<div id="deleteModal" class="delete-modal" role="dialog" aria-modal="true" aria-labelledby="deleteModalTitle"><div class="delete-box glass"><h2 id="deleteModalTitle" class="delete-title">` + esc(tr(lang, "admin.confirm_action")) + `</h2><p id="deleteModalText" class="delete-text"></p><p id="deleteModalHelper" class="field-help hidden"></p><div id="deleteModalInputWrap" class="delete-input hidden"><label for="deleteModalInput"><span class="sr-only">` + esc(tr(lang, "admin.confirmation_phrase")) + `</span><input id="deleteModalInput" type="text" autocomplete="off" autocapitalize="off" spellcheck="false"></label><div class="field-help">` + esc(tr(lang, "admin.confirmation_phrase")) + `: <code id="deleteModalExpected"></code></div></div><div class="button-row"><button id="deleteCancelBtn" type="button" class="btn-ghost">` + esc(tr(lang, "common.cancel")) + `</button><button id="deleteConfirmBtn" type="button" class="btn-danger">` + esc(tr(lang, "admin.continue")) + `</button></div></div></div>` +
		baseAdminJS(lang)
	return appShell("KitsuSync", "", lang, r, nav, content)
}
