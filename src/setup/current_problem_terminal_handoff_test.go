package setup

import (
	"strings"
	"testing"

	"app/src/api/kitsu"
	"app/src/model"
)

// A Task Type the wiring graph only ever uses as a destination is the last
// stage of the pipeline: no route hands off from it, so an empty outgoing route
// is its normal state and the banner must not report it as a wiring gap.
func TestCurrentProblemCardTerminalTaskTypeHasNoHandoffGap(t *testing.T) {
	db := newRoutingGapDB(t)
	t.Setenv("DISCORD_BOT_TOKEN", "")
	stubTaskTypeLister(t,
		kitsu.TaskType{ID: "tt-anim", Name: "Animation"},
		kitsu.TaskType{ID: "tt-comp", Name: "Compositing"},
		kitsu.TaskType{ID: "tt-grade", Name: "ColorGrading"},
	)
	if err := model.SaveStudioTaskRoute(db, model.StudioTaskRoute{FromTaskTypeID: "tt-anim", FromTaskTypeName: "Animation", NotifyTaskTypeIDs: "tt-comp"}); err != nil {
		t.Fatalf("save studio route: %v", err)
	}
	if err := model.SaveStudioTaskRoute(db, model.StudioTaskRoute{FromTaskTypeID: "tt-comp", FromTaskTypeName: "Compositing", NotifyTaskTypeIDs: "tt-grade"}); err != nil {
		t.Fatalf("save studio route: %v", err)
	}

	if card := bannerTestProblemCard(t, db); strings.Contains(card, "ハンドオフ経路が未設定") {
		t.Fatalf("a finishing stage must not be reported as a wiring gap, got: %s", card)
	}

	// Once nothing hands off into it the same Task Type is an ordinary stage
	// again, so it needs a route of its own. Compositing stays configured
	// because a route stored as "none" is a deliberate choice.
	if err := model.SaveStudioTaskRoute(db, model.StudioTaskRoute{FromTaskTypeID: "tt-comp", FromTaskTypeName: "Compositing", NotifyTaskTypeIDs: model.TaskRouteNone}); err != nil {
		t.Fatalf("save studio route: %v", err)
	}
	card := bannerTestProblemCard(t, db)
	if !strings.Contains(card, "ハンドオフ経路が未設定のタスクタイプが 1 件あります（ColorGrading）") {
		t.Fatalf("expected the former destination reported once it is no longer a destination, got: %s", card)
	}
}

// A Production override can add a destination the studio wiring does not name.
// The terminal judgement reads the effective graph, so that destination is a
// finishing stage too and is not reported.
func TestCurrentProblemCardProductionOverrideDestinationIsTerminal(t *testing.T) {
	db := newRoutingGapDB(t)
	t.Setenv("DISCORD_BOT_TOKEN", "")
	stubTaskTypeLister(t,
		kitsu.TaskType{ID: "tt-anim", Name: "Animation"},
		kitsu.TaskType{ID: "tt-grade", Name: "ColorGrading"},
	)
	if err := model.SaveStudioTaskRoute(db, model.StudioTaskRoute{FromTaskTypeID: "tt-anim", FromTaskTypeName: "Animation", NotifyTaskTypeIDs: model.TaskRouteNone}); err != nil {
		t.Fatalf("save studio route: %v", err)
	}
	if err := model.SaveProductionTaskRoute(db, model.ProductionTaskRoute{ProductionID: "p1", FromTaskTypeID: "tt-anim", FromTaskTypeName: "Animation", NotifyTaskTypeIDs: "tt-grade"}); err != nil {
		t.Fatalf("save production route: %v", err)
	}

	if card := bannerTestProblemCard(t, db); strings.Contains(card, "ハンドオフ経路が未設定") {
		t.Fatalf("the override destination is a finishing stage and must not be reported, got: %s", card)
	}
}
