package setup

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"app/src/model"
	"gorm.io/gorm"
)

// strongDeleteForumValidationPass accepts every forum candidate, the way a
// forum channel that exists as a forum in the guild verifies.
func strongDeleteForumValidationPass(_ string, _ model.Project, _ string, _ string, _ []model.ProductionForumRoute, candidates []connectedProductionChannelCandidate) ([]connectedProductionChannelValidationResult, []connectedProductionChannelValidationResult, string, []string) {
	deletable := make([]connectedProductionChannelValidationResult, 0, len(candidates))
	for _, candidate := range candidates {
		deletable = append(deletable, connectedProductionChannelValidationResult{ChannelID: candidate.ChannelID, StoredNames: append([]string(nil), candidate.StoredNames...)})
	}
	return deletable, nil, "forum validated", []string{"forum validated"}
}

func installStrongDeleteForumSeam(t *testing.T, fn func(string, model.Project, string, string, []model.ProductionForumRoute, []connectedProductionChannelCandidate) ([]connectedProductionChannelValidationResult, []connectedProductionChannelValidationResult, string, []string)) {
	t.Helper()
	old := strongDeleteForumValidate
	strongDeleteForumValidate = fn
	t.Cleanup(func() { strongDeleteForumValidate = old })
}

// addStrongDeleteForumRoutes stores one forum route per channel ID, the way a
// forum-era Production records its routed Discord forums.
func addStrongDeleteForumRoutes(t *testing.T, db *gorm.DB, productionID string, forumChannelIDs ...string) {
	t.Helper()
	if err := db.AutoMigrate(&model.ProductionForumRoute{}); err != nil {
		t.Fatalf("migrate forum routes: %v", err)
	}
	for i, channelID := range forumChannelIDs {
		route := model.ProductionForumRoute{
			ProductionID:     productionID,
			TaskTypeID:       fmt.Sprintf("forum-task-type-%d", i+1),
			TaskTypeName:     fmt.Sprintf("Forum Task %d", i+1),
			ForumChannelID:   channelID,
			ForumChannelName: "Forum " + channelID,
		}
		if err := db.Create(&route).Error; err != nil {
			t.Fatalf("create forum route: %v", err)
		}
	}
}

func countStrongDeleteForumRoutes(t *testing.T, db *gorm.DB, productionID string) int64 {
	t.Helper()
	var count int64
	if err := db.Model(&model.ProductionForumRoute{}).Where("production_id = ?", productionID).Count(&count).Error; err != nil {
		t.Fatalf("count forum routes: %v", err)
	}
	return count
}

func TestStrongDeleteForumOnlyProductionDeletesForumsCategoryAndConnection(t *testing.T) {
	project, db, _ := newStrongDeleteFixture(t, 0, false)
	addStrongDeleteForumRoutes(t, db, project.KitsuProjectID, "forum-1", "forum-2")
	var deleted []string
	installStrongDeleteTestSeams(t, func(channelID, _ string) error {
		deleted = append(deleted, channelID)
		return nil
	}, func(productionID string, db *gorm.DB, token string) error {
		return deleteProjectConnectionOnlyForMutation(productionID, db, token)
	})
	installStrongDeleteForumSeam(t, strongDeleteForumValidationPass)

	result := executeConnectedProductionStrongDelete("en", *project, "guild-1", "bot-token", db)
	if !result.ConnectionDeleted || !result.CategoryDeleted || len(result.Failed) != 0 || len(result.Skipped) != 0 {
		t.Fatalf("forum-only production did not converge: %+v", result)
	}
	if len(result.Deleted) != 2 {
		t.Fatalf("forum channel deletions were not counted: deleted=%+v", result.Deleted)
	}
	want := map[string]bool{"forum-1": true, "forum-2": true, project.DiscordCategoryID: true}
	for _, id := range deleted {
		delete(want, id)
	}
	if len(want) != 0 {
		t.Fatalf("forum resources or category were not deleted, missing %v (deleted %v)", want, deleted)
	}
	assertStrongDeleteComplete(t, db, project.KitsuProjectID)
	if got := countStrongDeleteForumRoutes(t, db, project.KitsuProjectID); got != 0 {
		t.Fatalf("forum routes remained after connection cleanup: %d", got)
	}
}

func TestStrongDeleteMixedProductionKeepsForumDeletionWhenLegacyCandidateSkipped(t *testing.T) {
	project, db, channelIDs := newStrongDeleteFixture(t, 1, true)
	addStrongDeleteForumRoutes(t, db, project.KitsuProjectID, "forum-1")
	var deleted []string
	installStrongDeleteTestSeams(t, func(channelID, _ string) error {
		deleted = append(deleted, channelID)
		return nil
	}, func(productionID string, db *gorm.DB, token string) error {
		return deleteProjectConnectionOnlyForMutation(productionID, db, token)
	})
	installStrongDeleteForumSeam(t, strongDeleteForumValidationPass)
	strongDeleteValidateCandidates = func(_ string, _ model.Project, _ string, _ string, _ []model.ProjectWebhook, candidates []connectedProductionChannelCandidate) ([]connectedProductionChannelValidationResult, []connectedProductionChannelValidationResult, string, []string) {
		return nil, []connectedProductionChannelValidationResult{{ChannelID: channelIDs[0], Reason: "Skipped: legacy channel is not verifiable"}}, "legacy validated", nil
	}

	result := executeConnectedProductionStrongDelete("en", *project, "guild-1", "bot-token", db)
	if !result.ConnectionDeleted || !result.CategoryDeleted {
		t.Fatalf("legacy skip blocked a forum-complete teardown: %+v", result)
	}
	for _, id := range deleted {
		if id == channelIDs[0] {
			t.Fatalf("skipped legacy channel was deleted blindly: %v", deleted)
		}
	}
	if !containsStrongDeleteID(deleted, "forum-1") {
		t.Fatalf("forum channel was not deleted: %v", deleted)
	}
	if len(result.Skipped) != 1 || result.Skipped[0].ChannelID != channelIDs[0] || result.Skipped[0].Reason == "" {
		t.Fatalf("legacy skip was not reported with its reason: %+v", result.Skipped)
	}
	assertStrongDeleteComplete(t, db, project.KitsuProjectID)
}

func TestStrongDeleteForumOwnershipFailureBlocksConnectionCleanup(t *testing.T) {
	project, db, _ := newStrongDeleteFixture(t, 0, false)
	addStrongDeleteForumRoutes(t, db, project.KitsuProjectID, "forum-1")
	var deleted []string
	installStrongDeleteTestSeams(t, func(channelID, _ string) error {
		deleted = append(deleted, channelID)
		return nil
	}, func(productionID string, db *gorm.DB, token string) error {
		return deleteProjectConnectionOnlyForMutation(productionID, db, token)
	})
	installStrongDeleteForumSeam(t, func(_ string, _ model.Project, _ string, _ string, _ []model.ProductionForumRoute, candidates []connectedProductionChannelCandidate) ([]connectedProductionChannelValidationResult, []connectedProductionChannelValidationResult, string, []string) {
		skipped := make([]connectedProductionChannelValidationResult, 0, len(candidates))
		for _, candidate := range candidates {
			skipped = append(skipped, connectedProductionChannelValidationResult{ChannelID: candidate.ChannelID, Reason: "Skipped: current channel type is 0, not the expected forum channel type 15."})
		}
		return nil, skipped, "forum validated", nil
	})

	result := executeConnectedProductionStrongDelete("en", *project, "guild-1", "bot-token", db)
	if len(deleted) != 0 {
		t.Fatalf("unverifiable forum channel was deleted: %v", deleted)
	}
	if result.ConnectionDeleted || result.CategoryDeleted || result.ConnectionError == "" || result.CategoryError == "" {
		t.Fatalf("forum ownership failure did not hold connection cleanup: %+v", result)
	}
	if len(result.Skipped) != 1 || result.Skipped[0].Reason == "" {
		t.Fatalf("forum skip was not reported with its reason: %+v", result.Skipped)
	}
	if model.FindProjectByKitsuID(db, project.KitsuProjectID) == nil || countStrongDeleteForumRoutes(t, db, project.KitsuProjectID) != 1 {
		t.Fatal("connection or forum route was removed despite the held cleanup")
	}
}

func TestStrongDeleteForumChannelDeleteFailureBlocksConnectionCleanup(t *testing.T) {
	project, db, _ := newStrongDeleteFixture(t, 0, false)
	addStrongDeleteForumRoutes(t, db, project.KitsuProjectID, "forum-1")
	var deleted []string
	installStrongDeleteTestSeams(t, func(channelID, _ string) error {
		deleted = append(deleted, channelID)
		if channelID == "forum-1" {
			return fmt.Errorf("forum delete rejected: response body secret-token")
		}
		return nil
	}, func(productionID string, db *gorm.DB, token string) error {
		return deleteProjectConnectionOnlyForMutation(productionID, db, token)
	})
	installStrongDeleteForumSeam(t, strongDeleteForumValidationPass)

	result := executeConnectedProductionStrongDelete("en", *project, "guild-1", "bot-token", db)
	if len(result.Failed) != 1 || result.Failed[0].ChannelID != "forum-1" {
		t.Fatalf("forum delete failure was not reported: %+v", result.Failed)
	}
	if strings.Contains(result.Failed[0].Reason, "secret-token") {
		t.Fatalf("forum delete error leaked upstream detail: %q", result.Failed[0].Reason)
	}
	if containsStrongDeleteID(deleted, project.DiscordCategoryID) {
		t.Fatal("category was deleted while a forum channel delete failed")
	}
	if result.ConnectionDeleted || result.CategoryDeleted {
		t.Fatalf("forum delete failure was treated as complete: %+v", result)
	}
	if model.FindProjectByKitsuID(db, project.KitsuProjectID) == nil || countStrongDeleteForumRoutes(t, db, project.KitsuProjectID) != 1 {
		t.Fatal("connection or forum route was removed despite the failed forum delete")
	}
}

func TestStrongDeleteResultNeverClaimsRemovalWhenNothingWasDeleted(t *testing.T) {
	project := model.Project{KitsuProjectID: "nothing-deleted", Name: "Nothing Deleted Production", DiscordCategoryID: "category-1"}
	result := connectedProductionChannelDeleteExecution{
		Skipped:         []connectedProductionChannelValidationResult{{ChannelID: "forum-1", Reason: "Skipped: current forum channel was not found in the guild channel list."}},
		CategoryError:   "Category deletion was deferred because managed channel cleanup is incomplete.",
		ConnectionError: "Connection cleanup was skipped because Discord deletion did not complete.",
	}
	body := renderIAConnectedProductionDeleteResultRefined("en", httptest.NewRequest("GET", "/bot/admin/projects?lang=en", nil), project, result)
	if strings.Contains(body, "were removed") || strings.Contains(body, "Deletion complete") {
		t.Fatal("IA result claimed removal although nothing was deleted")
	}
	for _, want := range []string{"Nothing was removed from Discord or KitsuSync", "current forum channel was not found"} {
		if !strings.Contains(body, want) {
			t.Fatalf("IA result missing %q", want)
		}
	}
	page := renderConnectedProductionStrongDeleteResultPage("en", httptest.NewRequest("GET", "/bot/admin/projects?lang=en", nil), project, result)
	if strings.Contains(page, "removed the connection") || !strings.Contains(page, "Nothing was removed from Discord or KitsuSync") {
		t.Fatal("strong delete result page did not state that nothing was removed")
	}
}

func containsStrongDeleteID(ids []string, want string) bool {
	for _, id := range ids {
		if id == want {
			return true
		}
	}
	return false
}
