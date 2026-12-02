package setup

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"app/src/model"
)

func TestCurrentProblemCardAuditWarnings(t *testing.T) {
	db := newIAViewDB(t)
	if err := db.AutoMigrate(&model.ForumOutbox{}); err != nil {
		t.Fatalf("migrate forum outbox: %v", err)
	}
	// Mark internal operation pattern so the button-receiver warning stays silent.
	model.SetSetting(db, AppOperationPatternSettingKey, OperationPatternInternal)

	req := httptest.NewRequest("GET", "/bot/admin/health?lang=ja", nil)
	okItems := []pipelineHealthItem{{label: "ok", value: "OK", class: "success"}}

	if got := currentProblemCard("ja", req, db, okItems); got != "" {
		t.Fatalf("expected empty problem card on clean DB, got: %s", got)
	}

	// M1: ambiguous status warning
	if err := db.Create(&model.StudioStatusPolicy{
		StatusID:   "st-custom",
		StatusName: "保留カスタム",
		Nature:     model.StatusNatureAmbiguous,
	}).Error; err != nil {
		t.Fatal(err)
	}
	card := currentProblemCard("ja", req, db, okItems)
	if !strings.Contains(card, "保留カスタム") || !strings.Contains(card, "/bot/admin/bot/statuses") {
		t.Fatalf("expected M1 ambiguous status warning in card, got: %s", card)
	}

	// M9: no_recipient suppressed decision warning
	if err := model.RecordNotificationDecision(db, model.NotificationDecision{
		ProductionID:   "prod-1",
		TaskID:         "task-1",
		SignalKind:     "status",
		RuleID:         "executor.wfa",
		Outcome:        model.DecisionOutcomeSuppressed,
		SuppressReason: "no_recipient",
		CreatedAt:      time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}
	card = currentProblemCard("ja", req, db, okItems)
	if !strings.Contains(card, "宛先不在") || !strings.Contains(card, "/bot/admin/audit") {
		t.Fatalf("expected M9 no_recipient warning in card, got: %s", card)
	}

	// M6: permanently failed thread creation warning
	if err := db.Create(&model.ForumTask{
		TaskID:           "task-fail-1",
		ProjectID:        "prod-1",
		TaskTypeID:       "tt-1",
		Title:            "SH010",
		ThreadGeneration: 0,
	}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.ForumOutbox{
		TaskID:    "task-fail-1",
		Kind:      model.ForumOutboxCreateThread,
		DedupeKey: model.ForumCreateThreadDedupeKey("task-fail-1", 0),
		State:     model.ForumOutboxFailed,
	}).Error; err != nil {
		t.Fatal(err)
	}
	card = currentProblemCard("ja", req, db, okItems)
	if !strings.Contains(card, "フォーラムスレッドの作成が永久失敗") || !strings.Contains(card, "/bot/admin/projects") {
		t.Fatalf("expected M6 failed thread creation warning in card, got: %s", card)
	}
}
