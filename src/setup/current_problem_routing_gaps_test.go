package setup

import (
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"app/src/api/kitsu"
	"app/src/model"

	"gorm.io/gorm"
)

const bannerTestGuildID = "111111111111111111"

var errBannerTestMembers = errors.New("Discord member list unavailable")

func bannerTestProblemCard(t *testing.T, db *gorm.DB) string {
	t.Helper()
	return currentProblemCard("ja", httptest.NewRequest("GET", "/bot/admin/health?lang=ja", nil), db, nil)
}

func newRoutingGapDB(t *testing.T) *gorm.DB {
	t.Helper()
	db := newIAViewDB(t)
	t.Setenv("DISCORD_WEBHOOK_URL", "")
	SetEffectiveRuntimeConfig(EffectiveRuntimeConfig{})
	t.Cleanup(func() { SetEffectiveRuntimeConfig(EffectiveRuntimeConfig{}) })
	model.SetSetting(db, AppOperationPatternSettingKey, OperationPatternInternal)
	if err := model.CreateProject(db, "p1", "Production One", "", bannerTestGuildID, "", "ja"); err != nil {
		t.Fatalf("create project: %v", err)
	}
	return db
}

func stubTaskTypeLister(t *testing.T, taskTypes ...kitsu.TaskType) {
	t.Helper()
	oldForum := forumTaskTypeLister
	oldHandoff := handoffTaskTypeLister
	t.Cleanup(func() {
		forumTaskTypeLister = oldForum
		handoffTaskTypeLister = oldHandoff
	})
	forumTaskTypeLister = func(*gorm.DB, string) []kitsu.TaskType { return taskTypes }
	handoffTaskTypeLister = func(*gorm.DB, string) []kitsu.TaskType { return taskTypes }
}

func saveForumRoute(t *testing.T, db *gorm.DB, taskTypeID, taskTypeName, channelID string) {
	t.Helper()
	saveForumRouteFor(t, db, "p1", taskTypeID, taskTypeName, channelID)
}

func saveForumRouteFor(t *testing.T, db *gorm.DB, productionID, taskTypeID, taskTypeName, channelID string) {
	t.Helper()
	var config model.ProductionForumConfig
	if err := db.Where("production_id = ?", productionID).First(&config).Error; err != nil {
		if err := db.Create(&model.ProductionForumConfig{ProductionID: productionID, GuildID: bannerTestGuildID}).Error; err != nil {
			t.Fatalf("create forum config: %v", err)
		}
	}
	if err := db.Create(&model.ProductionForumRoute{
		ProductionID: productionID, TaskTypeID: taskTypeID, TaskTypeName: taskTypeName, ForumChannelID: channelID,
	}).Error; err != nil {
		t.Fatalf("create forum route: %v", err)
	}
}

// TestCurrentProblemCardUnroutedTaskTypes covers a Task Type that exists in
// Kitsu but has no forum route: it must appear even though it has no tasks,
// and disappear once it is routed.
func TestCurrentProblemCardUnroutedTaskTypes(t *testing.T) {
	db := newRoutingGapDB(t)
	t.Setenv("DISCORD_BOT_TOKEN", "")
	stubTaskTypeLister(t,
		kitsu.TaskType{ID: "tt-anim", Name: "Animation"},
		kitsu.TaskType{ID: "tt-sim", Name: "Simulation"},
		kitsu.TaskType{ID: "tt-bgm", Name: "BGM"},
	)

	// A Production with no forum settings at all is reported as incomplete
	// elsewhere and must not fill this banner with every Task Type.
	if card := bannerTestProblemCard(t, db); strings.Contains(card, "フォーラム未割当") {
		t.Fatalf("expected no unrouted warning without forum settings, got: %s", card)
	}

	saveForumRoute(t, db, "tt-anim", "Animation", "999000111222333444")
	card := bannerTestProblemCard(t, db)
	if !strings.Contains(card, "フォーラム未割当のタスクタイプが 2 件あります（Simulation、BGM）") {
		t.Fatalf("expected unrouted Task Types named in the banner, got: %s", card)
	}

	saveForumRoute(t, db, "tt-sim", "Simulation", "999000111222333445")
	saveForumRoute(t, db, "tt-bgm", "BGM", "999000111222333446")
	if card := bannerTestProblemCard(t, db); strings.Contains(card, "フォーラム未割当") {
		t.Fatalf("expected no unrouted warning once every Task Type is routed, got: %s", card)
	}
}

// TestCurrentProblemCardUnroutedTaskTypesPerProduction covers two rules the
// banner shares with the poller: the same Task Type name in two Productions is
// two unrouted routings, not one, and a route row counts as routed even while
// its forum is still empty.
func TestCurrentProblemCardUnroutedTaskTypesPerProduction(t *testing.T) {
	db := newRoutingGapDB(t)
	t.Setenv("DISCORD_BOT_TOKEN", "")
	if err := model.CreateProject(db, "p2", "Production Two", "", bannerTestGuildID, "", "ja"); err != nil {
		t.Fatalf("create second project: %v", err)
	}
	stubTaskTypeLister(t,
		kitsu.TaskType{ID: "tt-anim", Name: "Animation"},
		kitsu.TaskType{ID: "tt-concept", Name: "Concept"},
	)
	saveForumRoute(t, db, "tt-anim", "Animation", "999000111222333444")
	saveForumRouteFor(t, db, "p2", "tt-anim", "Animation", "999000111222333445")

	card := bannerTestProblemCard(t, db)
	if !strings.Contains(card, "フォーラム未割当のタスクタイプが 2 件あります（Concept (Production One)、Concept (Production Two)）") {
		t.Fatalf("expected the same Task Type counted once per Production, got: %s", card)
	}

	// The poller treats a route row as routed whatever its forum holds, so the
	// banner must drop the row it would otherwise name.
	saveForumRoute(t, db, "tt-concept", "Concept", "")
	card = bannerTestProblemCard(t, db)
	if !strings.Contains(card, "フォーラム未割当のタスクタイプが 1 件あります（Concept）") {
		t.Fatalf("expected the route row with no forum to count as routed, got: %s", card)
	}
}

// TestCurrentProblemCardUnsetHandoffRoutes covers Task Types with neither a
// Production override nor a studio-common handoff route.
func TestCurrentProblemCardUnsetHandoffRoutes(t *testing.T) {
	db := newRoutingGapDB(t)
	t.Setenv("DISCORD_BOT_TOKEN", "")
	stubTaskTypeLister(t,
		kitsu.TaskType{ID: "tt-anim", Name: "Animation"},
		kitsu.TaskType{ID: "tt-comp", Name: "Compositing"},
		kitsu.TaskType{ID: "tt-sim", Name: "Simulation"},
	)

	card := bannerTestProblemCard(t, db)
	if !strings.Contains(card, "ハンドオフ経路が未設定のタスクタイプが 3 件あります（Animation、Compositing、Simulation）") {
		t.Fatalf("expected every unwired Task Type in the banner, got: %s", card)
	}

	// A studio-common route covers the Task Type for every Production.
	if err := model.SaveStudioTaskRoute(db, model.StudioTaskRoute{FromTaskTypeID: "tt-anim", FromTaskTypeName: "Animation", NotifyTaskTypeIDs: "tt-comp"}); err != nil {
		t.Fatalf("save studio route: %v", err)
	}
	// A Production override covers it for this Production only.
	if err := model.SaveProductionTaskRoute(db, model.ProductionTaskRoute{ProductionID: "p1", FromTaskTypeID: "tt-comp", FromTaskTypeName: "Compositing", NotifyTaskTypeIDs: model.TaskRouteNone}); err != nil {
		t.Fatalf("save production route: %v", err)
	}
	card = bannerTestProblemCard(t, db)
	if !strings.Contains(card, "ハンドオフ経路が未設定のタスクタイプが 1 件あります（Simulation）") {
		t.Fatalf("expected only the unwired Task Type in the banner, got: %s", card)
	}

	if err := model.SaveStudioTaskRoute(db, model.StudioTaskRoute{FromTaskTypeID: "tt-sim", FromTaskTypeName: "Simulation", NotifyTaskTypeIDs: "tt-anim"}); err != nil {
		t.Fatalf("save studio route: %v", err)
	}
	if card := bannerTestProblemCard(t, db); strings.Contains(card, "ハンドオフ経路が未設定") {
		t.Fatalf("expected no handoff warning once every Task Type is wired, got: %s", card)
	}
}

func stubTeamAndMembers(t *testing.T, team []kitsu.Person, members []DiscordGuildMember, memberErr error) {
	t.Helper()
	oldTeam := reviewerProductionTeamReader
	oldMembers := reviewerGuildMembersForGuild
	t.Cleanup(func() {
		reviewerProductionTeamReader = oldTeam
		reviewerGuildMembersForGuild = oldMembers
	})
	reviewerProductionTeamReader = func(*gorm.DB, string) ([]kitsu.Person, error) { return team, nil }
	reviewerGuildMembersForGuild = func(string, string) ([]DiscordGuildMember, error) { return members, memberErr }
}

func discordMember(id, username string) DiscordGuildMember {
	var member DiscordGuildMember
	member.User.ID = id
	member.User.Username = username
	return member
}

// TestCurrentProblemCardUnlinkedDiscordMembers covers the Discord link count:
// a missing User Linking row and a Discord user who is not a member of the
// Production's server both count, so the number is never under-reported.
func TestCurrentProblemCardUnlinkedDiscordMembers(t *testing.T) {
	db := newRoutingGapDB(t)
	t.Setenv("DISCORD_BOT_TOKEN", "test-bot-token")
	stubTaskTypeLister(t)

	team := []kitsu.Person{
		{ID: "person-linked", FullName: "Linked Person", Email: "linked@example.test", Active: true},
		{ID: "person-unmapped", FullName: "Unmapped Person", Email: "unmapped@example.test", Active: true},
		{ID: "person-absent", FullName: "Absent Person", Email: "absent@example.test", Active: true},
	}
	for _, user := range []model.UserMap{
		{KitsuID: "person-linked", KitsuName: "Linked Person", KitsuEmail: "linked@example.test", DiscordID: "222222222222222222"},
		{KitsuID: "person-absent", KitsuName: "Absent Person", KitsuEmail: "absent@example.test", DiscordID: "333333333333333333"},
	} {
		if err := db.Create(&user).Error; err != nil {
			t.Fatalf("create user map: %v", err)
		}
	}

	// Only the linked person is a member of the Production's server.
	stubTeamAndMembers(t, team, []DiscordGuildMember{discordMember("222222222222222222", "linked")}, nil)
	card := bannerTestProblemCard(t, db)
	if !strings.Contains(card, "Discord未連携のメンバーが 2 人います") {
		t.Fatalf("expected both the unmapped and the non-member person counted, got: %s", card)
	}

	// Both now resolve, so the line disappears.
	stubTeamAndMembers(t, team, []DiscordGuildMember{
		discordMember("222222222222222222", "linked"),
		discordMember("333333333333333333", "absent"),
		discordMember("444444444444444444", "unmapped"),
	}, nil)
	if err := db.Create(&model.UserMap{KitsuID: "person-unmapped", KitsuName: "Unmapped Person", KitsuEmail: "unmapped@example.test", DiscordID: "444444444444444444"}).Error; err != nil {
		t.Fatalf("create user map: %v", err)
	}
	if card := bannerTestProblemCard(t, db); strings.Contains(card, "Discord未連携のメンバー") {
		t.Fatalf("expected no unlinked warning once every member resolves, got: %s", card)
	}
}

// TestCurrentProblemCardUnlinkedMembersUnknownIsNotZero covers an unreadable
// Discord member list: the banner must stay silent instead of reporting 0.
func TestCurrentProblemCardUnlinkedMembersUnknownIsNotZero(t *testing.T) {
	db := newRoutingGapDB(t)
	t.Setenv("DISCORD_BOT_TOKEN", "test-bot-token")
	stubTaskTypeLister(t)
	stubTeamAndMembers(t,
		[]kitsu.Person{{ID: "person-unmapped", FullName: "Unmapped Person", Active: true}},
		nil, errBannerTestMembers)
	if got := bannerTestProblemCard(t, db); strings.Contains(got, "Discord未連携のメンバー") {
		t.Fatalf("expected no unlinked warning while the member list is unreadable, got: %s", got)
	}
}

// TestSystemStatusPageRendersRoutingGapRows proves the rows reach the rendered
// System Status page, not just the banner builder.
func TestSystemStatusPageRendersRoutingGapRows(t *testing.T) {
	t.Setenv("KITSU_HOSTNAME", "")
	t.Setenv("KITSUSYNC_LOCAL_PROFILE", "")
	db := newRoutingGapDB(t)
	t.Setenv("DISCORD_BOT_TOKEN", "")
	stubTaskTypeLister(t,
		kitsu.TaskType{ID: "tt-anim", Name: "Animation"},
		kitsu.TaskType{ID: "tt-sim", Name: "Simulation"},
	)
	saveForumRoute(t, db, "tt-anim", "Animation", "999000111222333444")

	w := httptest.NewRecorder()
	renderIAHealth(w, httptest.NewRequest("GET", "/bot/admin/health?lang=ja", nil), db, time.Minute)
	body := w.Body.String()
	for _, want := range []string{
		"現在の問題",
		"フォーラム未割当のタスクタイプが 1 件あります（Simulation）",
		"ハンドオフ経路が未設定のタスクタイプが 2 件あります（Animation、Simulation）",
		`href="/bot/admin/projects?lang=ja"`,
		`href="/bot/admin/bot?lang=ja"`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("System Status page missing %q", want)
		}
	}
}
