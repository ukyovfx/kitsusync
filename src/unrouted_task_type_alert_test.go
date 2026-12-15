package main

import (
	"bytes"
	"strings"
	"testing"
	"time"

	gookitslog "github.com/gookit/slog"

	"app/src/api/discord"
	"app/src/forum"
	"app/src/model"
	"app/src/setup"
	"app/src/utils/config"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func unroutedAlertTestDB(t *testing.T, name string) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+name+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.AutoMigrate(
		&model.Project{}, &model.Setting{},
		&model.ProductionForumConfig{}, &model.ProductionForumRoute{},
		&model.ProductionForumStatusRole{}, &model.ProductionForumTag{},
		&model.ForumBaseline{}, &model.ForumTask{}, &model.ForumOutbox{},
	); err != nil {
		t.Fatal(err)
	}
	return db
}

// unroutedAlertSettings returns complete forum settings that route only tt-comp,
// so tt-anim is the Task Type the owner has not added as a forum.
func unroutedAlertSettings() model.ProductionForumSettings {
	settings := model.ProductionForumSettings{
		Config: model.ProductionForumConfig{ProductionID: "prod-1", GuildID: "guild-1"},
		Routes: []model.ProductionForumRoute{{
			ProductionID: "prod-1", TaskTypeID: "tt-comp", TaskTypeName: "Compositing",
			ForumChannelID: "forum-1", ForumChannelName: "Compositing",
		}},
		StatusRoles: []model.ProductionForumStatusRole{
			{ProductionID: "prod-1", StatusID: "s-wfa", StatusName: "WFA", Role: model.ForumRoleWFA},
			{ProductionID: "prod-1", StatusID: "s-retake", StatusName: "Retake", Role: model.ForumRoleRetake},
			{ProductionID: "prod-1", StatusID: "s-done", StatusName: "Done", Role: model.ForumRoleDone},
		},
		Tags: []model.ProductionForumTag{
			{ProductionID: "prod-1", ForumChannelID: "forum-1", Role: model.ForumRoleWFA, TagID: "tag-wfa"},
			{ProductionID: "prod-1", ForumChannelID: "forum-1", Role: model.ForumRoleRetake, TagID: "tag-retake"},
			{ProductionID: "prod-1", ForumChannelID: "forum-1", Role: model.ForumRoleDone, TagID: "tag-done"},
		},
	}
	return settings
}

// unroutedAlertHarness wires an ops-alert channel, a stubbable sender and a
// fresh runtime state, and returns the captured payload contents.
func unroutedAlertHarness(t *testing.T, db *gorm.DB) (*[]string, *config.Config) {
	t.Helper()
	t.Setenv("DISCORD_WEBHOOK_URL", "")
	if err := model.SetSettingWithError(db, setup.AppOpsAlertChannelIDSettingKey, "111222333444555666"); err != nil {
		t.Fatal(err)
	}
	oldStats := setup.Stats
	setup.Stats = &setup.RuntimeStats{}
	oldChannel := sendOpsChannelMessage
	oldWebhook := sendOpsWebhookMessage
	t.Cleanup(func() {
		setup.Stats = oldStats
		sendOpsChannelMessage = oldChannel
		sendOpsWebhookMessage = oldWebhook
	})
	sent := &[]string{}
	sendOpsChannelMessage = func(botToken, channelID string, payload discord.Payload) discord.SendResult {
		*sent = append(*sent, payload.Content)
		return discord.SendResult{MessageID: "ops-msg"}
	}
	sendOpsWebhookMessage = func(payload discord.Payload, webhookURL, threadID, threadName string) discord.SendResult {
		*sent = append(*sent, payload.Content)
		return discord.SendResult{MessageID: "ops-webhook"}
	}
	conf := &config.Config{}
	conf.Discord.BotToken = "bot-token"
	return sent, conf
}

// The notice goes out once per Task Type: the second poll stays quiet, and a
// restart repeats nothing because the marker lives in the settings table.
func TestUnroutedTaskTypeAlertIsSentOncePerTaskType(t *testing.T) {
	db := unroutedAlertTestDB(t, "")
	if err := model.CreateProject(db, "prod-1", "Test Prod", "", "guild-1", "", "en"); err != nil {
		t.Fatal(err)
	}
	sent, conf := unroutedAlertHarness(t, db)
	sighting := forum.UnroutedTaskType{
		ProductionID: "prod-1", ProductionName: "Test Prod",
		TaskTypeID: "tt-anim", TaskTypeName: "Animation",
	}

	notifyUnroutedTaskType(*conf, db, sighting)
	if len(*sent) != 1 {
		t.Fatalf("first poll sent %d notices, want 1", len(*sent))
	}
	if content := (*sent)[0]; !strings.Contains(content, "Test Prod") || !strings.Contains(content, "Animation") {
		t.Fatalf("notice names = %q, want both the Production and the Task Type", content)
	}
	if key := model.UnroutedTaskTypeAlertKey("prod-1", "tt-anim"); strings.TrimSpace(model.GetSetting(db, key)) == "" {
		t.Fatal("the sent notice was not recorded in settings")
	}

	// Second poll in the same process.
	notifyUnroutedTaskType(*conf, db, sighting)
	// Restart: the in-memory state is gone, the settings marker is not.
	setup.Stats = &setup.RuntimeStats{}
	notifyUnroutedTaskType(*conf, db, sighting)
	if len(*sent) != 1 {
		t.Fatalf("sent %d notices, want 1 (once per Task Type, also across a restart)", len(*sent))
	}
}

// Routing the Task Type clears its marker, so the notice can fire again if the
// route is removed later. A still-unrouted Task Type keeps its marker.
func TestUnroutedTaskTypeAlertResetsWhenTheTaskTypeIsRouted(t *testing.T) {
	db := unroutedAlertTestDB(t, "")
	if err := model.CreateProject(db, "prod-1", "Test Prod", "", "guild-1", "", "en"); err != nil {
		t.Fatal(err)
	}
	sent, conf := unroutedAlertHarness(t, db)
	anim := forum.UnroutedTaskType{ProductionID: "prod-1", ProductionName: "Test Prod", TaskTypeID: "tt-anim", TaskTypeName: "Animation"}
	sim := forum.UnroutedTaskType{ProductionID: "prod-1", ProductionName: "Test Prod", TaskTypeID: "tt-sim", TaskTypeName: "Simulation"}

	notifyUnroutedTaskType(*conf, db, anim)
	notifyUnroutedTaskType(*conf, db, sim)
	if len(*sent) != 2 {
		t.Fatalf("sent %d notices, want 2 (one per Task Type)", len(*sent))
	}

	settings := unroutedAlertSettings()
	settings.Routes = append(settings.Routes, model.ProductionForumRoute{
		ProductionID: "prod-1", TaskTypeID: "tt-anim", TaskTypeName: "Animation",
		ForumChannelID: "forum-2", ForumChannelName: "Animation",
	})
	for _, role := range []string{model.ForumRoleWFA, model.ForumRoleRetake, model.ForumRoleDone} {
		settings.Tags = append(settings.Tags, model.ProductionForumTag{
			ProductionID: "prod-1", ForumChannelID: "forum-2", Role: role, TagID: "tag-2-" + role,
		})
	}
	if err := model.SaveProductionForumSettings(db, settings); err != nil {
		t.Fatalf("save settings: %v", err)
	}
	if value := model.GetSetting(db, model.UnroutedTaskTypeAlertKey("prod-1", "tt-anim")); value != "" {
		t.Fatalf("routing tt-anim kept its marker %q, want it cleared", value)
	}
	if value := model.GetSetting(db, model.UnroutedTaskTypeAlertKey("prod-1", "tt-sim")); value == "" {
		t.Fatal("routing tt-anim cleared the marker of the still-unrouted tt-sim")
	}

	// The route is removed again: the notice fires a second time.
	if err := model.SaveProductionForumSettings(db, unroutedAlertSettings()); err != nil {
		t.Fatalf("remove route: %v", err)
	}
	notifyUnroutedTaskType(*conf, db, anim)
	if len(*sent) != 3 {
		t.Fatalf("sent %d notices, want 3 after the route was removed again", len(*sent))
	}
}

// A failed delivery leaves no marker, so the next poll retries it — bounded by
// the same MaxOpsAlertRetries ceiling as the other one-shot ops alerts.
func TestUnroutedTaskTypeAlertRetriesWhenDeliveryFails(t *testing.T) {
	db := unroutedAlertTestDB(t, "")
	if err := model.CreateProject(db, "prod-1", "Test Prod", "", "guild-1", "", "en"); err != nil {
		t.Fatal(err)
	}
	sent, conf := unroutedAlertHarness(t, db)
	sighting := forum.UnroutedTaskType{ProductionID: "prod-1", ProductionName: "Test Prod", TaskTypeID: "tt-anim", TaskTypeName: "Animation"}
	key := model.UnroutedTaskTypeAlertKey("prod-1", "tt-anim")

	// First delivery fails, the retry succeeds.
	calls := 0
	sendOpsChannelMessage = func(botToken, channelID string, payload discord.Payload) discord.SendResult {
		calls++
		*sent = append(*sent, payload.Content)
		return discord.SendResult{FailureCategory: "permission_denied"}
	}
	notifyUnroutedTaskType(*conf, db, sighting)
	if calls != 1 {
		t.Fatalf("delivery attempts = %d, want 1", calls)
	}
	if value := model.GetSetting(db, key); value != "" {
		t.Fatalf("a failed delivery recorded the marker %q", value)
	}
	sendOpsChannelMessage = func(botToken, channelID string, payload discord.Payload) discord.SendResult {
		calls++
		*sent = append(*sent, payload.Content)
		return discord.SendResult{MessageID: "ops-msg"}
	}
	notifyUnroutedTaskType(*conf, db, sighting)
	if calls != 2 {
		t.Fatalf("delivery attempts = %d, want 2 (the failed one is retried)", calls)
	}
	if value := model.GetSetting(db, key); value == "" {
		t.Fatal("the successful retry did not record the marker")
	}

	// A destination that never accepts stops being retried.
	sendOpsChannelMessage = func(botToken, channelID string, payload discord.Payload) discord.SendResult {
		calls++
		return discord.SendResult{FailureCategory: "permission_denied"}
	}
	model.DeleteSetting(db, key)
	setup.Stats = &setup.RuntimeStats{}
	calls = 0
	for i := 0; i < setup.MaxOpsAlertRetries+10; i++ {
		notifyUnroutedTaskType(*conf, db, sighting)
	}
	if calls != setup.MaxOpsAlertRetries {
		t.Fatalf("delivery attempts = %d, want the %d-attempt ceiling", calls, setup.MaxOpsAlertRetries)
	}
}

// Every registered language carries the notice, it always names both the
// Production and the Task Type, and an embedded language reads its own pack
// instead of falling back to English.
func TestUnroutedTaskTypeAlertIsLocalizedInEveryLanguage(t *testing.T) {
	contents := map[string]string{}
	for _, code := range []string{"ja", "en", "ko", "zh-Hans", "zh-Hant", "fr", "es"} {
		db := unroutedAlertTestDB(t, code)
		if err := model.CreateProject(db, "prod-1", "Test Prod", "", "guild-1", "", code); err != nil {
			t.Fatal(err)
		}
		sent, conf := unroutedAlertHarness(t, db)
		notifyUnroutedTaskType(*conf, db, forum.UnroutedTaskType{
			ProductionID: "prod-1", ProductionName: "Test Prod",
			TaskTypeID: "tt-anim", TaskTypeName: "Simulation",
		})
		if len(*sent) != 1 {
			t.Fatalf("%s: sent %d notices, want 1", code, len(*sent))
		}
		content := (*sent)[0]
		if strings.Contains(content, "[missing translation") {
			t.Fatalf("%s: notice is missing translations: %q", code, content)
		}
		if !strings.Contains(content, "Simulation") || !strings.Contains(content, "Test Prod") {
			t.Fatalf("%s: notice = %q, want the Production and Task Type names", code, content)
		}
		contents[code] = content
	}
	for _, code := range []string{"ko", "zh-Hans", "zh-Hant", "fr", "es"} {
		if contents[code] == contents["en"] {
			t.Errorf("%s: notice is the English text, so its pack entry was not used: %q", code, contents[code])
		}
	}
}

// The marker survives the process by construction, so a notice that was given
// up is not re-sent after a restart.
func TestUnroutedTaskTypeAlertMarkerIsTimed(t *testing.T) {
	db := unroutedAlertTestDB(t, "")
	if err := model.CreateProject(db, "prod-1", "Test Prod", "", "guild-1", "", "en"); err != nil {
		t.Fatal(err)
	}
	_, conf := unroutedAlertHarness(t, db)
	notifyUnroutedTaskType(*conf, db, forum.UnroutedTaskType{
		ProductionID: "prod-1", ProductionName: "Test Prod", TaskTypeID: "tt-anim", TaskTypeName: "Animation",
	})
	value := model.GetSetting(db, model.UnroutedTaskTypeAlertKey("prod-1", "tt-anim"))
	if _, err := time.Parse(time.RFC3339, value); err != nil {
		t.Fatalf("marker = %q, want an RFC3339 timestamp: %v", value, err)
	}
}

// freezeSettingsWrites makes every settings write fail, so a test can prove
// what happens when the "already told" marker cannot be stored.
func freezeSettingsWrites(t *testing.T, db *gorm.DB) func() {
	t.Helper()
	for _, stmt := range []string{
		`CREATE TRIGGER freeze_settings_insert BEFORE INSERT ON settings BEGIN SELECT RAISE(ABORT, 'settings are frozen'); END`,
		`CREATE TRIGGER freeze_settings_update BEFORE UPDATE ON settings BEGIN SELECT RAISE(ABORT, 'settings are frozen'); END`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("create freeze trigger: %v", err)
		}
	}
	return func() {
		for _, name := range []string{"freeze_settings_insert", "freeze_settings_update"} {
			if err := db.Exec(`DROP TRIGGER ` + name).Error; err != nil {
				t.Fatalf("drop %s: %v", name, err)
			}
		}
	}
}

// The first poll after the notice shipped is a baseline: the Task Types already
// in use before it are recorded without a notice, and a restart does not turn
// the next poll into another first poll.
func TestUnroutedTaskTypeBaselineKeepsTheUpgradeQuiet(t *testing.T) {
	db := unroutedAlertTestDB(t, "")
	if err := model.CreateProject(db, "prod-1", "Test Prod", "", "guild-1", "", "en"); err != nil {
		t.Fatal(err)
	}
	sent, conf := unroutedAlertHarness(t, db)
	existing := []forum.UnroutedTaskType{
		{ProductionID: "prod-1", ProductionName: "Test Prod", TaskTypeID: "tt-anim", TaskTypeName: "Animation"},
		{ProductionID: "prod-1", ProductionName: "Test Prod", TaskTypeID: "tt-sim", TaskTypeName: "Simulation"},
		{ProductionID: "prod-1", ProductionName: "Test Prod", TaskTypeID: "tt-edit", TaskTypeName: "Editing"},
	}

	if got := notifyUnroutedTaskTypes(*conf, db, existing, true); got != 0 {
		t.Fatalf("baseline poll sent %d notices, want 0", got)
	}
	if len(*sent) != 0 {
		t.Fatalf("baseline poll sent %d messages, want none", len(*sent))
	}
	for _, sighting := range existing {
		if value := model.GetSetting(db, model.UnroutedTaskTypeAlertKey(sighting.ProductionID, sighting.TaskTypeID)); strings.TrimSpace(value) == "" {
			t.Fatalf("%s was not baselined", sighting.TaskTypeName)
		}
	}
	if !model.UnroutedTaskTypeBaselineRecorded(db) {
		t.Fatal("the baseline poll did not record that it ran")
	}

	// A restart (fresh in-memory state) must not baseline again: the voices the
	// baseline covered stay quiet, while a type that appeared afterwards is
	// reported.
	setup.Stats = &setup.RuntimeStats{}
	if got := notifyUnroutedTaskTypes(*conf, db, existing, true); got != 0 {
		t.Fatalf("a restarted poll reported the baselined Task Types again: %d notices", got)
	}
	appeared := forum.UnroutedTaskType{ProductionID: "prod-1", ProductionName: "Test Prod", TaskTypeID: "tt-new", TaskTypeName: "New Type"}
	if got := notifyUnroutedTaskTypes(*conf, db, append(existing, appeared), true); got != 1 {
		t.Fatalf("a restarted poll sent %d notices, want only the new Task Type", got)
	}
	if len(*sent) != 1 || !strings.Contains((*sent)[0], "New Type") {
		t.Fatalf("sent = %#v, want one notice about the new Task Type", *sent)
	}
}

// A poll that could not see every Production records no baseline: the Task
// Types of the Production it could not fetch are missing from it, so they would
// be reported as new — all at once — on the first poll that does see them.
func TestUnroutedTaskTypeBaselineWaitsForAPollThatSawEveryProduction(t *testing.T) {
	db := unroutedAlertTestDB(t, "")
	if err := model.CreateProject(db, "prod-1", "Test Prod", "", "guild-1", "", "en"); err != nil {
		t.Fatal(err)
	}
	if err := model.SaveProductionForumSettings(db, unroutedAlertSettings()); err != nil {
		t.Fatalf("save settings: %v", err)
	}
	sent, conf := unroutedAlertHarness(t, db)
	var logs bytes.Buffer
	previousLogOutput := gookitslog.Std().Output
	gookitslog.Std().Output = &logs
	t.Cleanup(func() { gookitslog.Std().Output = previousLogOutput })

	oldFailed := lastPollFailedProjects
	t.Cleanup(func() { lastPollFailedProjects = oldFailed })
	lastPollFailedProjects = map[string]struct{}{"prod-1": {}}
	if forumPollObservedEveryProduction(db) {
		t.Fatal("a poll whose forum Production failed to fetch reported every Production as seen")
	}

	seenInPartialPoll := forum.UnroutedTaskType{ProductionID: "prod-1", ProductionName: "Test Prod", TaskTypeID: "tt-anim", TaskTypeName: "Animation"}
	if got := notifyUnroutedTaskTypes(*conf, db, []forum.UnroutedTaskType{seenInPartialPoll}, forumPollObservedEveryProduction(db)); got != 0 {
		t.Fatalf("a partial poll sent %d notices, want 0", got)
	}
	if model.UnroutedTaskTypeBaselineRecorded(db) {
		t.Fatal("a partial poll recorded the baseline")
	}
	if value := model.GetSetting(db, model.UnroutedTaskTypeAlertKey("prod-1", "tt-anim")); value != "" {
		t.Fatalf("a partial poll baselined tt-anim with %q, so the type it could not see stays news", value)
	}
	if !strings.Contains(logs.String(), "forum_unrouted_baseline_deferred") {
		t.Fatalf("the deferred baseline was not logged:\n%s", logs.String())
	}

	// The next poll sees every Production: the baseline is recorded then, and
	// the Task Type of the Production that was missing joins it quietly.
	lastPollFailedProjects = map[string]struct{}{}
	hidden := forum.UnroutedTaskType{ProductionID: "prod-1", ProductionName: "Test Prod", TaskTypeID: "tt-comp-hide", TaskTypeName: "Compositing"}
	if got := notifyUnroutedTaskTypes(*conf, db, []forum.UnroutedTaskType{seenInPartialPoll, hidden}, forumPollObservedEveryProduction(db)); got != 0 {
		t.Fatalf("the complete baseline poll sent %d notices, want 0", got)
	}
	if !model.UnroutedTaskTypeBaselineRecorded(db) {
		t.Fatal("the poll that saw every Production did not record the baseline")
	}
	for _, sighting := range []forum.UnroutedTaskType{seenInPartialPoll, hidden} {
		if value := model.GetSetting(db, model.UnroutedTaskTypeAlertKey(sighting.ProductionID, sighting.TaskTypeID)); strings.TrimSpace(value) == "" {
			t.Fatalf("%s was not baselined by the complete poll", sighting.TaskTypeName)
		}
	}
	if len(*sent) != 0 {
		t.Fatalf("the baseline sent %d notices, want none", len(*sent))
	}
}

// A Production without forum settings is not part of the forum path, so its
// fetch failure does not hold the baseline back for ever.
func TestUnroutedTaskTypeBaselineIgnoresProductionsOutsideTheForumPath(t *testing.T) {
	db := unroutedAlertTestDB(t, "")
	if err := model.CreateProject(db, "prod-1", "Test Prod", "", "guild-1", "", "en"); err != nil {
		t.Fatal(err)
	}
	if err := model.SaveProductionForumSettings(db, unroutedAlertSettings()); err != nil {
		t.Fatalf("save settings: %v", err)
	}
	oldFailed := lastPollFailedProjects
	t.Cleanup(func() { lastPollFailedProjects = oldFailed })
	lastPollFailedProjects = map[string]struct{}{"prod-without-forum": {}}
	if !forumPollObservedEveryProduction(db) {
		t.Fatal("a failed Production without forum settings held the baseline back")
	}
}

// Only what was already in use at the upgrade stays quiet: a Task Type that
// starts carrying real tasks afterwards is news.
func TestUnroutedTaskTypeBaselineStillReportsNewTypes(t *testing.T) {
	db := unroutedAlertTestDB(t, "")
	if err := model.CreateProject(db, "prod-1", "Test Prod", "", "guild-1", "", "en"); err != nil {
		t.Fatal(err)
	}
	sent, conf := unroutedAlertHarness(t, db)
	anim := forum.UnroutedTaskType{ProductionID: "prod-1", ProductionName: "Test Prod", TaskTypeID: "tt-anim", TaskTypeName: "Animation"}
	if got := notifyUnroutedTaskTypes(*conf, db, []forum.UnroutedTaskType{anim}, true); got != 0 {
		t.Fatalf("baseline poll sent %d notices, want 0", got)
	}

	// Animation was in use before the upgrade; Editing started afterwards.
	started := forum.UnroutedTaskType{ProductionID: "prod-1", ProductionName: "Test Prod", TaskTypeID: "tt-edit", TaskTypeName: "Editing"}
	if got := notifyUnroutedTaskTypes(*conf, db, []forum.UnroutedTaskType{anim, started}, true); got != 1 {
		t.Fatalf("poll sent %d notices, want only the newly used Task Type", got)
	}
	if len(*sent) != 1 || !strings.Contains((*sent)[0], "Editing") {
		t.Fatalf("sent = %#v, want one notice about Editing", *sent)
	}
}

// One poll sends at most forumUnroutedAlertsPerPoll notices and the rest wait
// for the following polls instead of going out in one burst.
func TestUnroutedTaskTypeAlertsAreCappedPerPoll(t *testing.T) {
	db := unroutedAlertTestDB(t, "")
	if err := model.CreateProject(db, "prod-1", "Test Prod", "", "guild-1", "", "en"); err != nil {
		t.Fatal(err)
	}
	sent, conf := unroutedAlertHarness(t, db)
	if err := recordUnroutedTaskTypeBaseline(db, nil); err != nil {
		t.Fatalf("record baseline: %v", err)
	}
	sightings := []forum.UnroutedTaskType{
		{ProductionID: "prod-1", ProductionName: "Test Prod", TaskTypeID: "tt-1", TaskTypeName: "One"},
		{ProductionID: "prod-1", ProductionName: "Test Prod", TaskTypeID: "tt-2", TaskTypeName: "Two"},
		{ProductionID: "prod-1", ProductionName: "Test Prod", TaskTypeID: "tt-3", TaskTypeName: "Three"},
		{ProductionID: "prod-1", ProductionName: "Test Prod", TaskTypeID: "tt-4", TaskTypeName: "Four"},
		{ProductionID: "prod-1", ProductionName: "Test Prod", TaskTypeID: "tt-5", TaskTypeName: "Five"},
	}

	if got := notifyUnroutedTaskTypes(*conf, db, sightings, true); got != forumUnroutedAlertsPerPoll {
		t.Fatalf("first poll sent %d notices, want the %d-per-poll cap", got, forumUnroutedAlertsPerPoll)
	}
	if len(*sent) != forumUnroutedAlertsPerPoll {
		t.Fatalf("first poll sent %d messages, want %d", len(*sent), forumUnroutedAlertsPerPoll)
	}
	if got := notifyUnroutedTaskTypes(*conf, db, sightings, true); got != len(sightings)-forumUnroutedAlertsPerPoll {
		t.Fatalf("second poll sent %d notices, want the remaining %d", got, len(sightings)-forumUnroutedAlertsPerPoll)
	}
	if len(*sent) != len(sightings) {
		t.Fatalf("sent %d notices over two polls, want %d", len(*sent), len(sightings))
	}
	if got := notifyUnroutedTaskTypes(*conf, db, sightings, true); got != 0 {
		t.Fatalf("a third poll sent %d notices, want none", got)
	}
}

// A baseline that cannot be recorded stays silent instead of firing every
// notice, and runs as soon as the write works again.
func TestUnroutedTaskTypeBaselineRetriesWhenTheMarkerCannotBeWritten(t *testing.T) {
	db := unroutedAlertTestDB(t, "")
	if err := model.CreateProject(db, "prod-1", "Test Prod", "", "guild-1", "", "en"); err != nil {
		t.Fatal(err)
	}
	sent, conf := unroutedAlertHarness(t, db)
	sightings := []forum.UnroutedTaskType{
		{ProductionID: "prod-1", ProductionName: "Test Prod", TaskTypeID: "tt-anim", TaskTypeName: "Animation"},
		{ProductionID: "prod-1", ProductionName: "Test Prod", TaskTypeID: "tt-sim", TaskTypeName: "Simulation"},
	}
	var logs bytes.Buffer
	previousLogOutput := gookitslog.Std().Output
	gookitslog.Std().Output = &logs
	t.Cleanup(func() { gookitslog.Std().Output = previousLogOutput })

	unfreeze := freezeSettingsWrites(t, db)
	if got := notifyUnroutedTaskTypes(*conf, db, sightings, true); got != 0 {
		t.Fatalf("an unrecordable baseline sent %d notices, want 0", got)
	}
	if len(*sent) != 0 {
		t.Fatalf("an unrecordable baseline sent %d messages, want none", len(*sent))
	}
	if !strings.Contains(logs.String(), "forum_unrouted_baseline_failed") {
		t.Fatalf("the failed baseline was not logged:\n%s", logs.String())
	}

	unfreeze()
	if got := notifyUnroutedTaskTypes(*conf, db, sightings, true); got != 0 {
		t.Fatalf("the retried baseline sent %d notices, want 0", got)
	}
	if !model.UnroutedTaskTypeBaselineRecorded(db) {
		t.Fatal("the retried baseline did not record that it ran")
	}
	for _, sighting := range sightings {
		if value := model.GetSetting(db, model.UnroutedTaskTypeAlertKey(sighting.ProductionID, sighting.TaskTypeID)); strings.TrimSpace(value) == "" {
			t.Fatalf("%s was not baselined by the retry", sighting.TaskTypeName)
		}
	}
	appeared := forum.UnroutedTaskType{ProductionID: "prod-1", ProductionName: "Test Prod", TaskTypeID: "tt-edit", TaskTypeName: "Editing"}
	if got := notifyUnroutedTaskTypes(*conf, db, append(sightings, appeared), true); got != 1 {
		t.Fatalf("poll after the baseline sent %d notices, want only the new Task Type", got)
	}
}

// A delivered notice whose marker cannot be stored is logged and keeps the
// retry budget, so a permanently failing write cannot re-send it for ever.
func TestUnroutedTaskTypeAlertMarkerWriteFailureIsBounded(t *testing.T) {
	db := unroutedAlertTestDB(t, "")
	if err := model.CreateProject(db, "prod-1", "Test Prod", "", "guild-1", "", "en"); err != nil {
		t.Fatal(err)
	}
	sent, conf := unroutedAlertHarness(t, db)
	sighting := forum.UnroutedTaskType{ProductionID: "prod-1", ProductionName: "Test Prod", TaskTypeID: "tt-anim", TaskTypeName: "Animation"}
	key := model.UnroutedTaskTypeAlertKey("prod-1", "tt-anim")
	var logs bytes.Buffer
	previousLogOutput := gookitslog.Std().Output
	gookitslog.Std().Output = &logs
	t.Cleanup(func() { gookitslog.Std().Output = previousLogOutput })

	freezeSettingsWrites(t, db)
	if delivered := notifyUnroutedTaskType(*conf, db, sighting); !delivered {
		t.Fatal("the notice was not delivered")
	}
	if len(*sent) != 1 {
		t.Fatalf("sent %d notices, want 1", len(*sent))
	}
	if !strings.Contains(logs.String(), "forum_unrouted_task_type_marker_failed") {
		t.Fatalf("the failed marker write was not logged:\n%s", logs.String())
	}
	for i := 0; i < setup.MaxOpsAlertRetries+5; i++ {
		notifyUnroutedTaskType(*conf, db, sighting)
	}
	if key := model.GetSetting(db, key); key != "" {
		t.Fatalf("marker = %q, want it unset", key)
	}
	if len(*sent) != setup.MaxOpsAlertRetries {
		t.Fatalf("sent %d notices, want the %d-attempt ceiling instead of one per poll", len(*sent), setup.MaxOpsAlertRetries)
	}
}
