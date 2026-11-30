package setup

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"app/src/model"
	"gorm.io/gorm"
)

// newForumTeardownTestDB is the setup handler schema plus the forum settings
// tables that the forum-era teardown reads and clears.
func newForumTeardownTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db := newSetupHandlerTestDB(t)
	if err := db.AutoMigrate(
		&model.ProductionForumConfig{},
		&model.ProductionForumRoute{},
		&model.ProductionForumStatusRole{},
		&model.ProductionForumTag{},
	); err != nil {
		t.Fatalf("failed to migrate forum schema: %v", err)
	}
	return db
}

func seedForumConfigForTeardown(t *testing.T, db *gorm.DB, productionID string) {
	t.Helper()
	if err := db.Create(&model.ProductionForumConfig{ProductionID: productionID, GuildID: "guild-1"}).Error; err != nil {
		t.Fatalf("seed forum config: %v", err)
	}
}

func seedDeliveryForTeardown(t *testing.T, db *gorm.DB, eventID, productionID, disposition string) {
	t.Helper()
	row := model.NotificationDeliveryEvent{
		EventID: eventID, TaskID: "task-" + eventID, ProductionID: productionID, TaskTypeID: "tt-1",
		TaskStatus: "wfa", PayloadJSON: "{}", PayloadSHA256: strings.Repeat("0", 64), Disposition: disposition,
		DestinationGuildID: "guild-1", DestinationChannelID: "channel-1", DestinationWebhookID: "webhook-1",
		DestinationFingerprint: strings.Repeat("0", 64),
	}
	if err := db.Create(&row).Error; err != nil {
		t.Fatalf("seed delivery %s: %v", eventID, err)
	}
}

func seedTombstoneForTeardown(t *testing.T, db *gorm.DB, webhookRowID uint, productionID string) {
	t.Helper()
	row := model.ManagedChannelDeletion{
		WebhookRowID: webhookRowID, ProductionID: productionID, GuildID: "guild-1", ChannelID: "channel-1",
		DiscordWebhookID: "12345678901234567", Disposition: model.ChannelDeletionNeedsHelp,
	}
	if err := db.Create(&row).Error; err != nil {
		t.Fatalf("seed tombstone: %v", err)
	}
}

func countForTeardown(t *testing.T, db *gorm.DB, value any, query string, args ...any) int64 {
	t.Helper()
	var count int64
	if err := db.Model(value).Where(query, args...).Count(&count).Error; err != nil {
		t.Fatalf("count %T: %v", value, err)
	}
	return count
}

// G1: the legacy delete route must refuse a forum Production before touching
// Discord or the database.
func TestLegacyDeleteProjectRefusesForumProduction(t *testing.T) {
	db := newForumTeardownTestDB(t)
	if err := model.CreateProject(db, "forum-legacy", "Forum Legacy", "kitsu", "guild-1", "category-1", "en"); err != nil {
		t.Fatal(err)
	}
	seedForumConfigForTeardown(t, db, "forum-legacy")

	logs, err := DeleteProject("forum-legacy", "", db)
	if !errors.Is(err, errLegacyDeleteForumProduction) {
		t.Fatalf("expected legacy delete refusal, got logs=%v err=%v", logs, err)
	}
	if logs != nil {
		t.Fatalf("refusal must not produce cleanup logs, got %v", logs)
	}
	if model.FindProjectByKitsuID(db, "forum-legacy") == nil {
		t.Fatal("refused legacy delete must leave the Production connected")
	}
	if !model.HasProductionOperationalState(db, "forum-legacy") {
		t.Fatal("refused legacy delete must leave forum settings intact")
	}
}

func TestLegacyDeleteRefusalPageDirectsToProductionPage(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/bot/setup", nil)
	body := renderLegacyDeleteForumRefused("en", "Forum Legacy", req)
	if !strings.Contains(body, "Production page") {
		t.Fatalf("refusal page must direct the operator to the Production page: %s", body)
	}
	if strings.Contains(body, "all channels will also be deleted") {
		t.Fatal("refusal page must not claim a delete that did not happen")
	}
}

func TestLegacyDeleteReauthCopyDoesNotClaimAllChannels(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/bot/setup", nil)
	body := renderDeleteReauthPage("en", "forum-legacy", "Forum Legacy", req)
	if strings.Contains(body, "all channels will also be deleted") {
		t.Fatal("re-auth copy still claims every channel is deleted")
	}
	if !strings.Contains(body, "linked Discord webhook channels") {
		t.Fatal("re-auth copy must name the linked webhook channels it deletes")
	}
}

// G2: a forum Production's lane-era residue must not block its teardown.
func TestDeleteProjectConnectionOnlyClearsLaneResidueForForumProduction(t *testing.T) {
	db := newForumTeardownTestDB(t)
	const productionID = "forum-residue"
	if err := model.CreateProject(db, productionID, "Forum Residue", "kitsu", "guild-1", "category-1", "en"); err != nil {
		t.Fatal(err)
	}
	seedForumConfigForTeardown(t, db, productionID)
	seedTombstoneForTeardown(t, db, 41, productionID)
	seedDeliveryForTeardown(t, db, "pending-1", productionID, model.DeliveryPending)
	seedDeliveryForTeardown(t, db, "retry-1", productionID, model.DeliveryRetryable)
	seedDeliveryForTeardown(t, db, "delivered-1", productionID, model.DeliveryDelivered)

	if err := DeleteProjectConnectionOnly(productionID, db); err != nil {
		t.Fatalf("forum teardown must complete despite lane residue, got %v", err)
	}
	if model.FindProjectByKitsuID(db, productionID) != nil {
		t.Fatal("expected the Production connection to be removed")
	}
	if got := countForTeardown(t, db, &model.ManagedChannelDeletion{}, "production_id = ?", productionID); got != 0 {
		t.Fatalf("expected no tombstones after teardown, got %d", got)
	}
	if got := countForTeardown(t, db, &model.NotificationDeliveryEvent{}, "production_id = ? AND disposition IN ?", productionID, []string{model.DeliveryPending, model.DeliveryRetryable}); got != 0 {
		t.Fatalf("expected unsent journal rows to be cleared, got %d", got)
	}
	if got := countForTeardown(t, db, &model.NotificationDeliveryEvent{}, "production_id = ? AND disposition = ?", productionID, model.DeliveryDelivered); got != 1 {
		t.Fatalf("expected delivered history to be kept, got %d", got)
	}
}

func TestDeleteProjectConnectionOnlyForumInFlightSendStillBlocks(t *testing.T) {
	db := newForumTeardownTestDB(t)
	const productionID = "forum-in-flight"
	if err := model.CreateProject(db, productionID, "Forum In Flight", "kitsu", "guild-1", "category-1", "en"); err != nil {
		t.Fatal(err)
	}
	seedForumConfigForTeardown(t, db, productionID)
	seedTombstoneForTeardown(t, db, 51, productionID)
	seedDeliveryForTeardown(t, db, "pending-1", productionID, model.DeliveryPending)
	seedDeliveryForTeardown(t, db, "in-flight-1", productionID, model.DeliveryInFlight)

	if err := DeleteProjectConnectionOnly(productionID, db); !errors.Is(err, model.ErrNotificationDeliveryInFlight) {
		t.Fatalf("a running send must still block teardown, got %v", err)
	}
	if model.FindProjectByKitsuID(db, productionID) == nil {
		t.Fatal("project removed despite an in-flight send")
	}
	// The failed transaction must roll back the residue clearing as well.
	if got := countForTeardown(t, db, &model.ManagedChannelDeletion{}, "production_id = ?", productionID); got != 1 {
		t.Fatalf("expected tombstone to survive the rolled-back teardown, got %d", got)
	}
	if got := countForTeardown(t, db, &model.NotificationDeliveryEvent{}, "production_id = ? AND disposition = ?", productionID, model.DeliveryPending); got != 1 {
		t.Fatalf("expected pending row to survive the rolled-back teardown, got %d", got)
	}
}

func TestDeleteProjectConnectionOnlyLaneOnlyStillBlockedByUnresolvedRows(t *testing.T) {
	db := newForumTeardownTestDB(t)
	const productionID = "lane-only-residue"
	if err := model.CreateProject(db, productionID, "Lane Only", "kitsu", "guild-1", "category-1", "en"); err != nil {
		t.Fatal(err)
	}
	seedDeliveryForTeardown(t, db, "pending-1", productionID, model.DeliveryPending)

	if err := DeleteProjectConnectionOnly(productionID, db); !errors.Is(err, model.ErrNotificationDeliveryInFlight) {
		t.Fatalf("lane-only production must stay blocked by unresolved rows, got %v", err)
	}
	if model.FindProjectByKitsuID(db, productionID) == nil {
		t.Fatal("lane-only project removed despite unresolved rows")
	}
}

func TestDeleteProjectConnectionOnlyLaneOnlyStillBlockedByTombstone(t *testing.T) {
	db := newForumTeardownTestDB(t)
	const productionID = "lane-only-tombstone"
	if err := model.CreateProject(db, productionID, "Lane Tombstone", "kitsu", "guild-1", "category-1", "en"); err != nil {
		t.Fatal(err)
	}
	seedTombstoneForTeardown(t, db, 61, productionID)

	if err := DeleteProjectConnectionOnly(productionID, db); !errors.Is(err, model.ErrChannelDeletionConflict) {
		t.Fatalf("lane-only production must stay blocked by a tombstone, got %v", err)
	}
}

// G6: the status summary counts forum routes and routed forum channels.
func TestBuildProjectStatusCountsForumRoutes(t *testing.T) {
	db := newForumTeardownTestDB(t)
	if err := model.CreateProject(db, "forum-status", "Forum Status", "kitsu", "guild-1", "category-1", "en"); err != nil {
		t.Fatal(err)
	}
	seedForumConfigForTeardown(t, db, "forum-status")
	for _, route := range []model.ProductionForumRoute{
		{ProductionID: "forum-status", TaskTypeID: "tt-1", TaskTypeName: "Modeling", ForumChannelID: "forum-a"},
		{ProductionID: "forum-status", TaskTypeID: "tt-2", TaskTypeName: "Rigging", ForumChannelID: "forum-a"},
		{ProductionID: "forum-status", TaskTypeID: "tt-3", TaskTypeName: "Animation", ForumChannelID: "forum-b"},
	} {
		if err := db.Create(&route).Error; err != nil {
			t.Fatal(err)
		}
	}

	info := buildProjectStatus(db)
	if info.WebhookCount != 3 {
		t.Fatalf("expected one count per forum route (3), got %d", info.WebhookCount)
	}
	if info.ChannelCount != 2 {
		t.Fatalf("expected one count per routed forum (2), got %d", info.ChannelCount)
	}
}

// G7: user mapping lists the routed Task Type names for a forum Production.
func TestMappingTaskTypesUsesForumRouteNames(t *testing.T) {
	settings := model.ProductionForumSettings{Routes: []model.ProductionForumRoute{
		{TaskTypeID: "tt-1", TaskTypeName: "Animation"},
		{TaskTypeID: "tt-2", TaskTypeName: "Animation"},
		{TaskTypeID: "tt-3"},
	}}
	got := mappingTaskTypes(settings)
	if len(got) != 2 || got[0] != "Animation" || got[1] != "tt-3" {
		t.Fatalf("expected routed names without duplicates, got %v", got)
	}
}

// G3/G4: forum delivery is judged by thread permissions, not webhooks, and a
// forum Production's readiness never names webhooks.
func TestForumDeliveryPermissionsNeedThreadsNotWebhooks(t *testing.T) {
	if !forumDeliveryPermissionsReady(DiscordPermissionInfo{ManageChannels: true, CreatePublicThreads: true, SendMessagesInThreads: true}) {
		t.Fatal("manage channels plus thread permissions must be ready")
	}
	if forumDeliveryPermissionsReady(DiscordPermissionInfo{ManageChannels: true, ManageWebhooks: true}) {
		t.Fatal("manage webhooks alone must not satisfy forum delivery")
	}
	if forumDeliveryPermissionsReady(DiscordPermissionInfo{ManageChannels: true, CreatePublicThreads: true}) {
		t.Fatal("missing send-in-threads must not be ready")
	}
}

func TestDiscordPermissionsFromRolesReadsThreadBits(t *testing.T) {
	bits := fmt.Sprint(uint64(1)<<4 | uint64(1)<<35 | uint64(1)<<38)
	info, err := discordPermissionsFromRoles("guild", []discordRolePermission{{ID: "guild", Permissions: bits}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !forumDeliveryPermissionsReady(info) {
		t.Fatalf("expected forum delivery permissions from role bits, got %+v", info)
	}
	if info.ManageWebhooks {
		t.Fatalf("manage webhooks bit was not set, but got %+v", info)
	}
}

func TestForumProductionNextActionAndCompletionDoNotNameWebhooks(t *testing.T) {
	notReady := SetupDiagnostics{
		Kitsu: SetupCheck{Status: SetupOK}, Discord: SetupCheck{Status: SetupOK},
		ProductionRoutingConfigured: true, TestNotification: SetupCheck{Status: SetupOK},
		Projects: []ProjectSetupStatus{{GuildStatus: SetupOK, PermissionStatus: SetupOK, WebhookStatus: SetupWarn, ForumDestination: true}},
	}
	if isSetupComplete(notReady) {
		t.Fatal("forum production without routes must not be complete")
	}
	if next := nextActionForDiagnostics(notReady); strings.Contains(strings.ToLower(next), "webhook") {
		t.Fatalf("forum next action must not mention webhooks: %q", next)
	}
	for _, reason := range incompleteReasons(notReady) {
		if strings.Contains(strings.ToLower(reason), "webhook") {
			t.Fatalf("forum incomplete reason must not mention webhooks: %q", reason)
		}
	}

	ready := notReady
	ready.Projects = []ProjectSetupStatus{{GuildStatus: SetupOK, PermissionStatus: SetupOK, WebhookStatus: SetupOK, ForumDestination: true}}
	if !isSetupComplete(ready) {
		t.Fatal("forum production with routes and permissions must be complete without webhook rows")
	}
	if next := nextActionForDiagnostics(ready); next != "Setup is complete." {
		t.Fatalf("expected completed next action, got %q", next)
	}
}

func TestLaneProductionNextActionStillNamesWebhooks(t *testing.T) {
	lane := SetupDiagnostics{
		Kitsu: SetupCheck{Status: SetupOK}, Discord: SetupCheck{Status: SetupOK},
		ProductionRoutingConfigured: true, TestNotification: SetupCheck{Status: SetupOK},
		Projects: []ProjectSetupStatus{{GuildStatus: SetupOK, PermissionStatus: SetupOK, WebhookStatus: SetupError}},
	}
	if next := nextActionForDiagnostics(lane); !strings.Contains(next, "webhooks") {
		t.Fatalf("lane production copy must keep the webhook wording, got %q", next)
	}
}
