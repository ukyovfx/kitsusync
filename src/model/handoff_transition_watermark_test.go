package model

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	gookitslog "github.com/gookit/slog"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// handoffWatermarkDBSeq keeps each test database separate even when one test
// opens two of them: the shared in-memory name is derived from the test name.
var handoffWatermarkDBSeq int

func newHandoffWatermarkTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	handoffWatermarkDBSeq++
	dsn := fmt.Sprintf("file:%s-%d?mode=memory&cache=shared&_busy_timeout=5000", t.Name(), handoffWatermarkDBSeq)
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("failed to open sqlite db: %v", err)
	}
	if err := db.AutoMigrate(&Setting{}, &ForumTransition{}); err != nil {
		t.Fatalf("failed to migrate schema: %v", err)
	}
	t.Cleanup(func() {
		sqlDB, err := db.DB()
		if err == nil {
			_ = sqlDB.Close()
		}
	})
	return db
}

// seedHandoffTransitions writes rows with explicit ids 1..n, the way the
// planner numbers forum_task_transitions.
func seedHandoffTransitions(t *testing.T, db *gorm.DB, n uint) {
	t.Helper()
	for id := uint(1); id <= n; id++ {
		row := ForumTransition{ID: id, TaskID: "task-" + strconv.FormatUint(uint64(id), 10), At: time.Now().UTC(), ToStatusID: "s-done"}
		if err := db.Create(&row).Error; err != nil {
			t.Fatalf("insert transition %d: %v", id, err)
		}
	}
}

func captureHandoffLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var logs bytes.Buffer
	prevOut := gookitslog.Std().Output
	gookitslog.Std().Output = &logs
	t.Cleanup(func() { gookitslog.Std().Output = prevOut })
	return &logs
}

// A persisted watermark above MAX(id) is the pruned/recreated-rows failure
// seen in production: the watcher would never see a transition again, so Init
// clamps it to the current id space and persists the repair.
func TestInitHandoffTransitionWatermarkClampsWatermarkAheadOfTransitionIDs(t *testing.T) {
	db := newHandoffWatermarkTestDB(t)
	seedHandoffTransitions(t, db, 3)
	if err := SaveHandoffTransitionWatermark(db, 41); err != nil {
		t.Fatalf("seed watermark: %v", err)
	}
	logs := captureHandoffLogs(t)

	wm, err := InitHandoffTransitionWatermark(db)
	if err != nil {
		t.Fatalf("init watermark: %v", err)
	}
	if wm != 3 {
		t.Fatalf("clamped watermark = %d, want 3", wm)
	}
	if !strings.Contains(logs.String(), "handoff_watermark_ahead_of_transitions") {
		t.Fatalf("expected clamp warning with error_class, got: %s", logs.String())
	}
	persisted, found, err := LoadHandoffTransitionWatermark(db)
	if err != nil {
		t.Fatalf("load watermark: %v", err)
	}
	if !found || persisted != 3 {
		t.Fatalf("persisted watermark = %d (found=%v), want 3", persisted, found)
	}
	// The repair sticks: a second init neither clamps nor rewrites.
	logs.Reset()
	again, err := InitHandoffTransitionWatermark(db)
	if err != nil || again != 3 {
		t.Fatalf("second init = %d (err=%v), want 3", again, err)
	}
	if strings.Contains(logs.String(), "handoff_watermark_ahead_of_transitions") {
		t.Fatalf("second init clamped again: %s", logs.String())
	}
}

// A watermark inside the current id space is left untouched, including the
// legitimate case of unprocessed transitions above it.
func TestInitHandoffTransitionWatermarkKeepsWatermarkWithinIds(t *testing.T) {
	db := newHandoffWatermarkTestDB(t)
	seedHandoffTransitions(t, db, 5)
	if err := SaveHandoffTransitionWatermark(db, 2); err != nil {
		t.Fatalf("seed watermark: %v", err)
	}
	logs := captureHandoffLogs(t)

	wm, err := InitHandoffTransitionWatermark(db)
	if err != nil {
		t.Fatalf("init watermark: %v", err)
	}
	if wm != 2 {
		t.Fatalf("watermark = %d, want 2", wm)
	}
	if strings.Contains(logs.String(), "handoff_watermark_ahead_of_transitions") {
		t.Fatalf("unexpected clamp warning: %s", logs.String())
	}
	persisted, found, err := LoadHandoffTransitionWatermark(db)
	if err != nil || !found {
		t.Fatalf("load watermark: found=%v err=%v", found, err)
	}
	if persisted != 2 {
		t.Fatalf("persisted watermark = %d, want 2", persisted)
	}
}

// An empty transitions table (MAX(id) is NULL) must not fail and must leave a
// usable watermark behind: a stale one is clamped to 0, a missing one is
// anchored at 0.
func TestInitHandoffTransitionWatermarkHandlesEmptyTransitions(t *testing.T) {
	db := newHandoffWatermarkTestDB(t)
	if err := SaveHandoffTransitionWatermark(db, 41); err != nil {
		t.Fatalf("seed watermark: %v", err)
	}
	wm, err := InitHandoffTransitionWatermark(db)
	if err != nil {
		t.Fatalf("init watermark on empty table: %v", err)
	}
	if wm != 0 {
		t.Fatalf("watermark = %d, want 0", wm)
	}
	persisted, found, err := LoadHandoffTransitionWatermark(db)
	if err != nil || !found {
		t.Fatalf("load watermark: found=%v err=%v", found, err)
	}
	if persisted != 0 {
		t.Fatalf("persisted watermark = %d, want 0", persisted)
	}

	// First run over an empty table anchors at 0 as well.
	fresh := newHandoffWatermarkTestDB(t)
	first, err := InitHandoffTransitionWatermark(fresh)
	if err != nil {
		t.Fatalf("first init on empty table: %v", err)
	}
	if first != 0 {
		t.Fatalf("first watermark = %d, want 0", first)
	}
	if value, found, err := LoadHandoffTransitionWatermark(fresh); err != nil || !found || value != 0 {
		t.Fatalf("first persisted watermark = %d (found=%v err=%v), want 0", value, found, err)
	}
}
