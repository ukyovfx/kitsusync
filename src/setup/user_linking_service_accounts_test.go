package setup

import (
	"strings"
	"testing"

	"app/src/model"
)

// The service-account judgement the current-problems banner uses also keeps Bot
// and service accounts out of the User Linking mapping list: they are not
// linkable humans. They stay visible, folded below the human rows, so an
// existing link can still be reviewed.
func TestUserLinkingMappingListFoldsServiceAccountsBelowHumans(t *testing.T) {
	db := newSetupStateTestDB(t)
	if err := db.AutoMigrate(&model.UserMap{}); err != nil {
		t.Fatal(err)
	}
	model.SetSetting(db, RuntimeKitsuEmailSettingKey, "sync-bot@example.test")
	if err := model.AddHiddenTeamPersonID(db, "person-web-publisher"); err != nil {
		t.Fatalf("hide team person: %v", err)
	}

	people := []KitsuPerson{
		{ID: "person-human", FullName: "Human Member", Email: "human@example.test", Active: true},
		{ID: "person-kitsu-dev", FullName: "Kitsu Dev", Email: "kitsu-dev@example.test", Active: true, IsBot: true},
		{ID: "person-web-publisher", FullName: "Web Publisher", Email: "webpublisher@example.test", Active: true},
		{ID: "person-sync-bot", FullName: "KitsuSync Bot", Email: "sync-bot@example.test", Active: true},
	}
	humans, serviceAccounts := splitUserLinkingPeople(db, people)
	if len(humans) != 1 || humans[0].ID != "person-human" {
		t.Fatalf("expected only the human to be linkable, got: %+v", humans)
	}
	if len(serviceAccounts) != 3 {
		t.Fatalf("expected the three service accounts separated, got: %+v", serviceAccounts)
	}

	directory := globalDiscordDirectory{
		SelectedGuild: DiscordGuild{ID: "123456789012345677", Name: "Studio"},
		Options:       []globalDiscordUserOption{{ID: "123456789012345678", Name: "Discord One"}},
	}
	body := renderGlobalUserLinkingTable(db, "en", directory, humans, serviceAccounts)

	humanRow := strings.Index(body, "Human Member")
	accountSection := strings.Index(body, `<details class="advanced-details user-linking-service-accounts">`)
	if humanRow < 0 || accountSection < 0 {
		t.Fatalf("expected the human rows and the folded service-account section: %s", body)
	}
	if accountSection < humanRow {
		t.Fatalf("service accounts must sit below the human rows: %s", body)
	}
	if !strings.Contains(body, "Bot and service accounts (3)") {
		t.Fatalf("expected the folded summary with its count: %s", body)
	}
	for _, account := range []string{"Kitsu Dev", "Web Publisher", "KitsuSync Bot"} {
		if strings.Index(body, account) < accountSection {
			t.Fatalf("%q must not appear in the human mapping list: %s", account, body)
		}
	}
}
