package setup

import (
	"app/src/model"
	"context"
	"encoding/json"
	"fmt"
	"html"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"gorm.io/gorm"
)

type diagCheck struct {
	Label  string
	Status string // "ok" | "warn" | "fail"
	Detail string
	Fix    string
}

type projectDeliveryState struct {
	SummaryStatus string
	Summary       string
	Detail        string
	Fix           string
	APIPath       string
	Projects      []projectDeliveryItem
}

type projectDeliveryItem struct {
	ProjectID    string
	ProjectName  string
	Status       string
	Summary      string
	Detail       string
	LastVerified string
	CanSend      bool
	Destinations []projectDeliveryDestination
}

type projectDeliveryDestination struct {
	ChannelID   string `json:"channel_id"`
	ChannelName string `json:"channel_name"`
}

func renderDiagnosticsPanel(
	lang string,
	r *http.Request,
	db *gorm.DB,
	refreshCreds func() (kitsuHost, botToken, guildID, webhookURL string),
	rerunURL string,
	includeBackButton bool,
) string {
	kitsuHost, botToken, guildID, webhookURL := refreshCreds()
	checks := runDiagnostics(lang, kitsuHost, botToken, guildID, webhookURL, db)
	deliveryState := buildProjectDeliveryState(lang, db, diagnosticsAPIBase(r)+"/api/setup/test-notification")

	allOK := deliveryState.SummaryStatus == "ok"
	anyFail := deliveryState.SummaryStatus == "fail"
	for _, c := range checks {
		if c.Status != "ok" {
			allOK = false
		}
		if c.Status == "fail" {
			anyFail = true
		}
	}

	var summary string
	switch {
	case allOK:
		summary = `<div class="diag-banner ok">` + esc(tr(lang, "diagnostics.kitsusync_currently_looks_ready_including_runtim")) + `</div>`
	case anyFail:
		summary = `<div class="diag-banner fail">` + esc(tr(lang, "diagnostics.there_are_blockers_to_resolve_before")) + `</div>`
	default:
		summary = `<div class="diag-banner warn">` + esc(tr(lang, "diagnostics.the_runtime_is_working_but_there")) + `</div>`
	}

	groupHTML := renderDiagGroups(lang, checks)

	actions := fmt.Sprintf(`<div class="button-row"><a class="btn" href="%s">%s</a>`,
		html.EscapeString(rerunURL), esc(tr(lang, "common.refresh_status")))
	if includeBackButton {
		actions += fmt.Sprintf(`<a class="btn-ghost" href="%s">%s</a>`,
			html.EscapeString(withLang("/bot/admin", r)), esc(tr(lang, "diagnostics.back_to_admin")))
	}
	actions += `</div>`

	return fmt.Sprintf(`
<style>
.diag-banner{padding:14px 20px;border-radius:var(--radius-md);margin-bottom:18px;font-weight:600}
.diag-banner.ok{background:rgba(142,207,139,.18);border:1px solid rgba(142,207,139,.4);color:#8ecf8b}
.diag-banner.warn{background:rgba(255,200,80,.12);border:1px solid rgba(255,200,80,.35);color:#ffc850}
.diag-banner.fail{background:rgba(255,106,80,.14);border:1px solid rgba(255,106,80,.38);color:#ff6a50}
.diag-card{display:grid;gap:16px}
.diag-row td{color:var(--text)}
.diag-row.diag-warn td{color:#ffc850}
.diag-row.diag-fail td{color:#ff6a50}
.diag-icon{width:58px;padding-right:14px;white-space:nowrap}
.diag-mark{display:inline-flex;align-items:center;justify-content:center;width:30px;height:30px;border-radius:999px;font-size:15px;font-weight:700;border:1px solid rgba(255,255,255,.12);background:rgba(255,255,255,.04);color:var(--text)}
.diag-mark.ok{color:#8ecf8b;border-color:rgba(142,207,139,.28);background:rgba(142,207,139,.08)}
.diag-mark.warn{color:#ffc850;border-color:rgba(255,200,80,.3);background:rgba(255,200,80,.08)}
.diag-mark.fail{color:#ff6a50;border-color:rgba(255,106,80,.28);background:rgba(255,106,80,.08)}
.diag-detail{color:var(--muted);font-size:.875rem;margin-top:4px;line-height:1.6}
.diag-fix{margin-top:8px;padding:8px 10px;border-radius:12px;background:rgba(255,255,255,.04);border:1px solid rgba(255,255,255,.08);font-size:.82rem;color:var(--muted-2);line-height:1.55}
.diag-state-card{padding:18px;border-radius:22px;background:rgba(255,255,255,.04);border:1px solid rgba(255,255,255,.08)}
.diag-state-head{display:flex;justify-content:space-between;gap:12px;align-items:flex-start;flex-wrap:wrap}
.diag-state-head h3{margin:0}
.diag-state-body{color:var(--muted);line-height:1.65}
.diag-state-body p{margin:10px 0 0}
.diag-state-note{margin-top:8px;padding:8px 10px;border-radius:12px;background:rgba(255,255,255,.04);border:1px solid rgba(255,255,255,.08);font-size:.82rem;color:var(--muted-2)}
.diag-project-list{display:grid;gap:12px;margin-top:16px}
.diag-project-item{padding:14px;border-radius:18px;background:rgba(255,255,255,.03);border:1px solid rgba(255,255,255,.08);display:grid;gap:10px}
.diag-project-head{display:flex;justify-content:space-between;gap:12px;align-items:flex-start;flex-wrap:wrap}
.diag-project-head strong{display:block}
.diag-project-meta{color:var(--muted);font-size:.88rem;line-height:1.6}
.diag-project-actions{display:flex;gap:10px;align-items:center;flex-wrap:wrap}
</style>
%s
<div class="diag-card">
  %s
  %s
</div>
%s`,
		summary,
		renderProjectDeliverySelectorCard(lang, deliveryState),
		groupHTML,
		actions,
	)
}

func runDiagnostics(lang, kitsuHost, botToken, guildID, webhookURL string, db *gorm.DB) []diagCheck {
	client := &http.Client{Timeout: 8 * time.Second}
	var checks []diagCheck

	botSettingsFix := tr(lang, "diagnostics.review_the_shared_bot_token_in")
	configureBotSettingsFix := tr(lang, "diagnostics.configure_the_shared_bot_token_in")
	kitsuSettingsFix := tr(lang, "diagnostics.review_the_kitsu_runtime_connection_in")
	blockedByBotToken := tr(lang, "diagnostics.this_check_is_blocked_until_the")
	blockedByMissingBotToken := tr(lang, "diagnostics.this_check_is_blocked_until_a")

	if kitsuHost == "" {
		checks = append(checks, diagCheck{
			Label:  "Kitsu hostname",
			Status: "fail",
			Detail: "No hostname configured.",
			Fix:    tr(lang, "diagnostics.review_the_kitsu_hostname_in_bot"),
		})
	} else {
		checks = append(checks, diagCheck{
			Label:  "Kitsu hostname",
			Status: "ok",
			Detail: kitsuHost,
		})
	}

	if kitsuHost != "" {
		pingURL := strings.TrimRight(kitsuHost, "/") + "/api/"
		resp, err := client.Get(pingURL)
		if err != nil {
			slog.Warn("Diagnostics Kitsu reachability check failed", "error_class", connectionErrorClass(err), "err", err)
			checks = append(checks, diagCheck{
				Label:  "Kitsu server reachable",
				Status: "fail",
				Detail: "HTTP request failed (" + connectionErrorClass(err) + ").",
				Fix:    tr(lang, "diagnostics.confirm_the_kitsu_hostname_in_bot"),
			})
		} else {
			resp.Body.Close()
			if resp.StatusCode < 500 {
				checks = append(checks, diagCheck{
					Label:  "Kitsu server reachable",
					Status: "ok",
					Detail: fmt.Sprintf("HTTP %d - server responded.", resp.StatusCode),
				})
			} else {
				checks = append(checks, diagCheck{
					Label:  "Kitsu server reachable",
					Status: "warn",
					Detail: fmt.Sprintf("HTTP %d - server may be starting up.", resp.StatusCode),
					Fix:    kitsuSettingsFix,
				})
			}
		}
	}

	checks = append(checks, buildKitsuRuntimeCheck(lang, db, kitsuHost, kitsuSettingsFix))

	botTokenMissing := strings.TrimSpace(botToken) == ""
	botTokenBlocked := false
	if botTokenMissing {
		checks = append(checks, diagCheck{
			Label:  "Discord bot token",
			Status: "fail",
			Detail: "No bot token configured.",
			Fix:    configureBotSettingsFix,
		})
	} else {
		checks = append(checks, diagCheck{
			Label:  "Discord bot token",
			Status: "ok",
			Detail: "Token configured (hidden).",
		})
	}

	if !botTokenMissing {
		body, status, err := botDo("GET", discordAPI+"/users/@me", nil, botToken)
		if err != nil {
			slog.Warn("Diagnostics Discord bot check failed", "error_class", connectionErrorClass(err), "err", err)
			checks = append(checks, diagCheck{
				Label:  tr(lang, "diagnostics.discord_bot_valid"),
				Status: "fail",
				Detail: "Request failed (" + connectionErrorClass(err) + ").",
				Fix:    "Check network connectivity to discord.com.",
			})
		} else if status == 200 {
			var result struct {
				ID       string `json:"id"`
				Username string `json:"username"`
			}
			if json.Unmarshal(body, &result) == nil {
				checks = append(checks, diagCheck{
					Label:  tr(lang, "diagnostics.discord_bot_valid"),
					Status: "ok",
					Detail: fmt.Sprintf("Bot user: %s (ID: %s)", result.Username, result.ID),
				})
			} else {
				checks = append(checks, diagCheck{
					Label:  tr(lang, "diagnostics.discord_bot_valid"),
					Status: "ok",
					Detail: "Bot token accepted.",
				})
			}
		} else if status == 401 {
			botTokenBlocked = true
			checks = append(checks, diagCheck{
				Label:  "Discord bot valid",
				Status: "fail",
				Detail: tr(lang, "diagnostics.token_rejected_http_401_unauthorized"),
				Fix:    botSettingsFix,
			})
		} else {
			checks = append(checks, diagCheck{
				Label:  tr(lang, "diagnostics.discord_bot_valid"),
				Status: "warn",
				Detail: fmt.Sprintf("Unexpected response: HTTP %d.", status),
				Fix:    "Check Discord API status at discordstatus.com.",
			})
		}
	}

	if strings.TrimSpace(guildID) == "" {
		checks = append(checks, diagCheck{
			Label:  "Discord guild fallback (compatibility)",
			Status: "ok",
			Detail: tr(lang, "diagnostics.not_set_this_fallback_is_optional"),
		})
	} else {
		checks = append(checks, diagCheck{
			Label:  "Discord guild fallback (compatibility)",
			Status: "ok",
			Detail: tr(lang, "diagnostics.configured_as_a_compatibility_fallback_the"),
		})
	}

	if strings.TrimSpace(guildID) != "" {
		if botTokenBlocked {
			checks = append(checks, diagCheck{Label: "Discord guild accessible", Status: "warn", Detail: blockedByBotToken, Fix: botSettingsFix})
			checks = append(checks, diagCheck{Label: "Discord permissions (channels)", Status: "warn", Detail: blockedByBotToken, Fix: botSettingsFix})
		} else if botTokenMissing {
			checks = append(checks, diagCheck{Label: "Discord guild accessible", Status: "warn", Detail: blockedByMissingBotToken, Fix: configureBotSettingsFix})
			checks = append(checks, diagCheck{Label: "Discord permissions (channels)", Status: "warn", Detail: blockedByMissingBotToken, Fix: configureBotSettingsFix})
		} else {
			_, status, err := botDo("GET", discordAPI+"/guilds/"+url.PathEscape(guildID), nil, botToken)
			if err != nil {
				slog.Warn("Diagnostics Discord guild check failed", "error_class", connectionErrorClass(err), "err", err)
				checks = append(checks, diagCheck{
					Label:  "Discord guild accessible",
					Status: "fail",
					Detail: "Request failed (" + connectionErrorClass(err) + ").",
				})
			} else if status == 200 {
				checks = append(checks, diagCheck{
					Label:  "Discord guild accessible",
					Status: "ok",
					Detail: "Bot is a member of the guild.",
				})
			} else if status == 403 {
				checks = append(checks, diagCheck{
					Label:  "Discord guild accessible",
					Status: "fail",
					Detail: tr(lang, "diagnostics.http_403_bot_is_not_a"),
					Fix:    tr(lang, "diagnostics.invite_the_bot_to_your_server"),
				})
			} else if status == 404 {
				checks = append(checks, diagCheck{
					Label:  "Discord guild accessible",
					Status: "fail",
					Detail: "HTTP 404 - Guild ID not found.",
					Fix:    "Verify the Discord server ID in Project Management or Bot Settings.",
				})
			} else {
				checks = append(checks, diagCheck{
					Label:  "Discord guild accessible",
					Status: "warn",
					Detail: fmt.Sprintf("HTTP %d - unexpected response.", status),
				})
			}

			_, status, err = botDo("GET", discordAPI+"/guilds/"+url.PathEscape(guildID)+"/channels", nil, botToken)
			if err != nil {
				slog.Warn("Diagnostics Discord channel list check failed", "error_class", connectionErrorClass(err), "err", err)
				checks = append(checks, diagCheck{
					Label:  "Discord permissions (channels)",
					Status: "warn",
					Detail: "Could not check (" + connectionErrorClass(err) + ").",
				})
			} else if status == 200 {
				checks = append(checks, diagCheck{
					Label:  "Discord permissions (channels)",
					Status: "ok",
					Detail: "Bot can list channels in the guild.",
				})
			} else if status == 403 {
				checks = append(checks, diagCheck{
					Label:  "Discord permissions (channels)",
					Status: "fail",
					Detail: tr(lang, "diagnostics.http_403_bot_cannot_list_channels"),
					Fix:    tr(lang, "diagnostics.in_discord_developer_portal_oauth2_add"),
				})
			} else {
				checks = append(checks, diagCheck{
					Label:  "Discord permissions (channels)",
					Status: "warn",
					Detail: fmt.Sprintf("HTTP %d.", status),
				})
			}

		}
	}

	checks = append(checks, buildForumSettingsCheck(
		lang,
		db,
		botTokenMissing,
		botTokenBlocked,
		blockedByMissingBotToken,
		blockedByBotToken,
		configureBotSettingsFix,
		botSettingsFix,
	))
	checks = append(checks, buildProjectDiscordResourceCheck(lang, db))

	var count int64
	if err := db.Raw("SELECT COUNT(*) FROM sqlite_master").Scan(&count).Error; err != nil {
		slog.Warn("Diagnostics SQLite check failed", "err", err)
		checks = append(checks, diagCheck{
			Label:  "Database (SQLite)",
			Status: "fail",
			Detail: "Query failed (database_error).",
			Fix:    "Check that the data/ volume is mounted and not corrupted.",
		})
	} else {
		checks = append(checks, diagCheck{
			Label:  "Database (SQLite)",
			Status: "ok",
			Detail: "Database is responsive.",
		})
	}

	dataInfo, err := os.Stat("./data")
	if err != nil || !dataInfo.IsDir() {
		checks = append(checks, diagCheck{
			Label:  "data/ directory available",
			Status: "fail",
			Detail: "Data directory is not available for inspection.",
			Fix:    "Ensure the data/ directory is mounted in docker-compose.yml.",
		})
	} else {
		checks = append(checks, diagCheck{
			Label:  "data/ directory available",
			Status: "ok",
			Detail: "Data directory is available for read-only inspection.",
		})
	}

	return checks
}

func buildProjectDiscordResourceCheck(lang string, db *gorm.DB) diagCheck {
	projects := model.ListProjects(db)
	label := tr(lang, "diagnostics.production_forum_resources")
	if len(projects) == 0 {
		return diagCheck{Label: label, Status: "warn", Detail: tr(lang, "diagnostics.no_connected_production_is_available_to"), Fix: tr(lang, "diagnostics.connect_a_production_then_rerun_diagnostics")}
	}
	for _, project := range projects {
		report := inspectProjectDiscordResources(project, db)
		if report.Error != "" {
			return diagCheck{Label: label, Status: "fail", Detail: fmt.Sprintf(t(lang, "%s: %s", "%s: %s"), project.Name, report.Error), Fix: tr(lang, "diagnostics.review_this_production_s_discord_guild")}
		}
		if !report.ForumConfigured {
			return diagCheck{Label: label, Status: "fail", Detail: trf(lang, "diagnostics.no_forum_settings_are_saved", project.Name), Fix: tr(lang, "diagnostics.open_this_production_s_forum_settings")}
		}
		if report.ChannelsStale {
			return diagCheck{Label: label, Status: "warn", Detail: trf(lang, "diagnostics.discord_rate_limiting_or_a_failed", project.Name), Fix: tr(lang, "diagnostics.use_refresh_channel_info_on_the")}
		}
		if report.HasStaleResources() {
			detail := trf(lang, "diagnostics.of_routed_forum_s_were_not", project.Name, report.MissingForumCount, report.RoutedForumCount, report.MissingTags)
			return diagCheck{Label: label, Status: "fail", Detail: detail, Fix: tr(lang, "diagnostics.open_the_forum_settings_confirm_the")}
		}
	}
	return diagCheck{Label: label, Status: "ok", Detail: tr(lang, "diagnostics.each_production_guild_routed_forum_and")}
}

func buildForumSettingsCheck(
	lang string,
	db *gorm.DB,
	botTokenMissing bool,
	botTokenBlocked bool,
	blockedByMissingBotToken string,
	blockedByBotToken string,
	configureBotSettingsFix string,
	botSettingsFix string,
) diagCheck {
	label := tr(lang, "diagnostics.forum_settings")

	if botTokenBlocked {
		return diagCheck{Label: label, Status: "warn", Detail: blockedByBotToken, Fix: botSettingsFix}
	}
	if botTokenMissing {
		return diagCheck{Label: label, Status: "warn", Detail: blockedByMissingBotToken, Fix: configureBotSettingsFix}
	}

	projects := model.ListProjects(db)
	if len(projects) == 0 {
		return diagCheck{
			Label:  label,
			Status: "warn",
			Detail: tr(lang, "diagnostics.forum_settings_readiness_cannot_be_confirmed"),
			Fix:    tr(lang, "diagnostics.connect_a_production_then_rerun_diagnostics"),
		}
	}

	incompleteProjects := []string{}
	missingProjects := []string{}
	for _, project := range projects {
		settings, ok, err := model.LoadProductionForumSettings(db, project.KitsuProjectID)
		if err != nil || !ok {
			missingProjects = append(missingProjects, project.Name)
			continue
		}
		if problems := model.ForumSettingsProblems(settings); len(problems) > 0 {
			incompleteProjects = append(incompleteProjects, project.Name)
		}
	}

	if len(incompleteProjects) > 0 || len(missingProjects) > 0 {
		detail := tr(lang, "diagnostics.some_projects_still_need_forum_settings")
		if len(incompleteProjects) > 0 {
			detail += " " + trf(lang, "diagnostics.incomplete_projects", strings.Join(incompleteProjects, ", "))
		}
		if len(missingProjects) > 0 {
			detail += " " + trf(lang, "diagnostics.projects_without_forum_settings", strings.Join(missingProjects, ", "))
		}
		return diagCheck{Label: label, Status: "fail", Detail: detail, Fix: tr(lang, "diagnostics.open_the_production_s_forum_settings_2")}
	}

	return diagCheck{Label: label, Status: "ok", Detail: tr(lang, "diagnostics.every_production_s_forum_settings_are")}
}

func buildKitsuRuntimeCheck(lang string, db *gorm.DB, kitsuHost, kitsuSettingsFix string) diagCheck {
	snap := Stats.Snapshot()
	pollingHealthy := !snap.LastPollTime.IsZero() && snap.LastPollErr == ""
	recentPolling := pollingHealthy && time.Since(snap.LastPollTime) <= 5*time.Minute

	label := tr(lang, "diagnostics.kitsu_runtime_check")
	jwtToken := strings.TrimSpace(os.Getenv("KitsuJWTToken"))
	if kitsuHost == "" {
		return diagCheck{
			Label:  label,
			Status: "fail",
			Detail: tr(lang, "diagnostics.kitsu_runtime_could_not_be_checked"),
			Fix:    kitsuSettingsFix,
		}
	}

	authStatus := 0
	authErr := ""
	if jwtToken != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		err := verifyDiagnosticsRuntimeToken(ctx, db, kitsuHost, jwtToken)
		if err != nil {
			authErr = connectionErrorClass(err)
		} else {
			authStatus = http.StatusOK
		}
	}

	if recentPolling {
		detail := tr(lang, "diagnostics.runtime_polling_is_healthy_the_last")
		detail = fmt.Sprintf(detail, formatDiagAge(snap.LastPollTime), snap.LastPollTaskCount)
		switch {
		case authStatus == 200:
			detail += " " + tr(lang, "diagnostics.the_direct_auth_check_also_succeeded")
		case authStatus == 404:
			detail += " " + tr(lang, "diagnostics.the_auth_endpoint_returned_http_404")
		case authErr != "":
			detail += " " + tr(lang, "diagnostics.the_direct_auth_check_could_not")
		}
		return diagCheck{Label: label, Status: "ok", Detail: detail}
	}

	if pollingHealthy {
		return diagCheck{
			Label:  label,
			Status: "warn",
			Detail: trf(lang, "diagnostics.runtime_polling_has_succeeded_but_the", formatDiagAge(snap.LastPollTime)),
			Fix:    kitsuSettingsFix,
		}
	}

	if snap.LastPollErr != "" {
		return diagCheck{
			Label:  label,
			Status: "fail",
			Detail: tr(lang, "diagnostics.the_most_recent_runtime_poll_failed") + snap.LastPollErr,
			Fix:    kitsuSettingsFix,
		}
	}

	if authStatus == 200 {
		return diagCheck{
			Label:  label,
			Status: "ok",
			Detail: tr(lang, "diagnostics.the_direct_auth_check_succeeded_runtime"),
		}
	}

	if authStatus == 404 {
		return diagCheck{
			Label:  label,
			Status: "warn",
			Detail: tr(lang, "diagnostics.the_auth_endpoint_returned_http_404_2"),
			Fix:    kitsuSettingsFix,
		}
	}

	if authErr != "" {
		return diagCheck{
			Label:  label,
			Status: "warn",
			Detail: tr(lang, "diagnostics.the_direct_auth_check_could_not_2") + authErr,
			Fix:    kitsuSettingsFix,
		}
	}

	if jwtToken == "" {
		return diagCheck{
			Label:  label,
			Status: "fail",
			Detail: tr(lang, "diagnostics.no_active_kitsu_runtime_session_was"),
			Fix:    kitsuSettingsFix,
		}
	}

	return diagCheck{
		Label:  label,
		Status: "warn",
		Detail: tr(lang, "diagnostics.the_direct_auth_check_and_runtime"),
		Fix:    kitsuSettingsFix,
	}
}

func verifyDiagnosticsRuntimeToken(ctx context.Context, db *gorm.DB, kitsuHost, token string) error {
	apiOverride := ""
	if db != nil {
		apiOverride = model.GetSetting(db, KitsuAPIBaseURLSettingKey)
	}
	connection, err := ResolveKitsuConnection(ctx, kitsuHost, apiOverride)
	if err != nil {
		return err
	}
	return VerifyKitsuToken(ctx, connection, token)
}

func buildProjectDeliveryState(lang string, db *gorm.DB, apiPath string) projectDeliveryState {
	state := projectDeliveryState{
		SummaryStatus: "warn",
		Summary:       tr(lang, "diagnostics.not_verified"),
		Detail:        tr(lang, "diagnostics.confirm_delivery_per_project"),
		Fix:           tr(lang, "diagnostics.when_ready_send_one_test_notification"),
		APIPath:       apiPath,
	}

	projects := model.ListProjects(db)
	if len(projects) == 0 {
		state.Fix = tr(lang, "diagnostics.open_the_production_s_forum_settings")
		return state
	}

	verified := strings.EqualFold(strings.TrimSpace(model.GetSetting(db, setupTestNotificationVerifiedKey)), "true")
	verifiedProjectID := strings.TrimSpace(model.GetSetting(db, setupTestNotificationProjectKey))
	verifiedAt := strings.TrimSpace(model.GetSetting(db, setupTestNotificationAtKey))
	verifiedAtLabel := ""
	if ts, err := time.Parse(time.RFC3339, verifiedAt); err == nil {
		verifiedAtLabel = ts.Format("2006-01-02 15:04")
	}

	allReady := true
	anyVerified := false
	for _, project := range projects {
		item := projectDeliveryItem{
			ProjectID:   project.KitsuProjectID,
			ProjectName: project.Name,
			Status:      "warn",
			Summary:     tr(lang, "diagnostics.not_verified"),
			Detail:      tr(lang, "diagnostics.no_successful_test_notification_has_been"),
			CanSend:     true,
		}

		if settings, ok, err := model.LoadProductionForumSettings(db, project.KitsuProjectID); err == nil && ok {
			seen := map[string]bool{}
			for _, route := range settings.Routes {
				forumID := strings.TrimSpace(route.ForumChannelID)
				if forumID == "" || seen[forumID] {
					continue
				}
				seen[forumID] = true
				item.Destinations = append(item.Destinations, projectDeliveryDestination{
					ChannelID:   forumID,
					ChannelName: strings.TrimPrefix(strings.TrimSpace(route.ForumChannelName), "#"),
				})
			}
			if len(item.Destinations) > 0 {
				item.Detail = tr(lang, "diagnostics.delivery_uses_the_production_s_forum")
			}
		}

		if len(item.Destinations) == 0 {
			item.Status = "fail"
			item.Summary = tr(lang, "diagnostics.forum_missing")
			item.Detail = tr(lang, "diagnostics.this_project_has_no_forum_routed")
			allReady = false
		}

		if verified && verifiedProjectID == project.KitsuProjectID {
			item.Status = "ok"
			item.Summary = tr(lang, "diagnostics.verified")
			item.Detail = tr(lang, "diagnostics.a_successful_test_notification_has_been")
			item.LastVerified = verifiedAtLabel
			anyVerified = true
		}

		state.Projects = append(state.Projects, item)
	}

	switch {
	case !allReady:
		state.SummaryStatus = "fail"
		state.Summary = tr(lang, "diagnostics.needs_setup")
		state.Detail = tr(lang, "diagnostics.some_projects_still_have_no_forum")
		state.Fix = tr(lang, "diagnostics.open_each_project_s_forum_settings")
	case anyVerified:
		state.SummaryStatus = "ok"
		state.Summary = tr(lang, "diagnostics.verified")
		state.Detail = tr(lang, "diagnostics.a_successful_test_notification_is_already")
	}

	return state
}

func renderDiagRow(lang string, c diagCheck) string {
	icon := "✓"
	markClass := "ok"
	rowClass := "diag-ok"
	if c.Status == "warn" {
		icon = "⚠"
		markClass = "warn"
		rowClass = "diag-warn"
	} else if c.Status == "fail" {
		icon = "✕"
		markClass = "fail"
		rowClass = "diag-fail"
	}
	fix := ""
	if c.Fix != "" {
		fix = `<div class="diag-fix">` + html.EscapeString(tr(lang, "diagnostics.action")+c.Fix) + `</div>`
	}
	return fmt.Sprintf(
		`<tr class="diag-row %s"><td class="diag-icon"><span class="diag-mark %s">%s</span></td><td><strong>%s</strong><div class="diag-detail">%s</div>%s</td></tr>`,
		rowClass, markClass, icon, html.EscapeString(c.Label), html.EscapeString(c.Detail), fix,
	)
}

func renderDiagGroups(lang string, checks []diagCheck) string {
	var kitsuChecks []diagCheck
	var discordChecks []diagCheck
	var storageChecks []diagCheck

	for _, c := range checks {
		switch c.Label {
		case "Kitsu hostname", "Kitsu server reachable", "Kitsu runtime check":
			kitsuChecks = append(kitsuChecks, c)
		case "Database (SQLite)", "data/ directory available":
			storageChecks = append(storageChecks, c)
		default:
			if strings.Contains(c.Label, "Discord") || strings.Contains(c.Label, "Production ") {
				discordChecks = append(discordChecks, c)
			} else {
				storageChecks = append(storageChecks, c)
			}
		}
	}

	type diagGroup struct {
		Title string
		Rows  []diagCheck
	}
	groups := []diagGroup{
		{Title: "Kitsu", Rows: kitsuChecks},
		{Title: "Discord", Rows: discordChecks},
		{Title: tr(lang, "diagnostics.storage_db"), Rows: storageChecks},
	}

	var out strings.Builder
	for _, group := range groups {
		if len(group.Rows) == 0 {
			continue
		}
		var rows strings.Builder
		for _, item := range group.Rows {
			rows.WriteString(renderDiagRow(lang, item))
		}
		out.WriteString(fmt.Sprintf(`
<div class="section-card glass">
  <h3>%s</h3>
  <div class="table-wrap">
    <table><tbody>%s</tbody></table>
  </div>
</div>`, esc(group.Title), rows.String()))
	}
	return out.String()
}

func renderProjectDeliverySelectorCard(lang string, state projectDeliveryState) string {
	pillClass := "warn"
	if state.SummaryStatus == "ok" {
		pillClass = "ok"
	} else if state.SummaryStatus == "fail" {
		pillClass = "bad"
	}

	fixHTML := ""
	if state.Fix != "" {
		fixHTML = `<div class="diag-state-note">` + esc(state.Fix) + `</div>`
	}

	verifiedCount := 0
	unverifiedCount := 0
	selectedProjectID := ""
	selectedSummary := ""
	selectedLastVerified := "-"
	selectedPillClass := "warn"
	selectedCanSend := false
	options := make([]string, 0, len(state.Projects))
	destinationData := make(map[string][]projectDeliveryDestination, len(state.Projects))

	for _, item := range state.Projects {
		if item.Status == "ok" {
			verifiedCount++
		} else {
			unverifiedCount++
		}

		itemPillClass := "warn"
		if item.Status == "ok" {
			itemPillClass = "ok"
		} else if item.Status == "fail" {
			itemPillClass = "bad"
		}

		lastVerified := item.LastVerified
		if lastVerified == "" {
			lastVerified = "-"
		}

		if selectedProjectID == "" {
			selectedProjectID = item.ProjectID
			selectedSummary = item.Summary
			selectedLastVerified = lastVerified
			selectedPillClass = itemPillClass
			selectedCanSend = item.CanSend
		}

		options = append(options, fmt.Sprintf(
			`<option value="%s" data-project-name="%s" data-summary="%s" data-detail="%s" data-last-verified="%s" data-pill-class="%s" data-can-send="%t">%s</option>`,
			esc(item.ProjectID),
			esc(item.ProjectName),
			esc(item.Summary),
			esc(item.Detail),
			esc(lastVerified),
			esc(itemPillClass),
			item.CanSend,
			esc(item.ProjectName),
		))
		destinationData[item.ProjectID] = item.Destinations
	}
	destinationJSON, _ := json.Marshal(destinationData)
	destinationJSONText := strings.ReplaceAll(string(destinationJSON), "</", "<\\/")

	summaryChips := fmt.Sprintf(
		`<div class="button-row" style="margin-top:12px"><span class="status-pill ok">%s</span><span class="status-pill %s">%s</span></div>`,
		esc(trf(lang, "diagnostics.verified_2", verifiedCount)),
		map[bool]string{true: "warn", false: "ok"}[unverifiedCount > 0],
		esc(trf(lang, "diagnostics.unverified", unverifiedCount)),
	)

	return fmt.Sprintf(`
<div class="section-card glass diag-state-card">
  <div class="diag-state-head">
    <div>
      <h3>%s</h3>
      <div class="diag-state-body">
        <p>%s</p>
        %s
      </div>
    </div>
    <span class="status-pill %s">%s</span>
  </div>
  %s
  <div class="diag-project-list">
    <div class="diag-project-item">
      <label for="diagProjectSelect">%s</label>
      <select id="diagProjectSelect">%s</select>
      <label for="diagDestinationSelect">%s</label>
      <select id="diagDestinationSelect"><option value="">%s</option></select>
      <p class="diag-state-note">%s</p>
      <div class="diag-project-head">
        <div>
          <div class="diag-project-meta" id="diagProjectLastVerified">%s%s</div>
        </div>
        <span class="status-pill %s" id="diagProjectBadge">%s</span>
      </div>
      <div class="diag-project-actions">
        <button class="btn" type="button" id="diagProjectTestButton" data-project-id="%s"%s>%s</button>
      </div>
      <div class="diag-state-note" id="diagProjectFeedback" hidden></div>
    </div>
  </div>
</div>
<script>
(function(){
  var select = document.getElementById('diagProjectSelect');
  var button = document.getElementById('diagProjectTestButton');
  var destination = document.getElementById('diagDestinationSelect');
  var badge = document.getElementById('diagProjectBadge');
  var verified = document.getElementById('diagProjectLastVerified');
  var feedback = document.getElementById('diagProjectFeedback');
  if (!select || !destination || !button || !badge || !verified || !feedback) { return; }
  var destinationData = %s;
  var original = button.textContent;

  function syncSelectedProject() {
    var option = select.options[select.selectedIndex];
    if (!option) { return; }
    button.setAttribute('data-project-id', option.value);
    destination.innerHTML = '<option value="">%s</option>';
    (destinationData[option.value] || []).forEach(function(item){
      var destinationOption = document.createElement('option');
      destinationOption.value = String(item.channel_id);
      destinationOption.textContent = '#' + item.channel_name;
      destination.appendChild(destinationOption);
    });
    button.disabled = option.getAttribute('data-can-send') !== 'true' || !destination.value;
    verified.textContent = %q + (option.getAttribute('data-last-verified') || '-');
    badge.className = 'status-pill ' + (option.getAttribute('data-pill-class') || 'warn');
    badge.textContent = option.getAttribute('data-summary') || '';
    feedback.hidden = true;
    feedback.textContent = '';
  }

  select.addEventListener('change', syncSelectedProject);
  destination.addEventListener('change', function(){ button.disabled = !destination.value || select.options[select.selectedIndex].getAttribute('data-can-send') !== 'true'; });
  syncSelectedProject();

  button.addEventListener('click', async function(){
    if (button.disabled) { return; }
    button.disabled = true;
    button.textContent = %q;
    feedback.hidden = true;
    feedback.textContent = '';
    try {
      var resp = await fetch(%q, {
        method: 'POST',
        credentials: 'same-origin',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ project_id: button.getAttribute('data-project-id'), destination_forum: destination.value })
      });
      var data = await resp.json();
      if (!resp.ok || data.error) {
        throw new Error(data.error || ('HTTP ' + resp.status));
      }
      var selected = select.options[select.selectedIndex];
      var nowLabel = new Date().toLocaleString();
      if (selected) {
        selected.setAttribute('data-summary', %q);
        selected.setAttribute('data-last-verified', nowLabel);
        selected.setAttribute('data-pill-class', 'ok');
      }
      badge.className = 'status-pill ok';
      badge.textContent = %q;
      verified.textContent = %q + nowLabel;
      feedback.hidden = false;
      feedback.textContent = %q;
    } catch (err) {
      badge.className = 'status-pill warn';
      badge.textContent = %q;
      feedback.hidden = false;
      feedback.textContent = %q + (err && err.message ? err.message : 'unknown error');
    } finally {
      button.disabled = false;
      button.textContent = original;
    }
  });
})();
</script>`,
		esc(tr(lang, "diagnostics.test_notification")),
		esc(state.Detail),
		fixHTML,
		pillClass,
		esc(state.Summary),
		summaryChips,
		esc(tr(lang, "diagnostics.production_to_verify")),
		strings.Join(options, ""),
		esc(tr(lang, "diagnostics.test_destination")),
		html.EscapeString(tr(lang, "production_routing.select_destination")),
		esc(tr(lang, "diagnostics.sends_one_test_notification_only_to")),
		esc(tr(lang, "diagnostics.last_verified")),
		esc(selectedLastVerified),
		selectedPillClass,
		esc(selectedSummary),
		esc(selectedProjectID),
		map[bool]string{true: "", false: " disabled"}[selectedCanSend],
		esc(tr(lang, "diagnostics.send_test_notification")),
		destinationJSONText,
		html.EscapeString(tr(lang, "production_routing.select_destination")),
		tr(lang, "diagnostics.last_verified"),
		tr(lang, "diagnostics.sending"),
		state.APIPath,
		tr(lang, "diagnostics.verified"),
		tr(lang, "diagnostics.verified"),
		tr(lang, "diagnostics.last_verified"),
		tr(lang, "diagnostics.a_test_notification_was_sent_confirm"),
		tr(lang, "diagnostics.not_verified"),
		tr(lang, "diagnostics.the_test_notification_could_not_be"),
	)
}

func diagnosticsAPIBase(r *http.Request) string {
	if r != nil && strings.HasPrefix(r.URL.Path, "/bot/") {
		return "/bot"
	}
	return ""
}

func formatDiagAge(ts time.Time) string {
	if ts.IsZero() {
		return "unknown"
	}
	d := time.Since(ts)
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	}
}
