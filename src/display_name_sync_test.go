package main

import (
	"app/src/api/kitsu"
	"app/src/model"
	"app/src/setup"
	"app/src/utils/config"
	"context"
	"errors"
	"testing"
	"time"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type personUpdateCall struct {
	personID  string
	firstName string
	lastName  string
}

func newDisplayNameSyncTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&model.Project{}, &model.UserMap{}, &model.Setting{}); err != nil {
		t.Fatalf("automigrate: %v", err)
	}
	return db
}

func makeGuildMember(id, username, globalName, nick string, isBot bool) setup.DiscordGuildMember {
	var m setup.DiscordGuildMember
	m.User.ID = id
	m.User.Username = username
	m.User.GlobalName = globalName
	m.User.Bot = isBot
	m.Nick = nick
	return m
}

func TestDisplayNameSyncPriorityAndSkipRules(t *testing.T) {
	db := newDisplayNameSyncTestDB(t)
	if err := db.Create(&model.Project{
		KitsuProjectID: "proj-1",
		Name:           "RUNNERS",
		DiscordGuildID: "1547265136526622791",
	}).Error; err != nil {
		t.Fatalf("create project: %v", err)
	}
	userMaps := []model.UserMap{
		{KitsuID: "p-nick", KitsuName: "Old Nick", DiscordGuildID: "other-guild", DiscordID: "d-nick", DiscordDisplayName: "stale-nick"},
		{KitsuID: "p-global", KitsuName: "松尾 侑恭", DiscordGuildID: "other-guild", DiscordID: "d-global", DiscordDisplayName: "stale-global"},
		{KitsuID: "p-user", KitsuName: "Old User", DiscordID: "d-user", DiscordDisplayName: "stale-user"},
		{KitsuID: "p-equal", KitsuName: "AlreadySame", DiscordID: "d-equal", DiscordDisplayName: "AlreadySame"},
		{KitsuID: "p-bot-discord", KitsuName: "Discord Bot", DiscordID: "d-bot"},
		{KitsuID: "p-bot-kitsu", KitsuName: "Kitsu Bot", DiscordID: "d-human-for-bot"},
		{KitsuID: "p-outside-guild", KitsuName: "Outside Guild", DiscordID: "d-outside"},
	}
	for _, um := range userMaps {
		if err := db.Create(&um).Error; err != nil {
			t.Fatalf("create user_map: %v", err)
		}
	}

	var updates []personUpdateCall
	now := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	deps := displayNameSyncDeps{
		now: func() time.Time { return now },
		listGuildMembers: func(guildID, botToken string) ([]setup.DiscordGuildMember, error) {
			return []setup.DiscordGuildMember{
				makeGuildMember("d-nick", "nick_user", "Nick Global", "Server Nick", false),
				makeGuildMember("d-global", "ukyo_user", "UKYOVFX", "", false),
				makeGuildMember("d-user", "username_only", "", "", false),
				makeGuildMember("d-equal", "equal_user", "AlreadySame", "", false),
				makeGuildMember("d-bot", "bot_user", "Bot Global", "Bot Nick", true),
				makeGuildMember("d-human-for-bot", "human_user", "Human Global", "", false),
			}, nil
		},
		getProjectTeam: func(ctx context.Context, projectID string) ([]kitsu.Person, error) {
			return []kitsu.Person{
				{ID: "p-nick", FirstName: "Old", LastName: "Nick", FullName: "Old Nick"},
				{ID: "p-global", FirstName: "松尾", LastName: "侑恭", FullName: "松尾 侑恭"},
				{ID: "p-user", FirstName: "Old", LastName: "User", FullName: "Old User"},
				{ID: "p-equal", FirstName: "AlreadySame", LastName: "", FullName: "AlreadySame"},
				{ID: "p-service", FirstName: "Web", LastName: "Publisher", FullName: "Web Publisher"},
				{ID: "p-bot-discord", FirstName: "Discord", LastName: "Bot", FullName: "Discord Bot"},
				{ID: "p-bot-kitsu", FirstName: "Kitsu", LastName: "Bot", FullName: "Kitsu Bot", IsBot: true},
				{ID: "p-outside-guild", FirstName: "Outside", LastName: "Guild", FullName: "Outside Guild"},
			}, nil
		},
		updatePersonName: func(ctx context.Context, personID, firstName, lastName string) (kitsu.Person, error) {
			updates = append(updates, personUpdateCall{personID: personID, firstName: firstName, lastName: lastName})
			return kitsu.Person{ID: personID, FirstName: firstName, LastName: lastName}, nil
		},
	}

	var conf config.Config
	conf.Discord.BotToken = "test-bot-token"
	runDisplayNameSyncWithDeps(context.Background(), conf, db, deps)

	if len(updates) != 3 {
		t.Fatalf("expected 3 updates (nick, global, username), got %d: %+v", len(updates), updates)
	}
	want := map[string]personUpdateCall{
		"p-nick":   {personID: "p-nick", firstName: "Server Nick", lastName: ""},
		"p-global": {personID: "p-global", firstName: "UKYOVFX", lastName: ""},
		"p-user":   {personID: "p-user", firstName: "username_only", lastName: ""},
	}
	for _, got := range updates {
		w, ok := want[got.personID]
		if !ok {
			t.Fatalf("unexpected update: %+v", got)
		}
		if got != w {
			t.Fatalf("update for %s = %+v, want %+v", got.personID, got, w)
		}
		delete(want, got.personID)
	}
	if len(want) != 0 {
		t.Fatalf("missing updates: %+v", want)
	}

	// Verify user_maps.discord_display_name and discord_guild_id were refreshed
	// from the live guild read (including for p-equal where Kitsu name already matched).
	var refreshedGlobal, refreshedEqual model.UserMap
	db.Where("kitsu_id = ?", "p-global").First(&refreshedGlobal)
	if refreshedGlobal.DiscordDisplayName != "UKYOVFX" || refreshedGlobal.DiscordGuildID != "1547265136526622791" {
		t.Fatalf("p-global user_map not healed: %+v", refreshedGlobal)
	}
	db.Where("kitsu_id = ?", "p-equal").First(&refreshedEqual)
	if refreshedEqual.DiscordDisplayName != "AlreadySame" || refreshedEqual.DiscordGuildID != "1547265136526622791" {
		t.Fatalf("p-equal user_map guild not healed: %+v", refreshedEqual)
	}
}

func TestDisplayNameSyncIntervalGuardAndDisableSetting(t *testing.T) {
	db := newDisplayNameSyncTestDB(t)
	if err := db.Create(&model.Project{
		KitsuProjectID: "proj-1",
		Name:           "RUNNERS",
		DiscordGuildID: "1547265136526622791",
	}).Error; err != nil {
		t.Fatalf("create project: %v", err)
	}
	if err := db.Create(&model.UserMap{
		KitsuID:   "p-1",
		KitsuName: "Old Name",
		DiscordID: "d-1",
	}).Error; err != nil {
		t.Fatalf("create user_map: %v", err)
	}

	now := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	calls := 0
	deps := displayNameSyncDeps{
		now: func() time.Time { return now },
		listGuildMembers: func(guildID, botToken string) ([]setup.DiscordGuildMember, error) {
			calls++
			return []setup.DiscordGuildMember{
				makeGuildMember("d-1", "user1", "New Name", "", false),
			}, nil
		},
		getProjectTeam: func(ctx context.Context, projectID string) ([]kitsu.Person, error) {
			return []kitsu.Person{{ID: "p-1", FirstName: "Old", LastName: "Name"}}, nil
		},
		updatePersonName: func(ctx context.Context, personID, firstName, lastName string) (kitsu.Person, error) {
			return kitsu.Person{ID: personID, FirstName: firstName, LastName: lastName}, nil
		},
	}

	var conf config.Config
	conf.Discord.BotToken = "test-bot-token"

	// 1st run: executes
	runDisplayNameSyncWithDeps(context.Background(), conf, db, deps)
	if calls != 1 {
		t.Fatalf("expected 1 call on first run, got %d", calls)
	}

	// 30 minutes later: blocked by 1h interval guard
	now = now.Add(30 * time.Minute)
	runDisplayNameSyncWithDeps(context.Background(), conf, db, deps)
	if calls != 1 {
		t.Fatalf("expected interval guard to block second run, got %d calls", calls)
	}

	// 61 minutes after first run: allowed again
	now = now.Add(31 * time.Minute)
	runDisplayNameSyncWithDeps(context.Background(), conf, db, deps)
	if calls != 2 {
		t.Fatalf("expected run after 1h interval, got %d calls", calls)
	}

	// Disabled via setting: does not run even after another 2h
	model.SetSetting(db, model.SettingDisplayNameSyncEnabled, "false")
	now = now.Add(2 * time.Hour)
	runDisplayNameSyncWithDeps(context.Background(), conf, db, deps)
	if calls != 2 {
		t.Fatalf("expected disabled setting to skip sync, got %d calls", calls)
	}
}

func TestDisplayNameSyncFailureOfOneMemberContinuesOthers(t *testing.T) {
	db := newDisplayNameSyncTestDB(t)
	if err := db.Create(&model.Project{
		KitsuProjectID: "proj-1",
		Name:           "RUNNERS",
		DiscordGuildID: "1547265136526622791",
	}).Error; err != nil {
		t.Fatalf("create project: %v", err)
	}
	for _, um := range []model.UserMap{
		{KitsuID: "p-fail", DiscordID: "d-fail"},
		{KitsuID: "p-ok", DiscordID: "d-ok"},
	} {
		if err := db.Create(&um).Error; err != nil {
			t.Fatalf("create user_map: %v", err)
		}
	}

	var attempted []string
	var succeeded []string
	deps := displayNameSyncDeps{
		now: func() time.Time { return time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC) },
		listGuildMembers: func(guildID, botToken string) ([]setup.DiscordGuildMember, error) {
			return []setup.DiscordGuildMember{
				makeGuildMember("d-fail", "u1", "Fail User", "", false),
				makeGuildMember("d-ok", "u2", "OK User", "", false),
			}, nil
		},
		getProjectTeam: func(ctx context.Context, projectID string) ([]kitsu.Person, error) {
			return []kitsu.Person{
				{ID: "p-fail", FirstName: "Old", LastName: "Fail"},
				{ID: "p-ok", FirstName: "Old", LastName: "OK"},
			}, nil
		},
		updatePersonName: func(ctx context.Context, personID, firstName, lastName string) (kitsu.Person, error) {
			attempted = append(attempted, personID)
			if personID == "p-fail" {
				return kitsu.Person{}, errors.New("kitsu 500")
			}
			succeeded = append(succeeded, personID)
			return kitsu.Person{ID: personID, FirstName: firstName, LastName: lastName}, nil
		},
	}

	var conf config.Config
	conf.Discord.BotToken = "test-bot-token"
	runDisplayNameSyncWithDeps(context.Background(), conf, db, deps)

	if len(attempted) != 2 || len(succeeded) != 1 || succeeded[0] != "p-ok" {
		t.Fatalf("expected p-fail to not stop p-ok; attempted=%v succeeded=%v", attempted, succeeded)
	}
}

func TestDisplayNameSyncExcludedMemberIsNeverOverwritten(t *testing.T) {
	db := newDisplayNameSyncTestDB(t)
	if err := db.Create(&model.Project{
		KitsuProjectID: "proj-1",
		Name:           "RUNNERS",
		DiscordGuildID: "1547265136526622791",
	}).Error; err != nil {
		t.Fatalf("create project: %v", err)
	}
	for _, um := range []model.UserMap{
		{KitsuID: "p-excluded", KitsuName: "Excluded Person", DiscordID: "d-excluded"},
		{KitsuID: "p-active", KitsuName: "Active Person", DiscordID: "d-active"},
	} {
		if err := db.Create(&um).Error; err != nil {
			t.Fatalf("create user_map: %v", err)
		}
	}
	if err := model.SetDisplayNameSyncMemberExcluded(db, "p-excluded", true); err != nil {
		t.Fatalf("exclude member: %v", err)
	}

	var updated []string
	deps := displayNameSyncDeps{
		now: func() time.Time { return time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC) },
		listGuildMembers: func(guildID, botToken string) ([]setup.DiscordGuildMember, error) {
			return []setup.DiscordGuildMember{
				makeGuildMember("d-excluded", "excluded", "Excluded Sync Name", "", false),
				makeGuildMember("d-active", "active", "Active Sync Name", "", false),
			}, nil
		},
		getProjectTeam: func(ctx context.Context, projectID string) ([]kitsu.Person, error) {
			return []kitsu.Person{
				{ID: "p-excluded", FirstName: "Excluded", LastName: "Person"},
				{ID: "p-active", FirstName: "Active", LastName: "Person"},
			}, nil
		},
		updatePersonName: func(ctx context.Context, personID, firstName, lastName string) (kitsu.Person, error) {
			updated = append(updated, personID)
			return kitsu.Person{ID: personID, FirstName: firstName, LastName: lastName}, nil
		},
	}

	var conf config.Config
	conf.Discord.BotToken = "test-bot-token"
	runDisplayNameSyncWithDeps(context.Background(), conf, db, deps)

	if len(updated) != 1 || updated[0] != "p-active" {
		t.Fatalf("excluded member must not be overwritten; updated=%v", updated)
	}
	if _, recorded := model.DisplayNameSyncOriginalNameFor(db, "p-excluded"); recorded {
		t.Fatal("an excluded member must not gain an original-name record")
	}
	if original, recorded := model.DisplayNameSyncOriginalNameFor(db, "p-active"); !recorded || original.FirstName != "Active" || original.LastName != "Person" {
		t.Fatalf("active member original name = %+v recorded=%v", original, recorded)
	}
}

func TestDisplayNameSyncOriginalNameIsRecordedOnce(t *testing.T) {
	db := newDisplayNameSyncTestDB(t)
	if err := db.Create(&model.Project{
		KitsuProjectID: "proj-1",
		Name:           "RUNNERS",
		DiscordGuildID: "1547265136526622791",
	}).Error; err != nil {
		t.Fatalf("create project: %v", err)
	}
	if err := db.Create(&model.UserMap{KitsuID: "p-1", KitsuName: "Original Person", DiscordID: "d-1"}).Error; err != nil {
		t.Fatalf("create user_map: %v", err)
	}

	now := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	currentName := kitsu.Person{ID: "p-1", FirstName: "Original", LastName: "Person"}
	discordName := "First Sync"
	var updated []string
	deps := displayNameSyncDeps{
		now: func() time.Time { return now },
		listGuildMembers: func(guildID, botToken string) ([]setup.DiscordGuildMember, error) {
			return []setup.DiscordGuildMember{makeGuildMember("d-1", "user1", discordName, "", false)}, nil
		},
		getProjectTeam: func(ctx context.Context, projectID string) ([]kitsu.Person, error) {
			return []kitsu.Person{currentName}, nil
		},
		updatePersonName: func(ctx context.Context, personID, firstName, lastName string) (kitsu.Person, error) {
			updated = append(updated, firstName)
			currentName.FirstName = firstName
			currentName.LastName = lastName
			return currentName, nil
		},
	}

	var conf config.Config
	conf.Discord.BotToken = "test-bot-token"

	runDisplayNameSyncWithDeps(context.Background(), conf, db, deps)
	original, recorded := model.DisplayNameSyncOriginalNameFor(db, "p-1")
	if !recorded || original.FirstName != "Original" || original.LastName != "Person" {
		t.Fatalf("original name after first sync = %+v recorded=%v", original, recorded)
	}

	now = now.Add(2 * time.Hour)
	discordName = "Second Sync"
	runDisplayNameSyncWithDeps(context.Background(), conf, db, deps)
	if len(updated) != 2 || updated[1] != "Second Sync" {
		t.Fatalf("second sync must overwrite again; updated=%v", updated)
	}
	original, recorded = model.DisplayNameSyncOriginalNameFor(db, "p-1")
	if !recorded || original.FirstName != "Original" || original.LastName != "Person" {
		t.Fatalf("original name must survive later syncs, got %+v recorded=%v", original, recorded)
	}
}
