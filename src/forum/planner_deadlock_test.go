package forum

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"app/src/model"
)

// newProductionShapeForumDB opens a real file-backed SQLite database configured
// like production (MaxOpenConns(1), WAL, busy_timeout) with the forum schema.
func newProductionShapeForumDB(t *testing.T) *gorm.DB {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "forum.db")
	db, err := gorm.Open(sqlite.Open(dbPath), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("get sql.DB: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	sqlDB.SetMaxIdleConns(1)
	sqlDB.SetConnMaxLifetime(0)
	sqlDB.SetConnMaxIdleTime(0)
	for _, pragma := range []string{
		"PRAGMA journal_mode=WAL;",
		"PRAGMA synchronous=NORMAL;",
		"PRAGMA busy_timeout=5000;",
		"PRAGMA foreign_keys=ON;",
	} {
		if err := db.Exec(pragma).Error; err != nil {
			t.Fatalf("exec %s: %v", pragma, err)
		}
	}
	if err := db.AutoMigrate(
		&model.ForumBaseline{}, &model.ForumTask{}, &model.ForumTransition{}, &model.ForumOutbox{},
		&model.ForumFlapState{}, &model.ForumDMChannel{},
		&model.ProductionForumConfig{}, &model.ProductionForumRoute{},
		&model.ProductionForumStatusRole{}, &model.ProductionForumTag{},
		&model.StudioStatusPolicy{}, &model.NotificationDecision{}, &model.Project{}, &model.UserMap{},
	); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	t.Cleanup(func() {
		_ = sqlDB.Close()
	})
	return db
}

func TestCreateTaskDoesNotDeadlockOnSingleConnSQLite(t *testing.T) {
	db := newProductionShapeForumDB(t)
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)

	if err := db.Create(&model.Project{
		KitsuProjectID: "prod-1",
		Name:           "Demo Production",
		Language:       "ja",
	}).Error; err != nil {
		t.Fatalf("seed project: %v", err)
	}
	if err := model.RecordForumBaselineTasks(db, "prod-1", "tt-comp", nil); err != nil {
		t.Fatalf("seed baseline: %v", err)
	}

	planner := testPlanner(db, now)
	input := taskInput("s-wfa", model.ForumRoleWFA, "user-1")

	// Mirror production's renderForumCard, which queries the root DB handle
	// via model.FindProjectByKitsuID(db, ...).
	card := func() (json.RawMessage, error) {
		proj := model.FindProjectByKitsuID(db, input.ProjectID)
		if proj == nil {
			return nil, errors.New("project not found")
		}
		return json.RawMessage(`{"embeds":[{"description":"card"}]}`), nil
	}

	type outcome struct {
		res PlanResult
		err error
	}
	done := make(chan outcome, 1)
	go func() {
		res, err := planner.PlanTask(input, card)
		done <- outcome{res: res, err: err}
	}()

	timer := time.NewTimer(10 * time.Second)
	defer timer.Stop()

	var got outcome
	select {
	case got = <-done:
	case <-timer.C:
		t.Fatalf("PlanTask deadlocked on single-connection SQLite pool (timed out after 10s)")
	}

	if got.err != nil {
		t.Fatalf("PlanTask returned error: %v", got.err)
	}
	if !got.res.Created {
		t.Fatalf("expected PlanResult.Created=true, got %+v", got.res)
	}

	var task model.ForumTask
	if err := db.Where("task_id = ?", input.TaskID).First(&task).Error; err != nil {
		t.Fatalf("expected forum_tasks row: %v", err)
	}

	var outbox model.ForumOutbox
	if err := db.Where("task_id = ? AND kind = ?", input.TaskID, model.ForumOutboxCreateThread).First(&outbox).Error; err != nil {
		t.Fatalf("expected create_thread outbox row: %v", err)
	}
}

func TestCreateTaskRetakeWithRecentCommentDoesNotDeadlockOnSingleConnSQLite(t *testing.T) {
	db := newProductionShapeForumDB(t)
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)

	if err := db.Create(&model.Project{
		KitsuProjectID: "prod-1",
		Name:           "Demo Production",
		Language:       "ja",
	}).Error; err != nil {
		t.Fatalf("seed project: %v", err)
	}
	if err := model.RecordForumBaselineTasks(db, "prod-1", "tt-comp", nil); err != nil {
		t.Fatalf("seed baseline: %v", err)
	}

	planner := testPlanner(db, now)
	input := taskInput("s-retake", model.ForumRoleRetake, "user-1")
	input.Comment = CommentInput{
		ID:        "comment-1",
		AuthorID:  "reviewer-1",
		Text:      "Please fix the lighting",
		CreatedAt: now.Add(-1 * time.Minute).Format(time.RFC3339),
	}

	card := func() (json.RawMessage, error) {
		proj := model.FindProjectByKitsuID(db, input.ProjectID)
		if proj == nil {
			return nil, errors.New("project not found")
		}
		return json.RawMessage(`{"embeds":[{"description":"card"}]}`), nil
	}

	type outcome struct {
		res PlanResult
		err error
	}
	done := make(chan outcome, 1)
	go func() {
		res, err := planner.PlanTask(input, card)
		done <- outcome{res: res, err: err}
	}()

	timer := time.NewTimer(10 * time.Second)
	defer timer.Stop()

	var got outcome
	select {
	case got = <-done:
	case <-timer.C:
		t.Fatalf("PlanTask (RETAKE with recent comment) deadlocked on single-connection SQLite pool (timed out after 10s)")
	}

	if got.err != nil {
		t.Fatalf("PlanTask returned error: %v", got.err)
	}
	if !got.res.Created {
		t.Fatalf("expected PlanResult.Created=true, got %+v", got.res)
	}
	if got.res.Signalled != model.ForumIntentStatusRetake {
		t.Fatalf("expected Signalled=%q, got %q", model.ForumIntentStatusRetake, got.res.Signalled)
	}

	var task model.ForumTask
	if err := db.Where("task_id = ?", input.TaskID).First(&task).Error; err != nil {
		t.Fatalf("expected forum_tasks row: %v", err)
	}

	var createRow model.ForumOutbox
	if err := db.Where("task_id = ? AND kind = ?", input.TaskID, model.ForumOutboxCreateThread).First(&createRow).Error; err != nil {
		t.Fatalf("expected create_thread outbox row: %v", err)
	}
}

func TestCreateTaskCardRenderErrorLeavesNoRows(t *testing.T) {
	db := newProductionShapeForumDB(t)
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)

	if err := model.RecordForumBaselineTasks(db, "prod-1", "tt-comp", nil); err != nil {
		t.Fatalf("seed baseline: %v", err)
	}

	planner := testPlanner(db, now)
	input := taskInput("s-wfa", model.ForumRoleWFA, "user-1")
	boom := errors.New("card boom")
	card := func() (json.RawMessage, error) {
		return nil, boom
	}

	_, err := planner.PlanTask(input, card)
	if err == nil {
		t.Fatalf("expected error from PlanTask when card render fails")
	}
	if !errors.Is(err, boom) || !strings.Contains(err.Error(), "render forum card:") {
		t.Fatalf("expected wrapped render forum card error, got: %v", err)
	}

	var taskCount int64
	if err := db.Model(&model.ForumTask{}).Where("task_id = ?", input.TaskID).Count(&taskCount).Error; err != nil {
		t.Fatalf("count forum_tasks: %v", err)
	}
	if taskCount != 0 {
		t.Fatalf("expected 0 forum_tasks rows after render error, got %d", taskCount)
	}
}
