package setup

import (
	"strings"
	"testing"

	"app/src/api/kitsu"
	"app/src/model"
)

// TestCurrentProblemCardUnlinkedMembersExcludeServiceAccounts covers the owner
// report that the banner counted "Kitsu Dev" and "Web Publisher" as unlinked
// team members. Service accounts are not team members, so the count must skip
// Kitsu's bot flag, KitsuSync's own Kitsu account, and the persons the studio
// hid from the Production Team tab, and only report real members.
func TestCurrentProblemCardUnlinkedMembersExcludeServiceAccounts(t *testing.T) {
	db := newRoutingGapDB(t)
	t.Setenv("DISCORD_BOT_TOKEN", "test-bot-token")
	stubTaskTypeLister(t)

	model.SetSetting(db, RuntimeKitsuEmailSettingKey, "sync-bot@example.test")
	if err := model.AddHiddenTeamPersonID(db, "person-web-publisher"); err != nil {
		t.Fatalf("hide team person: %v", err)
	}

	team := []kitsu.Person{
		{ID: "person-human", FullName: "Human Member", Email: "human@example.test", Active: true},
		{ID: "person-kitsu-dev", FullName: "Kitsu Dev", Email: "kitsu-dev@example.test", Active: true, IsBot: true},
		{ID: "person-web-publisher", FullName: "Web Publisher", Email: "webpublisher@example.test", Active: true},
		{ID: "person-sync-bot", FullName: "KitsuSync Bot", Email: "sync-bot@example.test", Active: true},
	}
	stubTeamAndMembers(t, team, []DiscordGuildMember{}, nil)

	card := bannerTestProblemCard(t, db)
	if !strings.Contains(card, "Discord未連携のメンバーが 1 人います") {
		t.Fatalf("expected only the real member counted, got: %s", card)
	}

	// Linking the one real member leaves nothing to report: the three service
	// accounts must not keep the warning alive.
	if err := db.Create(&model.UserMap{KitsuID: "person-human", KitsuName: "Human Member", KitsuEmail: "human@example.test", DiscordID: "222222222222222222"}).Error; err != nil {
		t.Fatalf("create user map: %v", err)
	}
	stubTeamAndMembers(t, team, []DiscordGuildMember{discordMember("222222222222222222", "human")}, nil)
	if card := bannerTestProblemCard(t, db); strings.Contains(card, "Discord未連携のメンバー") {
		t.Fatalf("expected no unlinked warning once the real member is linked, got: %s", card)
	}
}
