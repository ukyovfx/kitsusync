package setup

import (
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"app/src/model"
	"gorm.io/gorm"
)

// newWizardGateDB returns a DB whose prerequisites are ready (Kitsu configured
// with a stored runtime token), so the wizard reaches the status step gate.
func newWizardGateDB(t *testing.T) *gorm.DB {
	t.Helper()
	t.Setenv(RuntimeSecretKeyFileEnv, filepath.Join(t.TempDir(), "runtime-secret.key"))
	db := newIAViewDB(t)
	model.SetSetting(db, "kitsu.hostname", "https://kitsu.synthetic.invalid/api")
	if err := setRuntimeKitsuToken(db, "synthetic-kitsu-token"); err != nil {
		t.Fatal(err)
	}
	return db
}

func saveWizardStatusAssignment(t *testing.T, db *gorm.DB) {
	t.Helper()
	if err := model.SetStudioStatusPolicyNature(db, "s-wfa", "Waiting For Approval", model.StatusNatureReview); err != nil {
		t.Fatal(err)
	}
}

func TestWizardStatusStepBlocksProductionUntilAssignmentSaved(t *testing.T) {
	stubForumLookups(t, nil)
	db := newWizardGateDB(t)
	projects := []KitsuProject{{ID: "p-1", Name: "Synthetic Production"}}

	r := httptest.NewRequest("GET", "/bot/setup?lang=en&wizard_step=3", nil)
	if got := wizardStep(r, "bot-token", db, "", ""); got != wizardStepStatuses {
		t.Fatalf("unassigned wizard reached step %d, want the task-status step %d", got, wizardStepStatuses)
	}
	body := renderSetupWizard("en", r, db, projects, nil, "bot-token", wizardStepProduction)
	if strings.Contains(body, `id="wizard-production"`) {
		t.Fatal("Production step rendered before the task statuses were assigned")
	}
	if !strings.Contains(body, `name="return_to" value="setup_wizard"`) {
		t.Fatal("unassigned task-status step did not offer the save form")
	}

	saveWizardStatusAssignment(t, db)
	if got := wizardStep(r, "bot-token", db, "", ""); got != wizardStepProduction {
		t.Fatalf("assigned wizard step = %d, want the Production step %d", got, wizardStepProduction)
	}
	body = renderSetupWizard("en", r, db, projects, nil, "bot-token", wizardStepProduction)
	if !strings.Contains(body, `id="wizard-production"`) {
		t.Fatal("Production step did not render once the assignment was saved")
	}
}

func TestAutoDerivedStatusPoliciesDoNotSatisfyTheStatusStep(t *testing.T) {
	db := newWizardGateDB(t)
	// Reconcile creates policies from status names without any operator action.
	if err := db.Create(&model.StudioStatusPolicy{StatusID: "s-wfa", StatusName: "Waiting For Approval", Nature: model.StatusNatureReview, Manual: false}).Error; err != nil {
		t.Fatal(err)
	}
	if studioStatusAssignmentSaved(db) {
		t.Fatal("an automatically derived policy was treated as an operator assignment")
	}
}

func TestSavedAssignmentWithoutSpeakingRoleDoesNotSatisfyTheStatusStep(t *testing.T) {
	db := newWizardGateDB(t)
	if err := model.SetStudioStatusPolicyNature(db, "s-wip", "Work In Progress", model.StatusNatureWIP); err != nil {
		t.Fatal(err)
	}
	if studioStatusAssignmentSaved(db) {
		t.Fatal("a saved assignment with no waiting, retake or done role satisfied the step")
	}
}

func TestSatisfiedStatusStepPassesThroughWithEditAffordance(t *testing.T) {
	stubForumLookups(t, nil)
	db := newWizardGateDB(t)
	saveWizardStatusAssignment(t, db)

	r := httptest.NewRequest("GET", "/bot/setup?lang=en&wizard_step=2", nil)
	body := renderWizardStatuses("en", r, db)
	if strings.Contains(body, `name="return_to"`) {
		t.Fatal("satisfied status step still rendered the save form")
	}
	if !strings.Contains(body, "wizard_step=3") || !strings.Contains(body, "/bot/admin/bot/statuses") {
		t.Fatal("satisfied status step missing its Next link or edit affordance")
	}
}

func TestStudioForumStatusRolesSeedFromSavedAssignment(t *testing.T) {
	stubForumLookups(t, nil)
	db := newWizardGateDB(t)
	statuses, err := forumStatusLister(db)
	if err != nil {
		t.Fatal(err)
	}

	// Without a saved assignment the name template fills the rows.
	if got := studioForumStatusRoles(db, statuses); len(got) != len(forumTemplateStatusRolesFrom(statuses)) {
		t.Fatalf("unassigned seed = %+v, want the name template", got)
	}

	// The operator moved Done to Retake and left the rest unassigned.
	if err := model.SetStudioStatusPolicyNature(db, "s-retake", "Retake", model.StatusNatureRetake); err != nil {
		t.Fatal(err)
	}
	if err := model.SetStudioStatusPolicyNature(db, "s-done", "Done", model.StatusNatureRetake); err != nil {
		t.Fatal(err)
	}
	if err := model.SetStudioStatusPolicyNature(db, "s-wfa", "Waiting For Approval", model.StatusNatureNone); err != nil {
		t.Fatal(err)
	}
	if err := model.SetStudioStatusPolicyNature(db, "s-wip", "WIP", model.StatusNatureNone); err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, row := range studioForumStatusRoles(db, statuses) {
		got[row.StatusID] = row.Role
	}
	want := map[string]string{"s-retake": model.ForumRoleRetake, "s-done": model.ForumRoleRetake}
	if len(got) != len(want) || got["s-retake"] != want["s-retake"] || got["s-done"] != want["s-done"] {
		t.Fatalf("saved assignment seed = %v, want %v", got, want)
	}
}
