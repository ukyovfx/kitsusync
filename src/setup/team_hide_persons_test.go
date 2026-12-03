package setup

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"app/src/api/kitsu"
	"app/src/model"
	"gorm.io/gorm"
)

func TestTeamTabHidesExcludedPersonsAndRendersHiddenSection(t *testing.T) {
	db := newIAViewDB(t)
	project := model.Project{KitsuProjectID: "team-hide-render", Name: "Team Hide Render"}
	if err := db.Create(&project).Error; err != nil {
		t.Fatal(err)
	}
	if err := model.AddHiddenTeamPersonID(db, "p-hidden"); err != nil {
		t.Fatal(err)
	}
	oldTeamReader := reviewerProductionTeamReader
	t.Cleanup(func() {
		reviewerProductionTeamReader = oldTeamReader
	})
	reviewerProductionTeamReader = func(*gorm.DB, string) ([]kitsu.Person, error) {
		return []kitsu.Person{
			{ID: "p-visible", FullName: "Visible Artist", Email: "visible@example.invalid", Active: true},
			{ID: "p-hidden", FullName: "Web Publisher", Email: "webpub@example.invalid", Active: true},
			{ID: "p-bot", FullName: "Kitsu Bot", Email: "bot@example.invalid", IsBot: true, Active: true},
		}, nil
	}

	req := httptest.NewRequest(http.MethodGet, "/bot/admin/projects?project=team-hide-render&tab=team&lang=en", nil)
	body := renderCurrentProductionTeam(db, req, project, "en")

	tbodyStart := strings.Index(body, "<tbody>")
	tbodyEnd := strings.Index(body, "</tbody>")
	if tbodyStart < 0 || tbodyEnd < tbodyStart {
		t.Fatalf("missing tbody in rendered team page: %s", body)
	}
	tbody := body[tbodyStart:tbodyEnd]
	afterTable := body[tbodyEnd:]

	if !strings.Contains(tbody, "Visible Artist") {
		t.Fatalf("expected Visible Artist in table rows, got: %s", tbody)
	}
	if strings.Contains(tbody, "Web Publisher") {
		t.Fatalf("hidden person Web Publisher must not appear in table rows, got: %s", tbody)
	}
	if strings.Contains(body, "Kitsu Bot") {
		t.Fatalf("bot person must not appear anywhere, got: %s", body)
	}
	if !strings.Contains(afterTable, "<details ") || strings.Contains(afterTable, "<details open") {
		t.Fatalf("expected collapsed-by-default <details> section after table, got: %s", afterTable)
	}
	if !strings.Contains(afterTable, "Hidden people") {
		t.Fatalf("expected Hidden people summary, got: %s", afterTable)
	}
	if !strings.Contains(afterTable, `name="team_unhide_kitsu_id" value="p-hidden"`) {
		t.Fatalf("expected restore button for hidden person, got: %s", afterTable)
	}
	if strings.Contains(afterTable, `name="team_unhide_kitsu_id" value="p-visible"`) {
		t.Fatalf("visible person must not have a restore button, got: %s", afterTable)
	}
	if !strings.Contains(afterTable, `<select name="team_hide_kitsu_id"`) || !strings.Contains(afterTable, `<option value="p-visible">Visible Artist</option>`) {
		t.Fatalf("expected visible person in hide select, got: %s", afterTable)
	}
	if strings.Contains(afterTable, `<option value="p-hidden">`) {
		t.Fatalf("hidden person must not appear in hide select, got: %s", afterTable)
	}
}

func TestTeamTabHideAndUnhidePostActions(t *testing.T) {
	db := newIAViewDB(t)
	project := model.Project{KitsuProjectID: "team-hide-post", Name: "Team Hide Post", DiscordGuildID: "11111111111111111"}
	if err := db.Create(&project).Error; err != nil {
		t.Fatal(err)
	}

	postAction := func(values url.Values) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/bot/admin/projects?project=team-hide-post&tab=team&lang=en", strings.NewReader(values.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rr := httptest.NewRecorder()
		AdminProjectsHandler(db, project.DiscordGuildID, "bot-token")(rr, req)
		return rr
	}

	rrHide := postAction(url.Values{
		"action":             {"hide_team_person"},
		"project_id":         {project.KitsuProjectID},
		"team_hide_kitsu_id": {"p-1"},
	})
	if rrHide.Code != http.StatusSeeOther || !strings.Contains(rrHide.Header().Get("Location"), "project=team-hide-post&tab=team") {
		t.Fatalf("unexpected hide redirect: status=%d loc=%q", rrHide.Code, rrHide.Header().Get("Location"))
	}
	if got := model.HiddenTeamPersonIDs(db); !reflect.DeepEqual(got, []string{"p-1"}) {
		t.Fatalf("expected [p-1], got %v", got)
	}

	// Empty ID is ignored.
	rrEmpty := postAction(url.Values{
		"action":             {"hide_team_person"},
		"project_id":         {project.KitsuProjectID},
		"team_hide_kitsu_id": {"  "},
	})
	if rrEmpty.Code != http.StatusSeeOther {
		t.Fatalf("unexpected empty hide status=%d", rrEmpty.Code)
	}
	if got := model.HiddenTeamPersonIDs(db); !reflect.DeepEqual(got, []string{"p-1"}) {
		t.Fatalf("expected [p-1] unchanged after empty hide, got %v", got)
	}

	rrUnhide := postAction(url.Values{
		"action":               {"unhide_team_person"},
		"project_id":           {project.KitsuProjectID},
		"team_unhide_kitsu_id": {"p-1"},
	})
	if rrUnhide.Code != http.StatusSeeOther || !strings.Contains(rrUnhide.Header().Get("Location"), "project=team-hide-post&tab=team") {
		t.Fatalf("unexpected unhide redirect: status=%d loc=%q", rrUnhide.Code, rrUnhide.Header().Get("Location"))
	}
	if got := model.HiddenTeamPersonIDs(db); len(got) != 0 {
		t.Fatalf("expected empty list after unhide, got %v", got)
	}
}
