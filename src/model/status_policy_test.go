package model

import (
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func newPolicyDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file::memory:?cache=shared&_busy_timeout=5000"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&StudioStatusPolicy{}, &StudioTaskRoute{}, &ProductionTaskRoute{}, &NotificationDecision{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	return db
}

// The classification dictionary settles the known names and refuses to guess
// the rest: unknown names are ambiguous, never silently none.
func TestClassifyStatusName(t *testing.T) {
	cases := map[string]string{
		"Waiting For Approval": StatusNatureReview,
		"waiting for approval": StatusNatureReview,
		"Retake":               StatusNatureRetake,
		"Done":                 StatusNatureDone,
		"Approved":             StatusNatureDone,
		"Work In Progress":     StatusNatureWIP,
		"Todo":                 StatusNatureNone,
		"Ready To Start":       StatusNatureNone,
		"Neutral":              StatusNatureNone,
		"Rejected":             StatusNatureAmbiguous,
		"Final Check":          StatusNatureAmbiguous,
		"":                     StatusNatureAmbiguous,
	}
	for name, want := range cases {
		if got := ClassifyStatusName(name); got != want {
			t.Errorf("ClassifyStatusName(%q) = %q, want %q", name, got, want)
		}
	}
}

// The reconcile classifies new statuses, queues the ambiguous ones, and a
// rename that would change the nature is queued instead of applied.
func TestReconcileStudioStatusPolicies(t *testing.T) {
	db := newPolicyDB(t)
	statuses := []StatusInfo{
		{ID: "s-done", Name: "Done"},
		{ID: "s-mystery", Name: "Rejected"},
	}
	if err := ReconcileStudioStatusPolicies(db, statuses); err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	policies, err := LoadStudioStatusPolicies(db)
	if err != nil {
		t.Fatal(err)
	}
	if policies["s-done"].Nature != StatusNatureDone {
		t.Fatalf("done nature = %q", policies["s-done"].Nature)
	}
	if policies["s-mystery"].Nature != StatusNatureAmbiguous {
		t.Fatalf("mystery nature = %q", policies["s-mystery"].Nature)
	}

	// A rename Done -> Approved keeps the nature, so the snapshot just moves.
	if err := ReconcileStudioStatusPolicies(db, []StatusInfo{{ID: "s-done", Name: "Approved"}}); err != nil {
		t.Fatal(err)
	}
	policies, _ = LoadStudioStatusPolicies(db)
	if policies["s-done"].StatusName != "Approved" || policies["s-done"].Nature != StatusNatureDone {
		t.Fatalf("after harmless rename: %+v", policies["s-done"])
	}

	// A rename of an existing status preserves its previously determined nature
	// and updates only the stored display name (even if the new name would not
	// match the English dictionary or would match a different nature).
	if err := ReconcileStudioStatusPolicies(db, []StatusInfo{{ID: "s-done", Name: "完了カスタム"}}); err != nil {
		t.Fatal(err)
	}
	policies, _ = LoadStudioStatusPolicies(db)
	if policies["s-done"].StatusName != "完了カスタム" || policies["s-done"].Nature != StatusNatureDone {
		t.Fatalf("rename should preserve nature: %+v", policies["s-done"])
	}

	// A manual classification is also preserved on rename.
	if err := SetStudioStatusPolicyNature(db, "s-mystery", "Rejected", StatusNatureNone); err != nil {
		t.Fatal(err)
	}
	if err := ReconcileStudioStatusPolicies(db, []StatusInfo{{ID: "s-mystery", Name: "Done"}}); err != nil {
		t.Fatal(err)
	}
	policies, _ = LoadStudioStatusPolicies(db)
	if policies["s-mystery"].StatusName != "Done" || policies["s-mystery"].Nature != StatusNatureNone {
		t.Fatalf("manual nature overwritten: %+v", policies["s-mystery"])
	}
}

func TestClassifyStatusFlagFallback(t *testing.T) {
	cases := []struct {
		name string
		info StatusInfo
		want string
	}{
		{
			name: "name wins over flags",
			info: StatusInfo{ID: "1", Name: "Waiting For Approval", IsDone: true},
			want: StatusNatureReview,
		},
		{
			name: "is_feedback_request fallback",
			info: StatusInfo{ID: "2", Name: "確認待ち", IsFeedbackRequest: true},
			want: StatusNatureReview,
		},
		{
			name: "is_retake fallback",
			info: StatusInfo{ID: "3", Name: "リテイク", IsRetake: true},
			want: StatusNatureRetake,
		},
		{
			name: "is_done fallback",
			info: StatusInfo{ID: "4", Name: "完了", IsDone: true},
			want: StatusNatureDone,
		},
		{
			name: "no name match and no flags stays ambiguous",
			info: StatusInfo{ID: "5", Name: "カスタム状態"},
			want: StatusNatureAmbiguous,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ClassifyStatus(tc.info); got != tc.want {
				t.Fatalf("ClassifyStatus(%+v) = %q, want %q", tc.info, got, tc.want)
			}
		})
	}
}

func TestReconcileStudioStatusPoliciesFlagFallbackAndAmbiguousList(t *testing.T) {
	db := newPolicyDB(t)
	statuses := []StatusInfo{
		{ID: "s-wfa-jp", Name: "確認待ち", IsFeedbackRequest: true},
		{ID: "s-retake-jp", Name: "修正依頼", IsRetake: true},
		{ID: "s-done-jp", Name: "完了", IsDone: true},
		{ID: "s-ambig", Name: "保留中"},
	}
	if err := ReconcileStudioStatusPolicies(db, statuses); err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	policies, err := LoadStudioStatusPolicies(db)
	if err != nil {
		t.Fatal(err)
	}
	if policies["s-wfa-jp"].Nature != StatusNatureReview {
		t.Fatalf("s-wfa-jp nature = %q, want review", policies["s-wfa-jp"].Nature)
	}
	if policies["s-retake-jp"].Nature != StatusNatureRetake {
		t.Fatalf("s-retake-jp nature = %q, want retake", policies["s-retake-jp"].Nature)
	}
	if policies["s-done-jp"].Nature != StatusNatureDone {
		t.Fatalf("s-done-jp nature = %q, want done", policies["s-done-jp"].Nature)
	}
	ambiguous, err := ListAmbiguousStudioStatusPolicies(db)
	if err != nil {
		t.Fatal(err)
	}
	if len(ambiguous) != 1 || ambiguous[0].StatusID != "s-ambig" {
		t.Fatalf("ambiguous = %+v, want [s-ambig]", ambiguous)
	}
}

// Route resolution: a production override wins over the studio default, and
// an explicit "none" override silences the row for that Production only.
func TestEffectiveTaskRouteInheritance(t *testing.T) {
	db := newPolicyDB(t)
	if err := SaveStudioTaskRoute(db, StudioTaskRoute{FromTaskTypeID: "tt-layout", FromTaskTypeName: "Layout", NotifyTaskTypeIDs: "tt-anim,tt-light"}); err != nil {
		t.Fatal(err)
	}
	ids, origin, found, err := EffectiveTaskRoute(db, "prod-1", "tt-layout")
	if err != nil || !found || origin != "studio" || len(ids) != 2 {
		t.Fatalf("studio: ids=%v origin=%q found=%v err=%v", ids, origin, found, err)
	}
	if err := SaveProductionTaskRoute(db, ProductionTaskRoute{ProductionID: "prod-1", FromTaskTypeID: "tt-layout", NotifyTaskTypeIDs: TaskRouteNone}); err != nil {
		t.Fatal(err)
	}
	ids, origin, found, err = EffectiveTaskRoute(db, "prod-1", "tt-layout")
	if err != nil || !found || origin != "override" || len(ids) != 0 {
		t.Fatalf("override none: ids=%v origin=%q found=%v err=%v", ids, origin, found, err)
	}
	// Another Production still sees the studio default.
	ids, origin, found, err = EffectiveTaskRoute(db, "prod-2", "tt-layout")
	if err != nil || !found || origin != "studio" || len(ids) != 2 {
		t.Fatalf("other production: ids=%v origin=%q found=%v err=%v", ids, origin, found, err)
	}
	// Deleting the override restores the inheritance.
	if err := DeleteProductionTaskRoute(db, "prod-1", "tt-layout"); err != nil {
		t.Fatal(err)
	}
	_, origin, found, err = EffectiveTaskRoute(db, "prod-1", "tt-layout")
	if err != nil || !found || origin != "studio" {
		t.Fatalf("after delete: origin=%q found=%v err=%v", origin, found, err)
	}
	// An unwired task type reports found=false.
	if _, _, found, err := EffectiveTaskRoute(db, "prod-1", "tt-unknown"); err != nil || found {
		t.Fatalf("unknown: found=%v err=%v", found, err)
	}
}
