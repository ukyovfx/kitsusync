package model

import (
	"fmt"
	"strings"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func newTeardownBlockerTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to open sqlite db: %v", err)
	}
	if err := db.AutoMigrate(
		&ProductionNotificationRoute{}, &ProductionNotificationConfig{}, &ProductionChannelMapping{},
		&ProductionForumConfig{}, &ProductionForumRoute{}, &ProductionForumStatusRole{}, &ProductionForumTag{},
		&ProductionNotificationWriteLock{}, &ManagedChannelDeletion{}, &NotificationDeliveryEvent{},
	); err != nil {
		t.Fatalf("failed to migrate schema: %v", err)
	}
	return db
}

func seedTeardownDeliveryEvent(t *testing.T, db *gorm.DB, eventID, productionID, disposition string) {
	t.Helper()
	row := NotificationDeliveryEvent{
		EventID: eventID, TaskID: "task-" + eventID, ProductionID: productionID, TaskTypeID: "tt-1",
		TaskStatus: "wfa", PayloadJSON: "{}", PayloadSHA256: strings.Repeat("0", 64), Disposition: disposition,
		DestinationGuildID: "guild-1", DestinationChannelID: "channel-1", DestinationWebhookID: "webhook-1",
		DestinationFingerprint: strings.Repeat("0", 64),
	}
	if err := db.Create(&row).Error; err != nil {
		t.Fatalf("seed delivery event %s: %v", eventID, err)
	}
}

func seedTeardownTombstone(t *testing.T, db *gorm.DB, webhookRowID uint, productionID string) {
	t.Helper()
	row := ManagedChannelDeletion{
		WebhookRowID: webhookRowID, ProductionID: productionID, GuildID: "guild-1", ChannelID: "channel-1",
		DiscordWebhookID: "12345678901234567", Disposition: ChannelDeletionNeedsHelp,
	}
	if err := db.Create(&row).Error; err != nil {
		t.Fatalf("seed tombstone %d: %v", webhookRowID, err)
	}
}

func countRows(t *testing.T, db *gorm.DB, model any, query string, args ...any) int64 {
	t.Helper()
	var count int64
	if err := db.Model(model).Where(query, args...).Count(&count).Error; err != nil {
		t.Fatalf("count %T: %v", model, err)
	}
	return count
}

func TestClearLaneTeardownBlockersClearsOnlyUnsentResidue(t *testing.T) {
	db := newTeardownBlockerTestDB(t)
	seedTeardownDeliveryEvent(t, db, "e-pending", "p1", DeliveryPending)
	seedTeardownDeliveryEvent(t, db, "e-retryable", "p1", DeliveryRetryable)
	seedTeardownDeliveryEvent(t, db, "e-unknown", "p1", DeliveryUnknown)
	seedTeardownDeliveryEvent(t, db, "e-in-flight", "p1", DeliveryInFlight)
	seedTeardownDeliveryEvent(t, db, "e-delivered", "p1", DeliveryDelivered)
	seedTeardownDeliveryEvent(t, db, "e-other", "p2", DeliveryPending)
	seedTeardownTombstone(t, db, 1, "p1")
	seedTeardownTombstone(t, db, 2, "p2")

	if err := ClearLaneTeardownBlockers(db, "p1"); err != nil {
		t.Fatalf("ClearLaneTeardownBlockers: %v", err)
	}

	if got := countRows(t, db, &ManagedChannelDeletion{}, "production_id = ?", "p1"); got != 0 {
		t.Fatalf("expected no tombstones for p1, got %d", got)
	}
	if got := countRows(t, db, &ManagedChannelDeletion{}, "production_id = ?", "p2"); got != 1 {
		t.Fatalf("expected other production's tombstone to remain, got %d", got)
	}
	// In-flight rows stay so a running send still blocks teardown; delivered
	// rows stay as history.
	if got := countRows(t, db, &NotificationDeliveryEvent{}, "production_id = ? AND disposition IN ?", "p1", []string{DeliveryInFlight, DeliveryDelivered}); got != 2 {
		t.Fatalf("expected in-flight and delivered rows to remain for p1, got %d", got)
	}
	if got := countRows(t, db, &NotificationDeliveryEvent{}, "production_id = ?", "p1"); got != 2 {
		t.Fatalf("expected only pending, retryable, and unknown rows to be cleared for p1, got %d total", got)
	}
	if got := countRows(t, db, &NotificationDeliveryEvent{}, "production_id = ?", "p2"); got != 1 {
		t.Fatalf("expected other production's journal row to remain, got %d", got)
	}
	if err := EnsureNoUnresolvedNotificationDeliveries(db, "p1"); err != ErrNotificationDeliveryInFlight {
		t.Fatalf("an in-flight row must still block teardown, got %v", err)
	}
}

func TestClearLaneTeardownBlockersUnblocksForumResidue(t *testing.T) {
	db := newTeardownBlockerTestDB(t)
	seedTeardownDeliveryEvent(t, db, "e-pending", "p1", DeliveryPending)
	seedTeardownDeliveryEvent(t, db, "e-retryable", "p1", DeliveryRetryable)
	seedTeardownTombstone(t, db, 1, "p1")

	if err := ClearLaneTeardownBlockers(db, "p1"); err != nil {
		t.Fatalf("ClearLaneTeardownBlockers: %v", err)
	}
	if err := EnsureNoUnresolvedNotificationDeliveries(db, "p1"); err != nil {
		t.Fatalf("expected no unresolved deliveries after clearing, got %v", err)
	}
	if err := EnsureNoUnresolvedManagedChannelDeletions(db, "p1"); err != nil {
		t.Fatalf("expected no unresolved tombstones after clearing, got %v", err)
	}
}

func TestHasProductionOperationalStateCountsForumConfig(t *testing.T) {
	db := newTeardownBlockerTestDB(t)
	if HasProductionOperationalState(db, "p1") {
		t.Fatal("empty production must report no operational state")
	}
	if err := db.Create(&ProductionForumConfig{ProductionID: "p1", GuildID: "guild-1"}).Error; err != nil {
		t.Fatal(err)
	}
	if !HasProductionOperationalState(db, "p1") {
		t.Fatal("forum configuration must count as operational state")
	}
	if HasProductionOperationalState(db, "p2") {
		t.Fatal("other production must not inherit forum state")
	}
}

func TestHasProductionOperationalStateCountsForumRoutesAndTags(t *testing.T) {
	db := newTeardownBlockerTestDB(t)
	if err := db.Create(&ProductionForumRoute{ProductionID: "p1", TaskTypeID: "tt-1", ForumChannelID: "f-1"}).Error; err != nil {
		t.Fatal(err)
	}
	if !HasProductionOperationalState(db, "p1") {
		t.Fatal("forum route must count as operational state")
	}
	if err := DeleteProductionOperationalState(db, "p1"); err != nil {
		t.Fatalf("DeleteProductionOperationalState: %v", err)
	}
	if HasProductionOperationalState(db, "p1") {
		t.Fatal("expected no operational state after production teardown")
	}
}

func TestDeleteProductionOperationalStateRemovesManagedChannelDeletions(t *testing.T) {
	db := newTeardownBlockerTestDB(t)
	seedTeardownTombstone(t, db, 1, "p1")
	seedTeardownTombstone(t, db, 2, "p2")

	if err := DeleteProductionOperationalState(db, "p1"); err != nil {
		t.Fatalf("DeleteProductionOperationalState: %v", err)
	}
	if got := countRows(t, db, &ManagedChannelDeletion{}, "production_id = ?", "p1"); got != 0 {
		t.Fatalf("expected teardown to leave no tombstones, got %d", got)
	}
	if got := countRows(t, db, &ManagedChannelDeletion{}, "production_id = ?", "p2"); got != 1 {
		t.Fatalf("expected other production's tombstone to remain, got %d", got)
	}
}

func TestHasProductionForumConfigReportsRowExistence(t *testing.T) {
	db := newTeardownBlockerTestDB(t)
	ok, err := HasProductionForumConfig(db, "p1")
	if err != nil || ok {
		t.Fatalf("expected no forum config, got ok=%v err=%v", ok, err)
	}
	if err := db.Create(&ProductionForumConfig{ProductionID: "p1", GuildID: "guild-1"}).Error; err != nil {
		t.Fatal(err)
	}
	ok, err = HasProductionForumConfig(db, " p1 ")
	if err != nil || !ok {
		t.Fatalf("expected forum config for trimmed ID, got ok=%v err=%v", ok, err)
	}
}
