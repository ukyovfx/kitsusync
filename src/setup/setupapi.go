package setup

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"app/src/api/discord"
	"app/src/api/kitsu"
	"app/src/model"
	"gorm.io/gorm"
)

// --- Response types for /api/setup/* ---

// SetupStatusResponse is the response body for GET /api/setup/status.
type SetupStatusResponse struct {
	Kitsu                KitsuStatusInfo       `json:"kitsu"`
	Discord              DiscordStatusInfo     `json:"discord"`
	Poller               PollerStatusInfo      `json:"poller"`
	Project              ProjectStatusInfo     `json:"project"`
	Projects             []ProjectGuildHealth  `json:"projects,omitempty"`
	Diagnostics          SetupDiagnostics      `json:"diagnostics,omitempty"`
	ProjectSetupApplied  bool                  `json:"project_setup_applied"`
	NotificationVerified bool                  `json:"notification_verified"`
	SetupComplete        bool                  `json:"setup_complete"`
	SetupWarnings        []string              `json:"setup_warnings"`
	IncompleteReasons    []string              `json:"incomplete_reasons,omitempty"`
	Readiness            NotificationReadiness `json:"readiness"`
}

type NotificationReadiness struct {
	KitsuConfigured              bool   `json:"kitsu_configured"`
	KitsuConnected               bool   `json:"kitsu_connected"`
	KitsuReady                   bool   `json:"kitsu_ready"`
	DiscordBotConfigured         bool   `json:"discord_bot_configured"`
	DiscordAPIValidated          bool   `json:"discord_api_validated"`
	ProductionRoutingConfigured  bool   `json:"production_routing_configured"`
	OverallNotificationReadiness string `json:"overall_notification_readiness"`
}

// KitsuStatusInfo holds the current Kitsu connectivity and auth state.
type KitsuStatusInfo struct {
	Configured      bool    `json:"configured"`
	Reachable       bool    `json:"reachable"`
	Authenticated   bool    `json:"authenticated"`
	DiscoverySource string  `json:"discovery_source,omitempty"`
	Error           *string `json:"error"`
}

// DiscordStatusInfo holds the current Discord bot and guild state.
type DiscordStatusInfo struct {
	Configured  bool                  `json:"configured"`
	BotValid    bool                  `json:"bot_valid"`
	BotID       string                `json:"bot_id,omitempty"`
	BotName     string                `json:"bot_name,omitempty"`
	GuildValid  bool                  `json:"guild_valid"`
	GuildName   string                `json:"guild_name,omitempty"`
	Permissions DiscordPermissionInfo `json:"permissions"`
	Error       *string               `json:"error"`
}

// DiscordPermissionInfo reports which critical bot permissions are confirmed.
type DiscordPermissionInfo struct {
	ManageChannels        bool `json:"manage_channels"`
	ManageWebhooks        bool `json:"manage_webhooks"`
	CreatePublicThreads   bool `json:"create_public_threads"`
	SendMessagesInThreads bool `json:"send_messages_in_threads"`
}

func discordPermissionInfoFromBits(perms uint64) DiscordPermissionInfo {
	const administrator = uint64(1 << 3)
	const manageChannels = uint64(1 << 4)
	const manageWebhooks = uint64(1 << 29)
	isAdministrator := perms&administrator != 0
	return DiscordPermissionInfo{
		ManageChannels: isAdministrator || perms&manageChannels != 0,
		ManageWebhooks: isAdministrator || perms&manageWebhooks != 0,
	}
}

type discordRolePermission struct {
	ID          string `json:"id"`
	Permissions string `json:"permissions"`
}

func discordPermissionsFromRoles(guildID string, roles []discordRolePermission, memberRoleIDs []string) (DiscordPermissionInfo, error) {
	memberRoles := make(map[string]bool, len(memberRoleIDs))
	for _, roleID := range memberRoleIDs {
		memberRoles[strings.TrimSpace(roleID)] = true
	}

	var permissions uint64
	roleFound := false
	for _, role := range roles {
		roleID := strings.TrimSpace(role.ID)
		if roleID != strings.TrimSpace(guildID) && !memberRoles[roleID] {
			continue
		}
		value, err := strconv.ParseUint(strings.TrimSpace(role.Permissions), 10, 64)
		if err != nil {
			return DiscordPermissionInfo{}, fmt.Errorf("discord role permissions were not numeric")
		}
		permissions |= value
		roleFound = true
	}
	if !roleFound {
		return DiscordPermissionInfo{}, fmt.Errorf("discord bot roles were not available")
	}

	const administrator = uint64(1 << 3)
	if permissions&administrator != 0 {
		return DiscordPermissionInfo{ManageChannels: true, ManageWebhooks: true, CreatePublicThreads: true, SendMessagesInThreads: true}, nil
	}
	return DiscordPermissionInfo{
		ManageChannels:        permissions&(1<<4) != 0,
		ManageWebhooks:        permissions&(1<<29) != 0,
		CreatePublicThreads:   permissions&(1<<35) != 0,
		SendMessagesInThreads: permissions&(1<<38) != 0,
	}, nil
}

// discordPermissionBitsFromRoles is kept for focused legacy unit tests; the
// effective permission calculation intentionally ignores member.Permissions.
func discordPermissionBitsFromRoles(guildID string, memberRoleIDs []string, rolePermissions map[string]string, _ string) uint64 {
	roles := make([]discordRolePermission, 0, len(rolePermissions))
	for id, permissions := range rolePermissions {
		roles = append(roles, discordRolePermission{ID: id, Permissions: permissions})
	}
	info, err := discordPermissionsFromRoles(guildID, roles, memberRoleIDs)
	if err != nil {
		return 0
	}
	var bits uint64
	if info.ManageChannels {
		bits |= 1 << 4
	}
	if info.ManageWebhooks {
		bits |= 1 << 29
	}
	return bits
}

func fetchDiscordEffectivePermissions(guildID, botUserID, botToken string) (DiscordPermissionInfo, error) {
	rolesBody, status, err := botDo("GET", discordAPI+"/guilds/"+url.PathEscape(guildID)+"/roles", nil, botToken)
	if err != nil {
		return DiscordPermissionInfo{}, err
	}
	if status != http.StatusOK {
		return DiscordPermissionInfo{}, fmt.Errorf("Discord roles request returned HTTP %d", status)
	}
	var roles []discordRolePermission
	if err := json.Unmarshal(rolesBody, &roles); err != nil {
		return DiscordPermissionInfo{}, fmt.Errorf("Discord roles response was invalid")
	}

	memberBody, status, err := botDo("GET", discordAPI+"/guilds/"+url.PathEscape(guildID)+"/members/"+url.PathEscape(botUserID), nil, botToken)
	if err != nil {
		return DiscordPermissionInfo{}, err
	}
	if status != http.StatusOK {
		return DiscordPermissionInfo{}, fmt.Errorf("Discord bot member request returned HTTP %d", status)
	}
	var member struct {
		Roles []string `json:"roles"`
	}
	if err := json.Unmarshal(memberBody, &member); err != nil {
		return DiscordPermissionInfo{}, fmt.Errorf("Discord bot member response was invalid")
	}
	return discordPermissionsFromRoles(guildID, roles, member.Roles)
}

// PollerStatusInfo describes the poller's last known state.
type PollerStatusInfo struct {
	Running         bool       `json:"running"`
	LastPollAt      *time.Time `json:"last_poll_at"`
	LastTaskCount   int        `json:"last_task_count"`
	LastError       *string    `json:"last_error"`
	PollIntervalSec int        `json:"poll_interval_sec"`
}

// ProjectStatusInfo describes configured project state in the DB.
type ProjectStatusInfo struct {
	Selected     bool   `json:"selected"`
	ProjectID    string `json:"project_id,omitempty"`
	ProjectName  string `json:"project_name,omitempty"`
	Template     string `json:"template,omitempty"`
	ChannelCount int    `json:"channel_count"`
	WebhookCount int    `json:"webhook_count"`
}

type ProjectGuildHealth struct {
	ProjectID       string `json:"project_id"`
	ProjectName     string `json:"project_name"`
	GuildID         string `json:"guild_id,omitempty"`
	GuildValid      bool   `json:"guild_valid"`
	PermissionValid bool   `json:"permission_valid"`
	ForumHealth     string `json:"forum_health"`
	ResourceHealth  string `json:"resource_health"`
	MissingForums   int    `json:"missing_forum_count"`
	MissingTags     int    `json:"missing_tag_count"`
}

// SetupProjectItem is one entry in the GET /api/setup/projects response.
type SetupProjectItem struct {
	ProjectID     string `json:"project_id"`
	ProjectName   string `json:"project_name"`
	TaskTypeCount int    `json:"task_type_count"`
	IsConfigured  bool   `json:"is_configured"`
	GuildID       string `json:"guild_id,omitempty"`
}

type PreviewProjectRequest struct {
	ProjectID       string            `json:"project_id"`
	Template        string            `json:"template"`
	Language        string            `json:"language"`
	GuildID         string            `json:"guild_id"`
	Mode            string            `json:"mode"`
	ChannelBindings map[string]string `json:"channel_bindings,omitempty"`
}

type PreviewProjectChannel struct {
	Name      string   `json:"name"`
	TaskTypes []string `json:"task_types"`
}

type PreviewProjectResponse struct {
	OK                bool                    `json:"ok"`
	ProjectID         string                  `json:"project_id"`
	ProjectName       string                  `json:"project_name,omitempty"`
	DiscordServerName string                  `json:"discord_server_name,omitempty"`
	GuildID           string                  `json:"guild_id,omitempty"`
	CategoryName      string                  `json:"category_name,omitempty"`
	ChannelsToCreate  []PreviewProjectChannel `json:"channels_to_create,omitempty"`
	ChannelsToReuse   []PreviewProjectChannel `json:"channels_to_reuse,omitempty"`
	WebhooksToCreate  int                     `json:"webhooks_to_create"`
	Warnings          []string                `json:"warnings,omitempty"`
	Error             *string                 `json:"error,omitempty"`
}

// TestKitsuRequest is the request body for POST /api/setup/test-kitsu.
type TestKitsuRequest struct {
	Hostname string `json:"hostname"`
	Email    string `json:"email"`
	Password string `json:"password"`
}

// TestKitsuResponse is the response body for POST /api/setup/test-kitsu.
type TestKitsuResponse struct {
	Reachable     bool `json:"reachable"`
	Authenticated bool `json:"authenticated"`
	// Saved is true when the credentials were stored for runtime use. TestOnly
	// is true when the tested host is not the configured connection target, so
	// the credentials were verified and then discarded.
	Saved    bool    `json:"saved"`
	TestOnly bool    `json:"test_only"`
	Error    *string `json:"error"`
}

// isConfiguredKitsuTarget reports whether hostname is the connection target
// already configured by the operator: the pinned KITSU_HOSTNAME when there is
// one, otherwise the saved kitsu.hostname. Nothing configured means no match.
func isConfiguredKitsuTarget(db *gorm.DB, hostname string) bool {
	configured, pinned := operatorPinnedKitsuHost()
	if !pinned && db != nil {
		configured = model.GetSetting(db, "kitsu.hostname")
	}
	configured = normalizeKitsuHostname(configured)
	candidate := normalizeKitsuHostname(hostname)
	return configured != "" && candidate != "" && sameKitsuEndpoint(configured, candidate)
}

var setupProbeLimiter = struct {
	sync.Mutex
	started map[string][]time.Time
}{started: make(map[string][]time.Time)}

// requirePOST rejects every non-POST request before the body is read, so a
// GET carrying a JSON body can never reach a handler that writes settings.
func requirePOST(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusMethodNotAllowed)
			_, _ = w.Write([]byte(`{"error":"method not allowed"}`))
			return
		}
		next(w, r)
	}
}

func allowSetupProbe(r *http.Request) bool {
	key := "local"
	if r != nil {
		key = strings.TrimSpace(r.RemoteAddr)
		if host, _, err := net.SplitHostPort(key); err == nil {
			key = host
		}
		if key == "" {
			key = "local"
		}
	}
	now := time.Now()
	setupProbeLimiter.Lock()
	defer setupProbeLimiter.Unlock()
	if _, known := setupProbeLimiter.started[key]; !known {
		makeRoomForRateKey(setupProbeLimiter.started, now, time.Minute, maxRateLimitKeys)
	}
	entries := setupProbeLimiter.started[key][:0]
	for _, at := range setupProbeLimiter.started[key] {
		if now.Sub(at) < time.Minute {
			entries = append(entries, at)
		}
	}
	if len(entries) >= 6 {
		setupProbeLimiter.started[key] = entries
		return false
	}
	setupProbeLimiter.started[key] = append(entries, now)
	return true
}

// TestDiscordRequest is the request body for POST /api/setup/test-discord.
type TestDiscordRequest struct {
	BotToken string `json:"bot_token"`
	GuildID  string `json:"guild_id"`
}

// TestDiscordResponse is the response body for POST /api/setup/test-discord.
type TestDiscordResponse struct {
	BotValid    bool                  `json:"bot_valid"`
	BotName     string                `json:"bot_name,omitempty"`
	GuildValid  bool                  `json:"guild_valid"`
	GuildName   string                `json:"guild_name,omitempty"`
	Permissions DiscordPermissionInfo `json:"permissions"`
	Error       *string               `json:"error"`
}

type TestNotificationRequest struct {
	ProjectID        string `json:"project_id"`
	DestinationForum string `json:"destination_forum"`
	Message          string `json:"message"`
}

type TestNotificationResponse struct {
	OK                   bool    `json:"ok"`
	ProjectID            string  `json:"project_id"`
	ProjectName          string  `json:"project_name,omitempty"`
	MessageID            string  `json:"message_id,omitempty"`
	NotificationVerified bool    `json:"notification_verified"`
	Error                *string `json:"error"`
}

// --- Handlers ---

// SetupStatusHandler handles GET /api/setup/status.
// Returns a unified JSON snapshot of Kitsu, Discord, Poller, and Project readiness.
func SetupStatusHandler(db *gorm.DB, pollIntervalSec int, refreshCreds func() (kitsuHost, botToken, guildID, webhookURL string)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		kitsuHost, botToken, guildID, _ := refreshCreds()
		snapshot := BuildSetupDiagnostics(db, refreshCreds)
		kitsuDiscovery := DiscoverKitsuHost(db)
		kitsuStatus := checkKitsuStatus(kitsuHost)
		kitsuStatus.DiscoverySource = kitsuDiscovery.Source
		resp := SetupStatusResponse{
			Kitsu:                kitsuStatus,
			Discord:              buildProjectAwareDiscordStatus(db, botToken, guildID),
			Poller:               buildPollerStatus(pollIntervalSec),
			Project:              buildProjectStatus(db),
			Projects:             buildProjectGuildHealth(db, botToken, guildID),
			Diagnostics:          snapshot,
			ProjectSetupApplied:  snapshot.ProjectSetupApplied,
			NotificationVerified: snapshot.NotificationVerified,
		}
		resp.SetupComplete = snapshot.SetupComplete
		resp.SetupWarnings = append(resp.SetupWarnings, snapshot.Warnings...)
		resp.IncompleteReasons = incompleteReasons(snapshot)
		resp.Readiness = NotificationReadiness{
			KitsuConfigured:              snapshot.Kitsu.Status != SetupError && snapshot.Kitsu.Summary != "Unknown",
			KitsuConnected:               snapshot.Kitsu.Status == SetupOK,
			KitsuReady:                   snapshot.Kitsu.Status == SetupOK,
			DiscordBotConfigured:         checkSetupToken(snapshot.Env),
			DiscordAPIValidated:          snapshot.Discord.Status == SetupOK,
			ProductionRoutingConfigured:  snapshot.ProductionRoutingConfigured,
			OverallNotificationReadiness: snapshot.OverallNotificationReadiness,
		}
		json.NewEncoder(w).Encode(resp)
	}
}

func checkSetupToken(checks []SetupCheck) bool {
	for _, check := range checks {
		if check.Key == "discord_bot_token" {
			return check.Status == SetupOK
		}
	}
	return false
}

// ProjectsHandler handles GET /api/setup/projects.
// Returns all Kitsu projects enriched with task type count and DB configuration state.
func ProjectsHandler(db *gorm.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		kitsuProjects := kitsu.GetProjects()
		taskTypeCount := len(kitsu.GetTaskTypes().Each)

		configured := model.ListProjects(db)
		configuredByID := make(map[string]model.Project, len(configured))
		for _, p := range configured {
			configuredByID[p.KitsuProjectID] = p
		}

		out := make([]SetupProjectItem, 0, len(kitsuProjects.Each))
		for _, p := range kitsuProjects.Each {
			cfg, ok := configuredByID[p.ID]
			out = append(out, SetupProjectItem{
				ProjectID:     p.ID,
				ProjectName:   strings.TrimSpace(p.Name),
				TaskTypeCount: taskTypeCount,
				IsConfigured:  ok,
				GuildID:       strings.TrimSpace(cfg.DiscordGuildID),
			})
		}

		json.NewEncoder(w).Encode(out)
	}
}

// TestNotificationHandler posts one test card into a Production's configured
// forum and marks the setup as verified.
func TestNotificationHandler(db *gorm.DB, refreshCreds func() (kitsuHost, botToken, guildID, webhookURL string)) http.HandlerFunc {
	return requirePOST(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		var req TestNotificationRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			errStr := "invalid request body"
			json.NewEncoder(w).Encode(TestNotificationResponse{Error: &errStr})
			return
		}

		projectID := strings.TrimSpace(req.ProjectID)
		if projectID == "" {
			projects := model.ListProjects(db)
			if len(projects) == 1 {
				projectID = projects[0].KitsuProjectID
			}
		}
		if projectID == "" {
			errStr := "project_id is required"
			json.NewEncoder(w).Encode(TestNotificationResponse{Error: &errStr})
			return
		}

		project := model.FindProjectByKitsuID(db, projectID)
		if project == nil {
			errStr := "project not found"
			json.NewEncoder(w).Encode(TestNotificationResponse{ProjectID: projectID, Error: &errStr})
			return
		}

		settings, ok, err := model.LoadProductionForumSettings(db, projectID)
		if err != nil || !ok {
			errStr := "this project has no forum settings saved"
			json.NewEncoder(w).Encode(TestNotificationResponse{ProjectID: projectID, Error: &errStr})
			return
		}
		forum, err := testNotificationForum(settings, req.DestinationForum)
		if err != nil {
			errStr := err.Error()
			json.NewEncoder(w).Encode(TestNotificationResponse{ProjectID: projectID, Error: &errStr})
			return
		}

		_, botToken, _, _ := refreshCreds()
		payload := testNotificationPayload(*project, req.Message)
		thread, err := discord.CreateForumThread(botToken, forum.ForumChannelID, discord.ForumThreadCreate{
			Name:    testNotificationThreadName(*project),
			Message: discord.ForumFirstMessage(payload),
		})
		if err != nil {
			slog.Warn("Test notification send failed", "project_id", safeLogField(projectID), "error_class", connectionErrorClass(err), "err", safeLogField(err.Error()))
			errStr := "test notification failed to send (" + connectionErrorClass(err) + ")"
			json.NewEncoder(w).Encode(TestNotificationResponse{ProjectID: projectID, Error: &errStr})
			return
		}

		model.SetSetting(db, setupTestNotificationVerifiedKey, "true")
		model.SetSetting(db, setupTestNotificationProjectKey, projectID)
		model.SetSetting(db, setupTestNotificationAtKey, time.Now().Format(time.RFC3339))

		json.NewEncoder(w).Encode(TestNotificationResponse{
			OK:                   true,
			ProjectID:            projectID,
			ProjectName:          project.Name,
			MessageID:            thread.ID,
			NotificationVerified: true,
		})
	})
}

// testNotificationForum picks the forum a test post goes into: the explicitly
// selected routed forum, or the Production's single routed forum. A Production
// with several routed forums must name one, so a test never lands in an
// unintended forum.
func testNotificationForum(settings model.ProductionForumSettings, requested string) (model.ProductionForumRoute, error) {
	requested = strings.TrimSpace(requested)
	var routes []model.ProductionForumRoute
	seen := map[string]bool{}
	for _, route := range settings.Routes {
		forumID := strings.TrimSpace(route.ForumChannelID)
		if forumID == "" || seen[forumID] {
			continue
		}
		if requested != "" && forumID != requested {
			continue
		}
		seen[forumID] = true
		routes = append(routes, route)
	}
	switch {
	case len(routes) == 0 && requested != "":
		return model.ProductionForumRoute{}, fmt.Errorf("the selected forum is not routed for this project")
	case len(routes) == 0:
		return model.ProductionForumRoute{}, fmt.Errorf("this project has no forum routed for notifications")
	case len(routes) > 1:
		return model.ProductionForumRoute{}, fmt.Errorf("select which forum the test notification goes to")
	}
	return routes[0], nil
}

// testNotificationThreadName is the visible title of the test post, so the
// operator can find and delete it in Discord.
func testNotificationThreadName(project model.Project) string {
	lang := discord.NotificationLanguage(project.Language)
	return "[KitsuSync] " + discord.NotificationText(lang, "notifications.test_thread_name", "KitsuSync test notification", "KitsuSync テスト通知")
}

func testNotificationPayload(project model.Project, message string) discord.Payload {
	notificationLanguage := discord.NotificationLanguage(project.Language)
	text := func(key, english, japanese string) string {
		return discord.NotificationText(notificationLanguage, key, english, japanese)
	}
	comment := strings.TrimSpace(message)
	comment = strings.ReplaceAll(comment, "@", "＠")
	if comment == "" {
		comment = text("notifications.test_thread_name", "KitsuSync test notification", "KitsuSync テスト通知")
	}
	return discord.RenderNotificationPayload(discord.Template{
		ProjectName: project.Name, EntityType: text("notifications.test_entity_type", "Production", "プロダクション"), ParentName: project.Name,
		TaskType: text("notifications.test_task_type", "Animation", "アニメーション"), CardContext: text("notifications.test_card_context", "Test notification", "テスト通知"),
		CurrentStatus: "WFA", StatusUpper: "WFA", StatusEmoji: "👀",
		StatusMessage: text("notifications.test_status_message", "Please review this test notification.", "テスト通知を確認してください。"), CommentContent: comment,
		CommentLabel: text("notifications.label_comment", "Comment", "コメント"), AssigneesStr: text("notifications.assignees_unassigned", "Unassigned", "未割り当て"),
		AssigneeLabel: text("notifications.label_assignee", "Assignee", "担当"), NotificationLanguage: notificationLanguage,
		AllowedUserIDs: []string{}, Color: 0xD4A72C,
	}, "rich")
}

// TestKitsuHandler handles POST /api/setup/test-kitsu.
// Verifies connectivity and authentication against a provided Kitsu endpoint.
func TestKitsuHandler(db *gorm.DB, onRuntimeConfigured ...func()) http.HandlerFunc {
	return requirePOST(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if !allowSetupProbe(r) {
			w.WriteHeader(http.StatusTooManyRequests)
			writeTestKitsuError(w, "probe rate limit exceeded")
			return
		}

		var req TestKitsuRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeTestKitsuError(w, "invalid request body")
			return
		}

		// test-kitsu only verifies the credentials against the endpoint. It must
		// not persist the endpoint: kitsu.hostname is changed only by the explicit
		// connection flows, never as a side effect of a probe.
		hostname := strings.TrimSpace(req.Hostname)
		if hostname == "" {
			hostname = publicKitsuHostnameFromRequest(r, os.Getenv("KITSU_HOSTNAME"))
		}
		email := strings.TrimSpace(req.Email)
		password := req.Password

		if hostname == "" || email == "" || password == "" {
			writeTestKitsuError(w, "hostname(auto), email, and password are required")
			return
		}
		loginOK, loginReason := tryKitsuLogin(hostname, email, password)
		if !loginOK {
			errStr := "Kitsu verification failed: " + safeKitsuConnectionMessage(loginReason)
			json.NewEncoder(w).Encode(TestKitsuResponse{Reachable: true, Error: &errStr})
			return
		}

		// Credentials are saved only when the tested host is the connection target
		// the operator already configured, the same rule sign-in follows (the
		// browser's input never becomes an authentication authority). Any other
		// host is a test only: nothing is saved and the response says so.
		if !isConfiguredKitsuTarget(db, hostname) {
			json.NewEncoder(w).Encode(TestKitsuResponse{Reachable: true, Authenticated: true, TestOnly: true})
			return
		}

		setRuntimeKitsuEmail(db, email)
		if err := setRuntimeKitsuPassword(db, password); err != nil {
			writeTestKitsuError(w, "could not safely store runtime credentials")
			return
		}
		if len(onRuntimeConfigured) > 0 && onRuntimeConfigured[0] != nil {
			onRuntimeConfigured[0]()
		}

		json.NewEncoder(w).Encode(TestKitsuResponse{Reachable: true, Authenticated: true, Saved: true})
	})
}

func safeKitsuConnectionMessage(class string) string {
	switch class {
	case "url_parse_invalid", "scheme_not_allowed", "insecure_http_rejected", "forbidden_metadata_target", "dns_scope_changed", "dns_resolution_failed", "redirect_origin_changed", "tls_downgrade_blocked", "zou_identity_mismatch", "zou_unhealthy", "auth_redirect_blocked", "auth_failed":
		return class
	default:
		return "network_failed"
	}
}

// TestDiscordHandler handles POST /api/setup/test-discord.
// Verifies bot token validity, guild membership, and required permissions.
func TestDiscordHandler(db *gorm.DB) http.HandlerFunc {
	return requirePOST(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		var req TestDiscordRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeTestDiscordError(w, "invalid request body")
			return
		}

		botToken := strings.TrimSpace(req.BotToken)
		guildID := strings.TrimSpace(req.GuildID)

		if botToken == "" || guildID == "" {
			writeTestDiscordError(w, "bot_token and guild_id are required")
			return
		}

		info := checkDiscordStatus(botToken, guildID)
		json.NewEncoder(w).Encode(TestDiscordResponse{
			BotValid:    info.BotValid,
			BotName:     info.BotName,
			GuildValid:  info.GuildValid,
			GuildName:   info.GuildName,
			Permissions: info.Permissions,
			Error:       info.Error,
		})
	})
}

// --- Internal helpers ---

func checkKitsuStatus(kitsuHost string) (info KitsuStatusInfo) {
	if kitsuHost == "" {
		errStr := "KITSU_HOSTNAME not configured"
		return KitsuStatusInfo{Error: &errStr}
	}
	info = KitsuStatusInfo{Configured: true}

	connection, err := ResolveAndProbeKitsu(context.Background(), kitsuHost, APISourceLegacy)
	if err != nil {
		errStr := "server not reachable: " + connectionErrorClass(err)
		info.Error = &errStr
		return info
	}
	info.Reachable = true

	jwtToken := os.Getenv("KitsuJWTToken")
	if jwtToken == "" {
		errStr := "no active Kitsu session token — check startup logs"
		info.Error = &errStr
		return info
	}

	if err := VerifyKitsuToken(context.Background(), connection, jwtToken); err == nil {
		info.Authenticated = true
	} else {
		errStr := "session token rejected: " + connectionErrorClass(err)
		info.Error = &errStr
	}
	return info
}

func checkDiscordStatus(botToken, guildID string) (info DiscordStatusInfo) {
	return checkDiscordStatusReadOnly(botToken, guildID)
}

func checkDiscordStatusReadOnly(botToken, guildID string) (info DiscordStatusInfo) {
	if botToken == "" {
		errStr := "DISCORD_BOT_TOKEN not configured"
		return DiscordStatusInfo{Error: &errStr}
	}
	if guildID == "" {
		info = DiscordStatusInfo{Configured: true}
		body, status, err := botDo("GET", discordAPI+"/users/@me", nil, botToken)
		if err == nil && status == http.StatusOK {
			var me struct {
				ID       string `json:"id"`
				Username string `json:"username"`
			}
			if json.Unmarshal(body, &me) == nil && strings.TrimSpace(me.ID) != "" {
				info.BotValid = true
				info.BotID = strings.TrimSpace(me.ID)
				info.BotName = me.Username
				return info
			}
		}
		if err != nil {
			errStr := "bot identity validation failed"
			info.Error = &errStr
		} else {
			errStr := fmt.Sprintf("bot identity rejected (HTTP %d)", status)
			info.Error = &errStr
		}
		return info
	}
	info = DiscordStatusInfo{Configured: true}

	var botUserID string
	body, status, err := botDo("GET", discordAPI+"/users/@me", nil, botToken)
	if err != nil {
		slog.Warn("Discord API status check failed", "error_class", connectionErrorClass(err), "err", err)
		errStr := "Discord API unreachable (" + connectionErrorClass(err) + ")"
		info.Error = &errStr
		return info
	}
	switch status {
	case 200:
		var me struct {
			ID       string `json:"id"`
			Username string `json:"username"`
		}
		if json.Unmarshal(body, &me) == nil {
			botUserID = me.ID
			info.BotID = strings.TrimSpace(me.ID)
			info.BotName = me.Username
		}
		info.BotValid = true
	case 401:
		errStr := "bot token invalid (HTTP 401)"
		info.Error = &errStr
		return info
	default:
		errStr := fmt.Sprintf("unexpected Discord API response (HTTP %d)", status)
		info.Error = &errStr
		return info
	}

	body, status, err = botDo("GET", discordAPI+"/guilds/"+url.PathEscape(guildID), nil, botToken)
	if err == nil && status == 200 {
		var guild struct {
			Name string `json:"name"`
		}
		if json.Unmarshal(body, &guild) == nil {
			info.GuildName = guild.Name
		}
		info.GuildValid = true
	} else if status == 403 || status == 404 {
		errStr := fmt.Sprintf("guild not accessible (HTTP %d)", status)
		info.Error = &errStr
	} else if err != nil {
		errStr := "guild validation failed"
		info.Error = &errStr
	} else {
		errStr := fmt.Sprintf("unexpected Discord guild response (HTTP %d)", status)
		info.Error = &errStr
	}

	if botUserID != "" && info.GuildValid {
		if permissions, permissionErr := fetchDiscordEffectivePermissions(guildID, botUserID, botToken); permissionErr != nil {
			errStr := permissionErr.Error()
			info.Error = &errStr
		} else {
			info.Permissions = permissions
		}
	}

	return info
}

func buildPollerStatus(pollIntervalSec int) PollerStatusInfo {
	snap := Stats.Snapshot()
	info := PollerStatusInfo{
		PollIntervalSec: pollIntervalSec,
		LastTaskCount:   snap.LastPollTaskCount,
	}
	if snap.PollCount > 0 {
		info.Running = true
		t := snap.LastPollTime
		info.LastPollAt = &t
	}
	if snap.LastPollErr != "" {
		info.LastError = &snap.LastPollErr
	}
	return info
}

func buildProjectStatus(db *gorm.DB) ProjectStatusInfo {
	projects := model.ListProjects(db)
	if len(projects) == 0 {
		return ProjectStatusInfo{}
	}

	// Use the first project for identity fields; aggregate counts across all projects.
	first := projects[0]
	info := ProjectStatusInfo{
		Selected:    true,
		ProjectID:   first.KitsuProjectID,
		ProjectName: first.Name,
		Template:    first.ProjectType,
	}

	// Forum Productions count their routes and routed forum channels; lane-era
	// Productions keep counting their webhook rows.
	seenChannels := make(map[string]bool)
	webhookCount := 0
	forumProductions := make(map[string]bool)
	for _, p := range projects {
		settings, ok, err := model.LoadProductionForumSettings(db, p.KitsuProjectID)
		if err != nil {
			slog.Warn("setup status forum settings could not be read", "production_id", p.KitsuProjectID, "err", err)
			continue
		}
		if !ok {
			continue
		}
		forumProductions[p.KitsuProjectID] = true
		webhookCount += len(settings.Routes)
		for forumID := range forumRouteChannels(settings) {
			seenChannels[p.KitsuProjectID+"/forum:"+forumID] = true
		}
	}
	for _, wh := range model.ListAllProjectWebhooks(db) {
		if forumProductions[wh.KitsuProjectID] {
			continue
		}
		if wh.TaskType != "" {
			webhookCount++
		}
		seenChannels[wh.KitsuProjectID+"/"+wh.ChannelName] = true
	}
	info.ChannelCount = len(seenChannels)
	info.WebhookCount = webhookCount

	return info
}

func buildProjectGuildHealth(db *gorm.DB, botToken, fallbackGuildID string) []ProjectGuildHealth {
	projects := model.ListProjects(db)
	out := make([]ProjectGuildHealth, 0, len(projects))
	for _, p := range projects {
		guildID := strings.TrimSpace(p.DiscordGuildID)
		// A Production's saved Guild is authoritative. The compatibility
		// fallback must never make a different Guild look healthy.
		discordInfo := checkDiscordStatus(botToken, guildID)
		report := inspectProjectDiscordResources(p, db)
		forumHealth := "missing"
		if report.ForumConfigured {
			forumHealth = "ok"
			if len(report.ForumProblems) > 0 {
				forumHealth = "incomplete"
			}
		}
		resourceHealth := "stale"
		if report.Healthy() {
			resourceHealth = "ok"
		}
		out = append(out, ProjectGuildHealth{
			ProjectID:       p.KitsuProjectID,
			ProjectName:     p.Name,
			GuildID:         guildID,
			GuildValid:      discordInfo.GuildValid,
			PermissionValid: discordInfo.Permissions.ManageChannels,
			ForumHealth:     forumHealth,
			ResourceHealth:  resourceHealth,
			MissingForums:   report.MissingForumCount,
			MissingTags:     report.MissingTags,
		})
	}
	return out
}

func buildProjectAwareDiscordStatus(db *gorm.DB, botToken, fallbackGuildID string) DiscordStatusInfo {
	for _, project := range model.ListProjects(db) {
		if strings.TrimSpace(project.DiscordGuildID) != "" {
			return checkDiscordStatus(botToken, strings.TrimSpace(project.DiscordGuildID))
		}
	}
	return checkDiscordStatus(botToken, fallbackGuildID)
}

func writeTestKitsuError(w http.ResponseWriter, msg string) {
	json.NewEncoder(w).Encode(TestKitsuResponse{Error: &msg})
}

func writeTestDiscordError(w http.ResponseWriter, msg string) {
	json.NewEncoder(w).Encode(TestDiscordResponse{Error: &msg})
}

func tryKitsuLogin(hostname, email, password string) (bool, string) {
	connection, err := ResolveAndProbeKitsu(context.Background(), hostname, APISourceExplicit)
	if err != nil {
		return false, connectionErrorClass(err)
	}
	token, role, err := AuthenticateKitsuCredentials(context.Background(), connection, email, password)
	if err != nil {
		return false, connectionErrorClass(err)
	}
	if token == "" || !isStudioManagerOrHigher(role) {
		return false, "auth_failed"
	}
	return true, ""
}

// --- Mapping API types ---

// MappingStateResponse is the response body for GET /api/setup/mapping.
type MappingStateResponse struct {
	ProjectRowID uint               `json:"project_row_id"`
	ProjectID    string             `json:"project_id"`
	ProjectName  string             `json:"project_name"`
	Persons      []MappingPerson    `json:"persons"`
	TaskTypes    []string           `json:"task_types"`
	UserMaps     []MappingUserEntry `json:"user_maps"`
}

// MappingPerson is a Kitsu person with their current Discord mapping status.
type MappingPerson struct {
	KitsuName     string `json:"kitsu_name"`
	KitsuEmail    string `json:"kitsu_email"`
	DiscordUserID string `json:"discord_user_id"`
}

// MappingUserEntry is one saved user mapping entry.
type MappingUserEntry struct {
	KitsuName     string `json:"kitsu_name"`
	KitsuEmail    string `json:"kitsu_email"`
	DiscordUserID string `json:"discord_user_id"`
}

// SaveUserMappingRequest is the body for POST /api/setup/mapping/users.
type SaveUserMappingRequest struct {
	ProjectID string             `json:"project_id"`
	Mappings  []MappingUserEntry `json:"mappings"`
}

// MappingStateHandler handles GET /api/setup/mapping.
// Returns current project info, all Kitsu persons, task types from DB, and existing mappings.
func MappingStateHandler(db *gorm.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		projects := model.ListProjects(db)
		if len(projects) == 0 {
			errStr := "no project configured — complete Step 3 first"
			json.NewEncoder(w).Encode(map[string]string{"error": errStr})
			return
		}
		proj := projects[0]

		// Build person list from Kitsu
		allPersons := kitsu.GetPersons()
		persons := make([]MappingPerson, 0, len(allPersons.Each))
		for _, p := range allPersons.Each {
			if !p.Active {
				continue
			}
			fullName := strings.TrimSpace(p.FullName)
			if fullName == "" {
				fullName = strings.TrimSpace(p.FirstName + " " + p.LastName)
			}
			if fullName == "" {
				continue
			}
			persons = append(persons, MappingPerson{
				KitsuName:  fullName,
				KitsuEmail: p.Email,
			})
		}

		settings, _, err := model.LoadProductionForumSettings(db, proj.KitsuProjectID)
		if err != nil {
			json.NewEncoder(w).Encode(map[string]string{"error": "forum routes could not be read"})
			return
		}
		taskTypes := mappingTaskTypes(settings)

		// Existing mappings
		rawUserMaps := model.ListProjectUserMaps(db, proj.ID)
		userMaps := make([]MappingUserEntry, 0, len(rawUserMaps))
		for _, m := range rawUserMaps {
			userMaps = append(userMaps, MappingUserEntry{
				KitsuName:     m.KitsuName,
				KitsuEmail:    m.KitsuEmail,
				DiscordUserID: m.DiscordUserID,
			})
		}

		json.NewEncoder(w).Encode(MappingStateResponse{
			ProjectRowID: proj.ID,
			ProjectID:    proj.KitsuProjectID,
			ProjectName:  proj.Name,
			Persons:      persons,
			TaskTypes:    taskTypes,
			UserMaps:     userMaps,
		})
	}
}

// mappingTaskTypes lists the task types a user mapping can target: the names
// of a forum Production's routed Task Types, or the Kitsu task-type list when
// the Production has no routes yet.
func mappingTaskTypes(settings model.ProductionForumSettings) []string {
	names := make([]string, 0)
	seen := make(map[string]bool)
	add := func(name string) {
		name = strings.TrimSpace(name)
		if name != "" && !seen[name] {
			seen[name] = true
			names = append(names, name)
		}
	}
	if len(settings.Routes) == 0 {
		for _, taskType := range kitsu.GetTaskTypes().Each {
			add(taskType.Name)
		}
		return names
	}
	for _, route := range settings.Routes {
		if strings.TrimSpace(route.TaskTypeName) != "" {
			add(route.TaskTypeName)
		} else {
			add(route.TaskTypeID)
		}
	}
	return names
}

func resolveProjectGuildForSetup(db *gorm.DB, projectID, requestedGuildID, fallbackGuildID string) (string, bool) {
	guildID := strings.TrimSpace(requestedGuildID)
	if guildID != "" {
		return guildID, false
	}
	projectGuild := projectGuildSetting(db, projectID)
	if projectGuild != "" {
		return projectGuild, false
	}
	guildID = model.ResolveProjectGuildID(db, projectID, fallbackGuildID)
	return guildID, strings.TrimSpace(guildID) != "" && projectGuild == ""
}

func projectGuildSetting(db *gorm.DB, projectID string) string {
	project := model.FindProjectByKitsuID(db, projectID)
	if project == nil {
		return ""
	}
	return strings.TrimSpace(project.DiscordGuildID)
}

func buildTemplatePreviewChannels(tmpl ProjectTemplate, language string) []PreviewProjectChannel {
	groups := make(map[string][]string)
	order := make([]string, 0, len(tmpl.Channels))
	for _, ch := range tmpl.Channels {
		name := ch.Name(language)
		if _, ok := groups[name]; !ok {
			order = append(order, name)
		}
		groups[name] = append(groups[name], ch.TaskType)
	}
	out := make([]PreviewProjectChannel, 0, len(order))
	for _, name := range order {
		out = append(out, PreviewProjectChannel{Name: name, TaskTypes: groups[name]})
	}
	return out
}

// SaveUserMappingHandler handles POST /api/setup/mapping/users.
// Upserts project-scoped user → Discord ID mappings; entries with empty discord_user_id are deleted.
func SaveUserMappingHandler(db *gorm.DB) http.HandlerFunc {
	return requirePOST(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		var req SaveUserMappingRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, `{"error":"invalid request body"}`, http.StatusBadRequest)
			return
		}

		proj := model.FindProjectByKitsuID(db, strings.TrimSpace(req.ProjectID))
		if proj == nil {
			http.Error(w, `{"error":"project not found"}`, http.StatusNotFound)
			return
		}

		for _, m := range req.Mappings {
			name := strings.TrimSpace(m.KitsuName)
			if name == "" {
				continue
			}
			discordID := strings.TrimSpace(m.DiscordUserID)
			if discordID == "" {
				model.DeleteProjectUserMapByName(db, proj.ID, name)
			} else {
				model.UpsertProjectUserMap(db, proj.ID, name, strings.TrimSpace(m.KitsuEmail), discordID)
			}
		}

		w.WriteHeader(http.StatusNoContent)
	})
}
