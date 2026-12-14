package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"app/locales"
	"app/src/api/discord"
	"app/src/model"
	"app/src/setup"
	"app/src/utils/config"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// forumDigestDB seeds one forum Production ("p1") whose reviewer is a user
// target, with the forum ledger tables and the tables the digest touches.
func forumDigestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Project{}, &model.Setting{}, &model.UserMap{}, &model.AuditLog{}, &model.ProjectReviewerTarget{}, &model.ProductionNotificationWriteLock{}, &model.NotificationDeliveryEvent{}, &model.ManagedChannelDeletion{}, &model.ProductionForumConfig{}, &model.ProductionForumRoute{}, &model.ProductionForumStatusRole{}, &model.ProductionForumTag{}, &model.StudioStatusPolicy{}, &model.ForumBaseline{}, &model.ForumTask{}, &model.ForumTransition{}, &model.ForumOutbox{}, &model.ForumFlapState{}, &model.ForumDMChannel{}); err != nil {
		t.Fatal(err)
	}
	if err := model.CreateProject(db, "p1", "Production", "", "guild-1", "category-1", "ja"); err != nil {
		t.Fatal(err)
	}
	settings := model.ProductionForumSettings{
		Config: model.ProductionForumConfig{ProductionID: "p1", GuildID: "guild-1"},
		Routes: []model.ProductionForumRoute{{ProductionID: "p1", TaskTypeID: "tt-comp", TaskTypeName: "Compositing", ForumChannelID: "forum-1", ForumChannelName: "Compositing"}},
		StatusRoles: []model.ProductionForumStatusRole{
			{ProductionID: "p1", StatusID: "s-wfa", StatusName: "WFA", Role: model.ForumRoleWFA},
			{ProductionID: "p1", StatusID: "s-retake", StatusName: "Retake", Role: model.ForumRoleRetake},
			{ProductionID: "p1", StatusID: "s-done", StatusName: "Done", Role: model.ForumRoleDone},
		},
		Tags: []model.ProductionForumTag{
			{ProductionID: "p1", ForumChannelID: "forum-1", Role: model.ForumRoleWFA, TagID: "tag-wfa"},
			{ProductionID: "p1", ForumChannelID: "forum-1", Role: model.ForumRoleRetake, TagID: "tag-retake"},
			{ProductionID: "p1", ForumChannelID: "forum-1", Role: model.ForumRoleDone, TagID: "tag-done"},
		},
	}
	if err := model.SaveProductionForumSettings(db, settings); err != nil {
		t.Fatal(err)
	}
	for _, p := range []struct{ id, name, nature string }{
		{"s-wfa", "WFA", model.StatusNatureReview},
		{"s-retake", "Retake", model.StatusNatureRetake},
		{"s-done", "Done", model.StatusNatureDone},
	} {
		if err := model.SetStudioStatusPolicyNature(db, p.id, p.name, p.nature); err != nil {
			t.Fatal(err)
		}
	}
	project := model.ListProjects(db)[0]
	if err := model.UpsertProjectReviewerTarget(db, project.ID, "tt-comp", "Compositing", model.ReviewerTargetUser, "111111111111111111"); err != nil {
		t.Fatal(err)
	}
	return db
}

func closeForumDigestDB(t *testing.T, db *gorm.DB) {
	t.Helper()
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	if err := sqlDB.Close(); err != nil {
		t.Fatal(err)
	}
}

// digestTestConfig returns the minimal config the digest send path needs.
func digestTestConfig() config.Config {
	var conf config.Config
	return conf
}

// dmFixture serves the Discord Bot API for digest DMs and counts sends per
// recipient. Recipients in failingIDs get a 403 on the DM open; opens counts
// every DM-open attempt so a retried recipient is visible even when it fails.
type dmFixture struct {
	server     *httptest.Server
	sends      map[string]*atomic.Int64
	opens      map[string]*atomic.Int64
	failingIDs map[string]bool
	mu         atomic.Int64
	lastMu     sync.Mutex
	last       discord.Payload
	lastSeen   bool
}

func newDMFixture(t *testing.T, failingIDs ...string) *dmFixture {
	t.Helper()
	fixture := &dmFixture{sends: map[string]*atomic.Int64{}, opens: map[string]*atomic.Int64{}, failingIDs: map[string]bool{}}
	for _, id := range failingIDs {
		fixture.failingIDs[id] = true
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v10/users/@me/channels", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			RecipientID string `json:"recipient_id"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if fixture.opens[body.RecipientID] == nil {
			fixture.opens[body.RecipientID] = &atomic.Int64{}
		}
		fixture.opens[body.RecipientID].Add(1)
		if fixture.failingIDs[body.RecipientID] {
			http.Error(w, `{"message":"DMs closed"}`, http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		// json.Marshal keeps user input out of hand-built JSON (CodeQL reflected-xss).
		payload, _ := json.Marshal(map[string]string{"id": "dm-channel-" + body.RecipientID})
		_, _ = w.Write(payload)
	})
	mux.HandleFunc("POST /api/v10/channels/", func(w http.ResponseWriter, r *http.Request) {
		fixture.mu.Add(1)
		var sent discord.Payload
		_ = json.NewDecoder(r.Body).Decode(&sent)
		fixture.lastMu.Lock()
		fixture.last, fixture.lastSeen = sent, true
		fixture.lastMu.Unlock()
		recipient := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/v10/channels/dm-channel-"), "/messages")
		if fixture.sends[recipient] == nil {
			fixture.sends[recipient] = &atomic.Int64{}
		}
		fixture.sends[recipient].Add(1)
		w.Header().Set("Content-Type", "application/json")
		payload, _ := json.Marshal(map[string]string{"id": "dm-message-" + recipient, "channel_id": "dm-channel-" + recipient})
		_, _ = w.Write(payload)
	})
	fixture.server = httptest.NewServer(mux)
	t.Cleanup(fixture.server.Close)

	oldAPI := discord.SetDiscordBotAPIBase(fixture.server.URL + "/api/v10")
	oldToken := os.Getenv("DISCORD_BOT_TOKEN")
	os.Setenv("DISCORD_BOT_TOKEN", "test-token")
	discord.ResetDMChannelCache()
	t.Cleanup(func() {
		discord.SetDiscordBotAPIBase(oldAPI)
		os.Setenv("DISCORD_BOT_TOKEN", oldToken)
		discord.ResetDMChannelCache()
	})
	return fixture
}

// body holds the last payload the fixture received.
func (f *dmFixture) body() (discord.Payload, bool) {
	f.lastMu.Lock()
	defer f.lastMu.Unlock()
	return f.last, f.lastSeen
}

func (f *dmFixture) sendsFor(recipient string) int64 {
	if counter := f.sends[recipient]; counter != nil {
		return counter.Load()
	}
	return 0
}

func (f *dmFixture) opensFor(recipient string) int64 {
	if counter := f.opens[recipient]; counter != nil {
		return counter.Load()
	}
	return 0
}

func seedForumDigestTask(t *testing.T, db *gorm.DB, taskID, statusID string, since time.Time, assignees ...string) {
	t.Helper()
	threadID := "thread-" + taskID
	row := model.ForumTask{
		TaskID:      taskID,
		ProjectID:   "p1",
		TaskTypeID:  "tt-comp",
		EntityKind:  model.ForumEntityKindShot,
		Title:       "Compositing sq010 " + taskID,
		StatusID:    statusID,
		StatusSince: since,
		ForumID:     "forum-1",
		ThreadID:    &threadID,
	}
	if len(assignees) > 0 {
		encoded, err := json.Marshal(model.NormalizeForumAssigneeIDs(assignees))
		if err != nil {
			t.Fatal(err)
		}
		row.AssigneeIDs = string(encoded)
	}
	if err := db.Create(&row).Error; err != nil {
		t.Fatal(err)
	}
}

// TestForumDigestGroupsByPerson covers the selection rules: WFA goes to the
// reviewer, RETAKE to the assignee, items opened today are left for tomorrow,
// and tasks without a post never appear.
func TestForumDigestGroupsByPerson(t *testing.T) {
	db := forumDigestDB(t)
	defer closeForumDigestDB(t, db)

	now := time.Date(2026, 11, 16, 9, 0, 0, 0, jst)
	yesterday := now.AddDate(0, 0, -1)
	project := model.ListProjects(db)[0]
	settings, ok, err := model.LoadProductionForumSettings(db, "p1")
	if err != nil || !ok {
		t.Fatalf("settings: ok=%v err=%v", ok, err)
	}
	seedForumDigestTask(t, db, "task-wfa", "s-wfa", yesterday)
	seedForumDigestTask(t, db, "task-retake", "s-retake", yesterday, "kitsu-person-1")
	seedForumDigestTask(t, db, "task-today", "s-wfa", now.Add(-time.Hour))
	// A WIP task with a post is not a digest item.
	db.Model(&model.ForumTask{}).Where("task_id = ?", "task-today").Update("status_id", "s-wfa")
	if err := db.Create(&model.ForumTask{TaskID: "task-nopost", ProjectID: "p1", TaskTypeID: "tt-comp", StatusID: "s-wfa", StatusSince: yesterday}).Error; err != nil {
		t.Fatal(err)
	}

	oldResolver := discord.UserMapResolver
	discord.UserMapResolver = func(projectID, kitsuPersonID, kitsuName, kitsuEmail string) string {
		if kitsuPersonID == "kitsu-person-1" {
			return "222222222222222222"
		}
		return ""
	}
	t.Cleanup(func() { discord.UserMapResolver = oldResolver })

	recipients, err := forumDigestRecipients(db, project, settings, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(recipients) != 2 {
		t.Fatalf("recipients = %#v", recipients)
	}
	if recipients[0].DiscordID != "111111111111111111" || len(recipients[0].Waiting) != 1 || recipients[0].Waiting[0].TaskID != "task-wfa" {
		t.Fatalf("reviewer digest = %#v", recipients[0])
	}
	if len(recipients[0].Retakes) != 0 {
		t.Fatalf("reviewer should not get retakes: %#v", recipients[0].Retakes)
	}
	if recipients[1].DiscordID != "222222222222222222" || len(recipients[1].Retakes) != 1 || recipients[1].Retakes[0].TaskID != "task-retake" {
		t.Fatalf("assignee digest = %#v", recipients[1])
	}
}

// TestForumDigestSendsOncePerDayAndDropsAfterCatchup checks the marker
// behaviour: a successful DM is not repeated, a failure before 12:00 is left
// for the next poll, and a failure after 12:00 is dropped.
func TestForumDigestSendsOncePerDayAndDropsAfterCatchup(t *testing.T) {
	db := forumDigestDB(t)
	defer closeForumDigestDB(t, db)
	seedForumDigestTask(t, db, "task-wfa", "s-wfa", time.Date(2026, 11, 15, 9, 0, 0, 0, jst))

	fixture := newDMFixture(t)
	morning := time.Date(2026, 11, 16, 9, 0, 0, 0, jst)
	today := morning.Format("2006-01-02")

	sent, err := sendForumMorningDigests(digestTestConfig(), db, morning, today)
	if err != nil || sent != 1 {
		t.Fatalf("sent=%d err=%v", sent, err)
	}
	if fixture.sendsFor("111111111111111111") != 1 {
		t.Fatalf("sends = %d", fixture.sendsFor("111111111111111111"))
	}
	if model.GetSetting(db, forumDigestLastSentDateSettingKey+"p1.111111111111111111") != today {
		t.Fatal("marker not set after a successful send")
	}
	if sent, _ := sendForumMorningDigests(digestTestConfig(), db, morning.Add(time.Hour), today); sent != 0 {
		t.Fatalf("digest repeated: sent=%d", sent)
	}

	// A new day with a failing DM: before the deadline the marker stays unset.
	nextDay := morning.AddDate(0, 0, 1)
	nextToday := nextDay.Format("2006-01-02")
	fixture.failingIDs["111111111111111111"] = true
	discord.ResetDMChannelCache()
	if _, err := sendForumMorningDigests(digestTestConfig(), db, nextDay, nextToday); err == nil {
		t.Fatal("expected a send error before the catch-up deadline")
	}
	if model.GetSetting(db, forumDigestLastSentDateSettingKey+"p1.111111111111111111") == nextToday {
		t.Fatal("marker set despite a failed send before 12:00")
	}

	// After 12:00 the day is done without sending so it does not retry all
	// day. The per-recipient marker stays unset; the project marker ends it,
	// and the unsent recipient count is recorded under digest.undelivered.
	afternoon := nextDay.Add(3 * time.Hour)
	if _, err := sendForumMorningDigests(digestTestConfig(), db, afternoon, nextToday); err != nil {
		t.Fatalf("unexpected error after catch-up: %v", err)
	}
	if model.GetSetting(db, forumDigestDoneSettingKey+"p1") != nextToday {
		t.Fatal("project done marker not set after the catch-up deadline")
	}
	undelivered := setup.LoadTodayDigestUndelivered(db, nextToday)
	if len(undelivered) != 1 || undelivered[0].ProductionID != "p1" || undelivered[0].UnsentCount != 1 {
		t.Fatalf("expected 1 undelivered digest record for p1, got %+v", undelivered)
	}
}

// A destination that always refuses DMs is retried a fixed number of times,
// not on every poll until 12:00: the old behaviour reopened the DM and rebuilt
// every recipient on each poll of the morning. A new day restores the budget.
func TestForumDigestStopsRetryingAfterFailures(t *testing.T) {
	db := forumDigestDB(t)
	defer closeForumDigestDB(t, db)
	seedForumDigestTask(t, db, "task-wfa", "s-wfa", time.Date(2026, 11, 15, 9, 0, 0, 0, jst))

	fixture := newDMFixture(t)
	const recipient = "111111111111111111"
	fixture.failingIDs[recipient] = true
	discord.ResetDMChannelCache()

	morning := time.Date(2026, 11, 16, 9, 0, 0, 0, jst)
	today := morning.Format("2006-01-02")

	for attempt := 1; attempt <= forumDigestMaxFailures; attempt++ {
		if _, err := sendForumDigestsForTest(db, morning.Add(time.Duration(attempt)*time.Minute), today); err == nil {
			t.Fatalf("attempt %d: expected a send error", attempt)
		}
		if got := fixture.opensFor(recipient); got != int64(attempt) {
			t.Fatalf("DM opens after attempt %d = %d", attempt, got)
		}
	}

	// The budget is spent: the next poll neither reopens the DM nor reports the
	// day as failed, so the Production is marked done for today.
	if sent, err := sendForumDigestsForTest(db, morning.Add(4*time.Minute), today); err != nil || sent != 0 {
		t.Fatalf("capped poll sent=%d err=%v", sent, err)
	}
	if got := fixture.opensFor(recipient); got != int64(forumDigestMaxFailures) {
		t.Fatalf("DM opens after the cap = %d", got)
	}
	if model.GetSetting(db, forumDigestFailuresSettingKey+"p1."+recipient) != fmt.Sprintf("%s:%d", today, forumDigestMaxFailures) {
		t.Fatal("failure counter not kept for the day")
	}
	if model.GetSetting(db, forumDigestDoneSettingKey+"p1") != today {
		t.Fatal("project not marked done after the cap")
	}

	// A new day starts with a fresh budget.
	nextMorning := morning.AddDate(0, 0, 1)
	nextToday := nextMorning.Format("2006-01-02")
	if _, err := sendForumDigestsForTest(db, nextMorning, nextToday); err == nil {
		t.Fatal("expected a send error on the next day")
	}
	if got := fixture.opensFor(recipient); got != int64(forumDigestMaxFailures+1) {
		t.Fatalf("DM opens on the next day = %d", got)
	}
}

func TestForumDigestCatchupWithZeroRecipientsDoesNotRecordUndelivered(t *testing.T) {
	db := forumDigestDB(t)
	defer closeForumDigestDB(t, db)

	newDMFixture(t)
	afternoon := time.Date(2026, 11, 16, 12, 5, 0, 0, jst)
	today := afternoon.Format("2006-01-02")

	if sent, err := sendForumDigestsForTest(db, afternoon, today); err != nil || sent != 0 {
		t.Fatalf("sent=%d err=%v", sent, err)
	}
	if model.GetSetting(db, forumDigestDoneSettingKey+"p1") != today {
		t.Fatal("done marker not set for empty digest after catch-up")
	}
	if raw := model.GetSetting(db, setup.DigestUndeliveredSettingPrefix+"p1"); raw != "" {
		t.Fatalf("expected no undelivered record when 0 recipients, got %q", raw)
	}
}

// A quiet poll must not write audit rows: the F4 symptom was one morning-digest
// audit row per project per poll (5,400 rows/day) once the day was under way.
func TestForumDigestQuietPollWritesNoAuditRow(t *testing.T) {
	db := forumDigestDB(t)
	defer closeForumDigestDB(t, db)

	newDMFixture(t)
	morning := time.Date(2026, 11, 16, 9, 0, 0, 0, jst)
	today := morning.Format("2006-01-02")

	// No unresolved items: nothing sent, no audit row, day marked done.
	if sent, err := sendForumDigestsForTest(db, morning, today); err != nil || sent != 0 {
		t.Fatalf("sent=%d err=%v", sent, err)
	}
	var audits []model.AuditLog
	if err := db.Where("task_id = ?", "morning-digest").Find(&audits).Error; err != nil {
		t.Fatalf("load audit: %v", err)
	}
	if len(audits) != 0 {
		t.Fatalf("audit rows = %d, want 0 without sends", len(audits))
	}
	if model.GetSetting(db, forumDigestDoneSettingKey+"p1") != today {
		t.Fatal("done marker not set for an empty digest")
	}

	// With items, the first poll sends and audits once; the second poll is a
	// done-marker skip and must not audit again.
	seedForumDigestTask(t, db, "task-wfa", "s-wfa", morning.AddDate(0, 0, -1))
	db.Delete(&model.Setting{}, "key = ?", forumDigestDoneSettingKey+"p1")
	if sent, err := sendForumDigestsForTest(db, morning, today); err != nil || sent != 1 {
		t.Fatalf("sent=%d err=%v", sent, err)
	}
	if sent, err := sendForumDigestsForTest(db, morning.Add(time.Minute), today); err != nil || sent != 0 {
		t.Fatalf("repeat sent=%d err=%v", sent, err)
	}
	audits = nil
	if err := db.Where("task_id = ?", "morning-digest").Find(&audits).Error; err != nil {
		t.Fatalf("load audit: %v", err)
	}
	if len(audits) != 1 {
		t.Fatalf("audit rows = %d, want exactly 1 for the day", len(audits))
	}
}

// sendForumDigestsForTest wraps sendForumMorningDigests with the test config.
func sendForumDigestsForTest(db *gorm.DB, now time.Time, today string) (int, error) {
	return sendForumMorningDigests(digestTestConfig(), db, now, today)
}

// Digest items must name the task (the forum thread's title) and link it in
// Kitsu; titles cut by runes, never bytes, so Japanese keeps whole
// characters; the 10-item section cap and link-less unknown entity kinds
// behave as designed; the handoff section keeps its task link.
func TestForumDigestItemsNameTheTaskAndLinkKitsu(t *testing.T) {
	long := strings.Repeat("あ", digestTitleMaxRunes+4) // rune cut, no byte cut
	recipient := forumDigestRecipient{
		Waiting: []forumDigestItem{
			{TaskID: "task-wfa", EntityKind: model.ForumEntityKindShot, Title: "コンポジット sq010 ショット002"},
			{TaskID: "task-long", EntityKind: model.ForumEntityKindShot, Title: long},
		},
		Retakes: []forumDigestItem{
			{TaskID: "task-retake", EntityKind: model.ForumEntityKindAsset, Title: "Compositing sq010 sh002"},
			{TaskID: "task-seq", EntityKind: "sequence", Title: "シークエンス工程"},
		},
		Handoffs: []model.HandoffEvent{{
			EntityName: "sq010_sh001", ProductName: "camera", SourceAuthorName: "田中",
			SourceTaskTypeName: "Animation", ProductionID: "p1",
			EntityKind: model.ForumEntityKindShot, NotifyTaskID: "task-recv",
		}},
	}
	card := renderForumDigestCard("Muse", "p1", recipient, "https://kitsu.example.org", "ja")
	text := card.Description
	if !utf8.ValidString(text) {
		t.Fatal("description holds broken UTF-8")
	}
	for _, want := range []string{
		"・チェック待ち (WFA): 2件", "・差し戻し (RETAKE): 2件", "・素材の受け渡し: 1件",
		"[コンポジット sq010 ショット002](https://kitsu.example.org/productions/p1/shots/tasks/task-wfa)",
		"[Compositing sq010 sh002](https://kitsu.example.org/productions/p1/assets/tasks/task-retake)",
		"https://kitsu.example.org/productions/p1/shots/tasks/task-recv",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q in %q", want, text)
		}
	}
	// Unknown entity kinds fail closed: the title stays readable, no link.
	if !strings.Contains(text, "シークエンス工程") || strings.Contains(text, "tasks/task-seq") {
		t.Fatalf("sequence item: %q", text)
	}
	// The long Japanese title was cut by runes, not bytes: the first runes
	// plus the marker survive and nothing reads garbage.
	if want := string([]rune(long)[:digestTitleMaxRunes-1]) + "…"; !strings.Contains(text, want) {
		t.Fatalf("rune-truncated title missing: %q", text)
	}
	if strings.Contains(text, long) {
		t.Fatal("long title was not truncated")
	}

	// The section cap holds: 12 waiting items render a 12件 count with
	// exactly 10 links.
	var many []forumDigestItem
	for i := 0; i < 12; i++ {
		many = append(many, forumDigestItem{TaskID: fmt.Sprintf("task-%02d", i), EntityKind: model.ForumEntityKindShot, Title: fmt.Sprintf("タスク%02d", i)})
	}
	capped := renderForumDigestCard("Muse", "p1", forumDigestRecipient{Waiting: many}, "https://kitsu.example.org", "ja")
	if !strings.Contains(capped.Description, "・チェック待ち (WFA): 12件") {
		t.Fatalf("count line: %q", capped.Description)
	}
	if links := strings.Count(capped.Description, "](https://kitsu.example.org/productions/"); links != 10 {
		t.Fatalf("links = %d, want 10", links)
	}
}

func TestRunMorningDigestIfDueGating(t *testing.T) {
	db := forumDigestDB(t)
	defer closeForumDigestDB(t, db)
	seedForumDigestTask(t, db, "task-wfa", "s-wfa", time.Date(2026, 11, 15, 9, 0, 0, 0, jst))

	fixture := newDMFixture(t)
	day1 := time.Date(2026, 11, 16, 9, 0, 0, 0, jst)

	// Explicitly off: digest must not run and no marker is written.
	if err := model.SetSettingWithError(db, setup.AppMorningDigestEnabledSettingKey, setup.MorningDigestEnabledOff); err != nil {
		t.Fatal(err)
	}
	runMorningDigestIfDueAt(digestTestConfig(), db, day1)
	if fixture.sendsFor("111111111111111111") != 0 {
		t.Fatalf("expected 0 DMs when morning digest is off, got %d", fixture.sendsFor("111111111111111111"))
	}
	if got := model.GetSetting(db, forumDigestLastSentDateSettingKey+"p1.111111111111111111"); got != "" {
		t.Fatalf("expected no marker when morning digest is off, got %q", got)
	}

	// Unset: digest proceeds as before.
	if err := model.DeleteSettingWithError(db, setup.AppMorningDigestEnabledSettingKey); err != nil {
		t.Fatal(err)
	}
	runMorningDigestIfDueAt(digestTestConfig(), db, day1)
	if fixture.sendsFor("111111111111111111") != 1 {
		t.Fatalf("expected 1 DM when morning digest is unset, got %d", fixture.sendsFor("111111111111111111"))
	}

	// Explicitly on: digest proceeds on the next day.
	day2 := day1.AddDate(0, 0, 1)
	if err := model.SetSettingWithError(db, setup.AppMorningDigestEnabledSettingKey, setup.MorningDigestEnabledOn); err != nil {
		t.Fatal(err)
	}
	runMorningDigestIfDueAt(digestTestConfig(), db, day2)
	if fixture.sendsFor("111111111111111111") != 2 {
		t.Fatalf("expected 2 total DMs when morning digest is on, got %d", fixture.sendsFor("111111111111111111"))
	}

	// Non-off unrecognized value: treated as enabled.
	day3 := day2.AddDate(0, 0, 1)
	if err := model.SetSettingWithError(db, setup.AppMorningDigestEnabledSettingKey, "unexpected"); err != nil {
		t.Fatal(err)
	}
	runMorningDigestIfDueAt(digestTestConfig(), db, day3)
	if fixture.sendsFor("111111111111111111") != 3 {
		t.Fatalf("expected 3 total DMs when morning digest has non-off value, got %d", fixture.sendsFor("111111111111111111"))
	}
}

func TestRenderForumDigestCardUsesNotificationPack(t *testing.T) {
	recipient := forumDigestRecipient{
		Waiting: []forumDigestItem{
			{TaskID: "task-wfa", EntityKind: model.ForumEntityKindShot, Title: "Compositing sq010 sh001"},
		},
		Retakes: []forumDigestItem{
			{TaskID: "task-retake", EntityKind: model.ForumEntityKindShot, Title: "Lighting sq010 sh002"},
		},
		Handoffs: []model.HandoffEvent{{
			EntityName: "sq010_sh001", ProductName: "camera", SourceAuthorName: "Alice",
			SourceTaskTypeName: "Animation", ProductionID: "p1",
			EntityKind: model.ForumEntityKindShot, NotifyTaskID: "task-recv",
		}},
		HandoffsMore: 2,
	}

	jaForbidden := []string{
		"朝のダイジェスト",
		"チェック待ち",
		"差し戻し",
		"素材の受け渡し",
		"他に未返事が",
	}

	for _, lang := range []string{"ko", "fr", "zh-Hans", "zh-Hant", "es"} {
		pack, err := locales.Catalog(lang)
		if err != nil {
			t.Fatalf("%s: %v", lang, err)
		}
		card := renderForumDigestCard("Muse", "p1", recipient, "https://kitsu.example.org", lang)
		wantTitle := fmt.Sprintf(pack["notifications.digest_title"], "Muse")
		if card.Title != wantTitle {
			t.Errorf("%s: title = %q, want %q", lang, card.Title, wantTitle)
		}
		for _, want := range []string{
			fmt.Sprintf(pack["notifications.digest_waiting"], 1),
			fmt.Sprintf(pack["notifications.digest_retakes"], 1),
			fmt.Sprintf(pack["notifications.digest_handoffs"], 1),
			fmt.Sprintf(pack["notifications.digest_more"], 2),
		} {
			if !strings.Contains(card.Description, want) {
				t.Errorf("%s: description missing %q:\n%s", lang, want, card.Description)
			}
		}
		for _, forbidden := range jaForbidden {
			if strings.Contains(card.Title, forbidden) || strings.Contains(card.Description, forbidden) {
				t.Errorf("%s: leaked Japanese string %q in title=%q description=%q", lang, forbidden, card.Title, card.Description)
			}
		}
	}

	// ja and en renders stay byte-identical to their established literals.
	jaCard := renderForumDigestCard("Muse", "p1", recipient, "https://kitsu.example.org", "ja")
	if jaCard.Title != "📋 朝のダイジェスト — Muse" {
		t.Errorf("ja title = %q", jaCard.Title)
	}
	for _, want := range []string{
		"・チェック待ち (WFA): 1件",
		"・差し戻し (RETAKE): 1件",
		"・素材の受け渡し: 1件",
		"他に未返事が 2 件あります",
	} {
		if !strings.Contains(jaCard.Description, want) {
			t.Errorf("ja description missing %q:\n%s", want, jaCard.Description)
		}
	}

	enCard := renderForumDigestCard("Muse", "p1", recipient, "https://kitsu.example.org", "en")
	if enCard.Title != "📋 Morning digest — Muse" {
		t.Errorf("en title = %q", enCard.Title)
	}
	for _, want := range []string{
		"- Awaiting review (WFA): 1",
		"- Retakes (RETAKE): 1",
		"- Asset handoffs: 1",
		"2 more awaiting a reply",
	} {
		if !strings.Contains(enCard.Description, want) {
			t.Errorf("en description missing %q:\n%s", want, enCard.Description)
		}
	}
}

func TestForumDigestZeroItemHeartbeatLog(t *testing.T) {
	// 1. Zero connected productions -> no heartbeat (nothing evaluated).
	dbEmpty := opsAlertTestDB(t)
	if err := dbEmpty.AutoMigrate(&model.ForumTask{}, &model.HandoffEvent{}, &model.AuditLog{}, &model.ProjectReviewerTarget{}); err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	prevLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(prevLogger) })

	morning := time.Date(2026, 12, 9, 9, 5, 0, 0, jst)
	runMorningDigestIfDueAt(digestTestConfig(), dbEmpty, morning)
	out := logs.String()
	if got := strings.Count(out, "Morning digest completed with zero items"); got != 0 {
		t.Fatalf("expected 0 heartbeat lines for empty DB, got %d:\n%s", got, out)
	}

	// 2. One connected production with zero items, driven twice for the same day
	// (second run after done-markers are set) -> heartbeat emitted exactly once.
	logs.Reset()
	dbOne := forumDigestDB(t)
	defer closeForumDigestDB(t, dbOne)
	runMorningDigestIfDueAt(digestTestConfig(), dbOne, morning)
	runMorningDigestIfDueAt(digestTestConfig(), dbOne, morning.Add(5*time.Minute))
	out = logs.String()
	if got := strings.Count(out, "Morning digest completed with zero items"); got != 1 {
		t.Fatalf("expected 1 heartbeat line across two same-day runs, got %d:\n%s", got, out)
	}
	for _, want := range []string{"date_jst=2026-12-09", "projects_considered=1", "items=0"} {
		if !strings.Contains(out, want) {
			t.Fatalf("heartbeat log missing %q:\n%s", want, out)
		}
	}
}

// N4: handoffs already notified today (e.g. 08:50 JST) must not reappear in
// that morning's 09:00 digest; unanswered handoffs from earlier days and
// same-day pending (fallback) handoffs still appear.
func TestForumDigestHandoffsExcludeSameDay(t *testing.T) {
	db := forumDigestDB(t)
	defer closeForumDigestDB(t, db)
	if err := db.AutoMigrate(&model.HandoffEvent{}); err != nil {
		t.Fatalf("migrate handoff_events: %v", err)
	}
	oldResolver := discord.UserMapResolver
	discord.UserMapResolver = func(projectID, kitsuPersonID, kitsuName, kitsuEmail string) string {
		if kitsuPersonID == "kitsu-receiver" {
			return "333333333333333333"
		}
		return ""
	}
	t.Cleanup(func() { discord.UserMapResolver = oldResolver })

	morning := time.Date(2026, 12, 10, 9, 0, 0, 0, jst)
	todayEvent := model.HandoffEvent{
		CommentID:        "h-today",
		EpisodeKey:       "ep-today",
		ProductionID:     "p1",
		SourceTaskID:     "src-1",
		NotifyTaskID:     "dst-1",
		NotifyPersonIDs:  "kitsu-receiver",
		FallbackUsed:     model.HandoffFallbackNone,
		State:            model.HandoffEventNotified,
		DetectedAt:       time.Date(2026, 12, 10, 8, 50, 0, 0, jst).UTC(),
		SourceTaskTypeID: "tt-lay",
	}
	todayPendingFallback := model.HandoffEvent{
		CommentID:        "h-today-pending",
		EpisodeKey:       "ep-today-pending",
		ProductionID:     "p1",
		SourceTaskID:     "src-3",
		NotifyTaskID:     "dst-3",
		NotifyPersonIDs:  "kitsu-receiver",
		FallbackUsed:     model.HandoffFallbackUsers,
		State:            model.HandoffEventPending,
		DetectedAt:       time.Date(2026, 12, 10, 8, 50, 0, 0, jst).UTC(),
		SourceTaskTypeID: "tt-lay",
	}
	yesterdayEvent := model.HandoffEvent{
		CommentID:        "h-yesterday",
		EpisodeKey:       "ep-yesterday",
		ProductionID:     "p1",
		SourceTaskID:     "src-2",
		NotifyTaskID:     "dst-2",
		NotifyPersonIDs:  "kitsu-receiver",
		FallbackUsed:     model.HandoffFallbackNone,
		State:            model.HandoffEventNotified,
		DetectedAt:       time.Date(2026, 12, 9, 18, 0, 0, 0, jst).UTC(),
		SourceTaskTypeID: "tt-lay",
	}
	if err := db.Create(&todayEvent).Error; err != nil {
		t.Fatalf("create today event: %v", err)
	}
	if err := db.Create(&todayPendingFallback).Error; err != nil {
		t.Fatalf("create today pending fallback event: %v", err)
	}
	if err := db.Create(&yesterdayEvent).Error; err != nil {
		t.Fatalf("create yesterday event: %v", err)
	}

	project := model.ListProjects(db)[0]
	recipients := mergeHandoffDigestItems(db, project, nil, morning)
	if len(recipients) != 1 || recipients[0].DiscordID != "333333333333333333" {
		t.Fatalf("recipients = %#v, want 1 recipient (333333333333333333)", recipients)
	}
	if len(recipients[0].Handoffs) != 2 {
		t.Fatalf("handoffs = %#v, want 2 (ep-today-pending and ep-yesterday)", recipients[0].Handoffs)
	}
	gotKeys := map[string]bool{}
	for _, h := range recipients[0].Handoffs {
		gotKeys[h.EpisodeKey] = true
	}
	if gotKeys["ep-today"] || !gotKeys["ep-today-pending"] || !gotKeys["ep-yesterday"] {
		t.Fatalf("handoff episode keys = %#v, want ep-today-pending and ep-yesterday only", gotKeys)
	}
}

func TestRenderForumDigestCardLayout(t *testing.T) {
	recipient := forumDigestRecipient{
		Waiting: []forumDigestItem{
			{TaskID: "w1", EntityKind: model.ForumEntityKindShot, Title: "FX sq01 sh005"},
			{TaskID: "w2", EntityKind: model.ForumEntityKindShot, Title: "Rendering sq01 sh001"},
			{TaskID: "w3", EntityKind: model.ForumEntityKindShot, Title: "Compositing sq01 sh002"},
		},
		Retakes: []forumDigestItem{
			{TaskID: "r1", EntityKind: model.ForumEntityKindShot, Title: "Lighting sq01 sh004"},
			{TaskID: "r2", EntityKind: model.ForumEntityKindAsset, Title: "Rigging charA"},
		},
		Handoffs: []model.HandoffEvent{
			{
				EntityName: "sq01_sh001", ProductName: "camera", SourceAuthorName: "田中",
				SourceTaskTypeName: "Animation", ProductionID: "p1",
				EntityKind: model.ForumEntityKindShot, NotifyTaskID: "h1",
			},
			{
				EntityName: "sq01_sh002", ProductName: "rig", SourceAuthorName: "佐藤",
				SourceTaskTypeName: "Rigging", ProductionID: "p1",
				EntityKind: model.ForumEntityKindShot, NotifyTaskID: "h2",
			},
		},
		HandoffsMore: 2,
	}

	jaCard := renderForumDigestCard("Muse", "p1", recipient, "https://kitsu.example.org", "ja")
	wantJA := strings.Join([]string{
		"・チェック待ち (WFA): 3件",
		"  [FX sq01 sh005](https://kitsu.example.org/productions/p1/shots/tasks/w1)",
		"  [Rendering sq01 sh001](https://kitsu.example.org/productions/p1/shots/tasks/w2)",
		"  [Compositing sq01 sh002](https://kitsu.example.org/productions/p1/shots/tasks/w3)",
		"",
		"・差し戻し (RETAKE): 2件",
		"  [Lighting sq01 sh004](https://kitsu.example.org/productions/p1/shots/tasks/r1)",
		"  [Rigging charA](https://kitsu.example.org/productions/p1/assets/tasks/r2)",
		"",
		"・素材の受け渡し: 2件",
		"  [sq01_sh001: camera ← 田中 の Animation](https://kitsu.example.org/productions/p1/shots/tasks/h1)",
		"  [sq01_sh002: rig ← 佐藤 の Rigging](https://kitsu.example.org/productions/p1/shots/tasks/h2)",
		"  他に未返事が 2 件あります",
	}, "\n")
	if jaCard.Description != wantJA {
		t.Fatalf("ja layout mismatch:\ngot:\n%s\n\nwant:\n%s", jaCard.Description, wantJA)
	}

	enCard := renderForumDigestCard("Muse", "p1", recipient, "https://kitsu.example.org", "en")
	wantEN := strings.Join([]string{
		"- Awaiting review (WFA): 3",
		"  [FX sq01 sh005](https://kitsu.example.org/productions/p1/shots/tasks/w1)",
		"  [Rendering sq01 sh001](https://kitsu.example.org/productions/p1/shots/tasks/w2)",
		"  [Compositing sq01 sh002](https://kitsu.example.org/productions/p1/shots/tasks/w3)",
		"",
		"- Retakes (RETAKE): 2",
		"  [Lighting sq01 sh004](https://kitsu.example.org/productions/p1/shots/tasks/r1)",
		"  [Rigging charA](https://kitsu.example.org/productions/p1/assets/tasks/r2)",
		"",
		"- Asset handoffs: 2",
		"  [sq01_sh001: camera ← from 田中's Animation](https://kitsu.example.org/productions/p1/shots/tasks/h1)",
		"  [sq01_sh002: rig ← from 佐藤's Rigging](https://kitsu.example.org/productions/p1/shots/tasks/h2)",
		"  2 more awaiting a reply",
	}, "\n")
	if enCard.Description != wantEN {
		t.Fatalf("en layout mismatch:\ngot:\n%s\n\nwant:\n%s", enCard.Description, wantEN)
	}

	zeroCard := renderForumDigestCard("Muse", "p1", forumDigestRecipient{}, "https://kitsu.example.org", "ja")
	wantZero := "・チェック待ち (WFA): 0件\n\n・差し戻し (RETAKE): 0件\n\n・素材の受け渡し: 0件"
	if zeroCard.Description != wantZero {
		t.Fatalf("zero layout mismatch:\ngot:\n%q\n\nwant:\n%q", zeroCard.Description, wantZero)
	}
}
