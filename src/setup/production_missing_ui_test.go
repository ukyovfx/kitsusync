package setup

import (
	"net/http/httptest"
	"strings"
	"testing"

	"app/src/model"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestRenderProductionMissingInKitsuOverviewHeaderListAndCounts(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.AutoMigrate(&model.Project{}, &model.Setting{}, &model.NotificationRoutingDiagnosis{}, &model.AuditLog{}); err != nil {
		t.Fatal(err)
	}

	if err := model.CreateProject(db, "p-healthy", "Healthy Prod", "", "guild-1", "", "en"); err != nil {
		t.Fatal(err)
	}
	if err := model.CreateProject(db, "p-missing", "Deleted Prod", "", "guild-1", "", "en"); err != nil {
		t.Fatal(err)
	}
	if err := model.CreateProject(db, "p-validation", "Validation Prod", "", "", "", "en"); err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&model.Project{}).Where("kitsu_project_id = ?", "p-validation").Update("validation_only", true).Error; err != nil {
		t.Fatal(err)
	}

	healthy := *model.FindProjectByKitsuID(db, "p-healthy")
	missing := *model.FindProjectByKitsuID(db, "p-missing")
	validation := *model.FindProjectByKitsuID(db, "p-validation")

	// Before setting the missing flag, overview shows Connected and no missing issue.
	beforeBody := renderCurrentProductionOverview(db, httptest.NewRequest("GET", "/bot/admin/projects?project=p-missing&lang=en", nil), missing, "en", "success", "Connected", "")
	if !strings.Contains(beforeBody, "Connected") || strings.Contains(beforeBody, "Not found in Kitsu") {
		t.Fatalf("expected healthy overview before missing flag, got: %s", beforeBody)
	}

	// Mark p-missing (and even p-validation) as missing in Kitsu.
	model.SetSetting(db, model.ProductionMissingSettingKey("p-missing"), "2026-12-07T00:00:00Z")
	model.SetSetting(db, model.ProductionMissingSettingKey("p-validation"), "2026-12-07T00:00:00Z")

	// 1. Overview shows danger row + issue linking to settings.
	enOverview := renderCurrentProductionOverview(db, httptest.NewRequest("GET", "/bot/admin/projects?project=p-missing&lang=en", nil), missing, "en", "success", "Connected", "")
	if !strings.Contains(enOverview, `status-badge-danger`) || !strings.Contains(enOverview, "Not found in Kitsu") {
		t.Fatalf("expected danger missing pill in EN overview, got: %s", enOverview)
	}
	if !strings.Contains(enOverview, "This production has been deleted in Kitsu. If it is no longer needed, disconnect it from Settings.") || !strings.Contains(enOverview, "tab=settings") {
		t.Fatalf("expected missing issue with settings tab link in EN overview, got: %s", enOverview)
	}

	jaOverview := renderCurrentProductionOverview(db, httptest.NewRequest("GET", "/bot/admin/projects?project=p-missing&lang=ja", nil), missing, "ja", "success", "Connected", "")
	if !strings.Contains(jaOverview, "Kitsuに存在しません") || !strings.Contains(jaOverview, "このProductionはKitsuで削除されています。") {
		t.Fatalf("expected JA missing strings in overview, got: %s", jaOverview)
	}

	// 2. Header pill in renderIASelectedProduction: missing -> danger, ValidationOnly -> warning unchanged.
	headerW := httptest.NewRecorder()
	renderIASelectedProduction(headerW, httptest.NewRequest("GET", "/bot/admin/projects?project=p-missing&lang=en", nil), db, missing, "")
	if !strings.Contains(headerW.Body.String(), `<span class="status-pill danger" role="status">Not found in Kitsu</span>`) {
		t.Fatalf("expected danger header pill for missing production, got: %s", headerW.Body.String())
	}

	valW := httptest.NewRecorder()
	renderIASelectedProduction(valW, httptest.NewRequest("GET", "/bot/admin/projects?project=p-validation&lang=en", nil), db, validation, "")
	if !strings.Contains(valW.Body.String(), `<span class="status-pill warning" role="status">`) || strings.Contains(valW.Body.String(), "Not found in Kitsu") {
		t.Fatalf("expected ValidationOnly header pill unchanged, got: %s", valW.Body.String())
	}

	// 3. Production list pill and Connected count.
	listW := httptest.NewRecorder()
	renderIAProductionList(listW, httptest.NewRequest("GET", "/bot/admin/projects?lang=en", nil), db, "")
	listBody := listW.Body.String()
	if !strings.Contains(listBody, `<span class="status-pill danger">Not found in Kitsu</span>`) {
		t.Fatalf("expected danger pill in production list, got: %s", listBody)
	}
	if !strings.Contains(listBody, `Connected <strong>1</strong>`) {
		t.Fatalf("expected Connected count 1 (excluding missing production), got: %s", listBody)
	}

	counts := productionConnectionCountsWithDB(db, []model.Project{healthy, missing, validation})
	if counts != (productionCounts{Total: 2, Connected: 1, Disconnected: 0}) {
		t.Fatalf("unexpected counts with DB: %+v", counts)
	}
}
