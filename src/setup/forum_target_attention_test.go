package setup

import (
	"app/src/model"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func openForumTargetAttentionTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.AutoMigrate(&model.Project{}, &model.Setting{}, &model.AuditLog{}, &model.ForumOutbox{}, &model.StudioStatusPolicy{}, &model.ProductionForumRoute{}, &model.ProductionForumTag{}, &model.ProductionForumStatusRole{}); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestLoadAllForumTargetProblemsAndHealthHandler(t *testing.T) {
	db := openForumTargetAttentionTestDB(t)
	if err := model.CreateProject(db, "p-forum-1", "Film One", "", "guild-1", "", "ja"); err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(ForumTargetProblemRecord{
		Problems:  []string{"Forum channel 123 not found"},
		CheckedAt: time.Now().UTC().Format(time.RFC3339),
	})
	if err != nil {
		t.Fatal(err)
	}
	model.SetSetting(db, ForumTargetProblemsSettingPrefix+"p-forum-1", string(encoded))

	loaded := LoadAllForumTargetProblems(db)
	if len(loaded) != 1 || loaded[0].ProductionID != "p-forum-1" || len(loaded[0].Problems) != 1 {
		t.Fatalf("unexpected loaded forum target problems: %+v", loaded)
	}

	rr := httptest.NewRecorder()
	HealthHandler(db, time.Minute)(rr, httptest.NewRequest(http.MethodGet, "/bot/admin/health?lang=en", nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("health status = %d", rr.Code)
	}
	body := rr.Body.String()
	if !strings.Contains(body, "Forum validation") || !strings.Contains(body, "Forum channel 123 not found") {
		t.Fatalf("expected forum validation section in health HTML, got:\n%s", body)
	}
}

func TestForumPermissionCheckFailedIncludesErrorDetailInUI(t *testing.T) {
	db := openForumTargetAttentionTestDB(t)
	if err := model.CreateProject(db, "p-perm-err", "Perm Err Prod", "", "guild-1", "", "en"); err != nil {
		t.Fatal(err)
	}

	oldGetter := forumPermissionGetter
	t.Cleanup(func() { forumPermissionGetter = oldGetter })
	forumPermissionGetter = func(guildID, channelID, botToken string) (int64, error) {
		return 0, errors.New("HTTP 403 Missing Access")
	}

	settings := model.ProductionForumSettings{
		Config: model.ProductionForumConfig{GuildID: "guild-1"},
		Routes: []model.ProductionForumRoute{{TaskTypeName: "Animation", ForumChannelID: "chan-1"}},
	}
	RefreshForumPermissionProblems(db, "p-perm-err", "Perm Err Prod", settings, "bot-token")

	probs := LoadAllForumPermissionProblems(db)
	if len(probs) != 1 || !probs[0].CheckFailed || !strings.Contains(probs[0].ErrorDetail, "403") {
		t.Fatalf("expected CheckFailed with ErrorDetail, got %+v", probs)
	}

	rr := httptest.NewRecorder()
	HealthHandler(db, time.Minute)(rr, httptest.NewRequest(http.MethodGet, "/bot/admin/health?lang=en", nil))
	if !strings.Contains(rr.Body.String(), "HTTP 403 Missing Access") {
		t.Fatalf("expected ErrorDetail in health HTML, got:\n%s", rr.Body.String())
	}
}

func TestLoadTodayDigestUndeliveredAndHealthHandler(t *testing.T) {
	db := openForumTargetAttentionTestDB(t)
	if err := model.CreateProject(db, "p-dig-today", "Today Prod", "", "guild-1", "", "en"); err != nil {
		t.Fatal(err)
	}
	if err := model.CreateProject(db, "p-dig-old", "Old Prod", "", "guild-1", "", "en"); err != nil {
		t.Fatal(err)
	}

	today := currentJSTDateString()
	yesterday := time.Now().In(time.FixedZone("JST", 9*60*60)).AddDate(0, 0, -1).Format("2006-01-02")

	rawToday, _ := json.Marshal(DigestUndeliveredRecord{Date: today, UnsentCount: 2})
	rawOld, _ := json.Marshal(DigestUndeliveredRecord{Date: yesterday, UnsentCount: 5})
	model.SetSetting(db, DigestUndeliveredSettingPrefix+"p-dig-today", string(rawToday))
	model.SetSetting(db, DigestUndeliveredSettingPrefix+"p-dig-old", string(rawOld))

	items := LoadTodayDigestUndelivered(db, today)
	if len(items) != 1 || items[0].ProductionID != "p-dig-today" || items[0].UnsentCount != 2 {
		t.Fatalf("expected only today's undelivered record, got %+v", items)
	}

	rr := httptest.NewRecorder()
	HealthHandler(db, time.Minute)(rr, httptest.NewRequest(http.MethodGet, "/bot/admin/health?lang=en", nil))
	body := rr.Body.String()
	if !strings.Contains(body, "Today&#39;s undelivered digests") && !strings.Contains(body, "Today's undelivered digests") {
		t.Fatalf("expected digest undelivered section in health HTML")
	}
	if !strings.Contains(body, "Today Prod: 2 recipient(s) unsent") {
		t.Fatalf("expected today's count in health HTML, got:\n%s", body)
	}
	if strings.Contains(body, "Old Prod: 5 recipient(s) unsent") {
		t.Fatalf("yesterday's undelivered record must not be shown")
	}
}
