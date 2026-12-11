package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"app/src/api/discord"
	"app/src/api/kitsu"
	"app/src/forum"
	"app/src/model"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// handoffNotifyDB opens an isolated database with the handoff tables and one
// Production whose only admin maps to a Kitsu person.
func handoffNotifyDB(t *testing.T, timing string) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Project{}, &model.Setting{}, &model.UserMap{}, &model.AuditLog{}, &model.ProjectReviewerTarget{}, &model.ProductionForumConfig{}, &model.ProductionForumRoute{}, &model.ProductionForumStatusRole{}, &model.ProductionForumTag{}, &model.ForumBaseline{}, &model.ForumTask{}, &model.ForumTransition{}, &model.ForumOutbox{}, &model.ForumFlapState{}, &model.ProductionHandoffConfig{}, &model.ProductionHandoffProductType{}, &model.ProductionHandoffRoute{}, &model.HandoffEvent{}, &model.StudioTaskRoute{}, &model.ProductionTaskRoute{}); err != nil {
		t.Fatal(err)
	}
	if err := model.CreateProject(db, "p1", "Production", "", "guild-1", "category-1", "ja"); err != nil {
		t.Fatal(err)
	}
	// The digest only serves a Production with forum settings.
	if err := model.SaveProductionForumSettings(db, model.ProductionForumSettings{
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
	}); err != nil {
		t.Fatal(err)
	}
	seedHandoffTiming(t, db, timing)
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	return db
}

// handoffTestPoller builds the forum poller the immediate path dispatches
// through, with a stub card renderer.
func handoffTestPoller(db *gorm.DB) forum.Poller {
	return forum.Poller{DB: db, RenderCard: func(kitsu.MessagePayload) (json.RawMessage, error) {
		return json.RawMessage(`{"embeds":[{"description":"card"}]}`), nil
	}}
}

// handoffPayloads is the poll payload set the immediate path dispatches
// with: the receiving task of the test events.
func handoffPayloads() []kitsu.MessagePayload {
	return []kitsu.MessagePayload{handoffReceiverPayload("person-comp")}
}

// handoffReceiverPayload builds the receiving (Compositing) task's payload
// with the given assignee.
func handoffReceiverPayload(personID string) kitsu.MessagePayload {
	payload := kitsu.MessagePayload{}
	payload.Project.Project.ID = "p1"
	payload.Task.Task.ID = "task-comp-1"
	payload.Task.Task.TaskTypeID = "tt-comp"
	payload.Task.Task.EntityID = "shot-1"
	payload.Task.Task.TaskStatusID = "s-wip"
	payload.Entity.Entity.ID = "shot-1"
	payload.Entity.Entity.Name = "sq010_sh001"
	payload.Parent.Entity.Name = "sq010"
	payload.EntityType.EntityType.Name = "Shot"
	payload.TaskType.TaskType.ID = "tt-comp"
	payload.TaskType.TaskType.Name = "Compositing"
	payload.TaskStatus.TaskStatus.ID = "s-wip"
	payload.TaskStatus.TaskStatus.Name = "Work In Progress"
	if personID != "" {
		payload.Assignees = []kitsu.Person{{ID: personID}}
	}
	return payload
}

// seedHandoffForumTask records the receiving task in the forum ledger, with
// a thread when threadID is set.
func seedHandoffForumTask(t *testing.T, db *gorm.DB, threadID string) {
	t.Helper()
	var thread *string
	if threadID != "" {
		thread = &threadID
	}
	now := time.Now()
	row := model.ForumTask{
		TaskID: "task-comp-1", ProjectID: "p1", TaskTypeID: "tt-comp",
		EntityID: "shot-1", EntityKind: model.ForumEntityKindShot,
		Title: "Compositing sq010", StatusID: "s-wip", StatusSince: now,
		ForumID: "forum-1", ThreadID: thread, FirstSeenAt: now, LastSeenAt: now,
	}
	if err := db.Create(&row).Error; err != nil {
		t.Fatal(err)
	}
}

// handoffOutboxRows returns every queued forum row, oldest first.
func handoffOutboxRows(t *testing.T, db *gorm.DB) []model.ForumOutbox {
	t.Helper()
	var rows []model.ForumOutbox
	if err := db.Order("id asc").Find(&rows).Error; err != nil {
		t.Fatal(err)
	}
	return rows
}
func seedHandoffTiming(t *testing.T, db *gorm.DB, timing string) {
	t.Helper()
	settings := model.ProductionHandoffSettings{
		Config:       model.ProductionHandoffConfig{ProductionID: "p1", NotifyTiming: timing, NoAssignee: model.HandoffFallbackAdmin},
		ProductTypes: []model.ProductionHandoffProductType{{ProductionID: "p1", Name: "matchmove"}},
		Routes: []model.ProductionHandoffRoute{{
			ProductionID: "p1", TaskTypeID: "tt-lay", TaskTypeName: "Layout", ProductType: "matchmove",
			Flow: model.HandoffFlowHand, NotifyTaskTypeIDs: "tt-comp", NotifyTaskTypeName: "Compositing",
		}},
	}
	if err := model.SaveProductionHandoffSettings(db, settings); err != nil {
		t.Fatal(err)
	}
}

// handoffEvent builds one pending event; personIDs empty plus fallback "admin"
// is the no-assignee handoff K2 records.
func handoffEvent(t *testing.T, db *gorm.DB, commentID, fallback string, personIDs ...string) model.HandoffEvent {
	t.Helper()
	event := model.HandoffEvent{
		CommentID:          commentID,
		ProductionID:       "p1",
		SourceTaskID:       "task-lay-1",
		SourceTaskTypeID:   "tt-lay",
		SourceTaskTypeName: "Layout",
		SourceAuthorID:     "person-author",
		SourceAuthorName:   "Layout Artist",
		EntityID:           "shot-1",
		EntityKind:         model.ForumEntityKindShot,
		EntityName:         "sq010",
		ProductType:        "matchmove",
		ProductVersion:     "v003",
		ProductName:        "camera",
		NotifyTaskID:       "task-comp-1",
		NotifyTaskTypeID:   "tt-comp",
		NotifyTaskTypeName: "Compositing",
		NotifyPersonIDs:    model.JoinHandoffNotifyIDs(personIDs),
		FallbackUsed:       fallback,
		DetectedAt:         time.Date(2026, 11, 15, 15, 0, 0, 0, jst).UTC(),
	}
	if _, err := model.RecordHandoffEvent(db, event); err != nil {
		t.Fatal(err)
	}
	return event
}

// stubHandoffIdentity maps the test Kitsu persons to Discord users.
func stubHandoffIdentity(t *testing.T, mapping map[string]string) {
	t.Helper()
	old := discord.UserMapResolver
	discord.UserMapResolver = func(projectID, kitsuPersonID, kitsuName, kitsuEmail string) string {
		return mapping[kitsuPersonID]
	}
	t.Cleanup(func() { discord.UserMapResolver = old })
}

func handoffState(t *testing.T, db *gorm.DB, commentID string) string {
	t.Helper()
	event, err := model.FindHandoffEvent(db, commentID)
	if err != nil {
		t.Fatal(err)
	}
	return event.State
}

// A handoff whose receiving task has an assignee is sent immediately and is
// listed again in the morning digest while nobody has answered it.
func TestHandoffAssignedIsSentImmediatelyOnce(t *testing.T) {
	db := handoffNotifyDB(t, model.HandoffTimingMixed)
	fixture := newDMFixture(t)
	stubHandoffIdentity(t, map[string]string{"person-comp": "222222222222222222"})
	handoffEvent(t, db, "comment-1", model.HandoffFallbackNone, "person-comp")
	seedHandoffForumTask(t, db, "thread-1")

	sent, err := sendImmediateHandoffs(db, handoffTestPoller(db), handoffPayloads())
	if err != nil || sent != 1 {
		t.Fatalf("sent=%d err=%v", sent, err)
	}
	if fixture.sendsFor("222222222222222222") != 0 {
		t.Fatalf("immediate handoff must not DM anymore: sends = %d", fixture.sendsFor("222222222222222222"))
	}
	if rows := handoffOutboxRows(t, db); len(rows) != 1 || rows[0].Kind != model.ForumOutboxPostMessage {
		t.Fatalf("outbox = %+v", rows)
	}
	if state := handoffState(t, db, "comment-1"); state != model.HandoffEventNotified {
		t.Fatalf("state = %q", state)
	}
	// The next morning the same unanswered handoff is listed again.
	if _, err := sendForumMorningDigests(digestTestConfig(), db, time.Date(2026, 11, 17, 9, 0, 0, 0, jst), "2026-11-17"); err != nil {
		t.Fatal(err)
	}
	if fixture.sendsFor("222222222222222222") != 1 {
		t.Fatalf("unanswered handoff not repeated: sends = %d", fixture.sendsFor("222222222222222222"))
	}
	if sent, err := sendImmediateHandoffs(db, handoffTestPoller(db), handoffPayloads()); err != nil || sent != 0 {
		t.Fatalf("resent: sent=%d err=%v", sent, err)
	}
}

// The admin fallback is not sent now under the mixed rule; it waits for the
// morning digest and stays listed there while it is unanswered.
func TestHandoffFallbackWaitsForTheMorningDigest(t *testing.T) {
	db := handoffNotifyDB(t, model.HandoffTimingMixed)
	fixture := newDMFixture(t)
	stubHandoffIdentity(t, map[string]string{"person-admin": "111111111111111111"})
	// The fallback destination narrows to the Guild's administrators (2026-11-19
	// owner decision), so the resolver seam feeds the waiting admin directly.
	old := resolveHandoffAdminKitsuPersonIDs
	resolveHandoffAdminKitsuPersonIDs = func(db *gorm.DB, productionID string) []string {
		return []string{"person-admin"}
	}
	t.Cleanup(func() { resolveHandoffAdminKitsuPersonIDs = old })
	if err := db.Create(&model.UserMap{KitsuID: "person-admin", DiscordGuildID: "guild-1", DiscordID: "111111111111111111"}).Error; err != nil {
		t.Fatal(err)
	}
	handoffEvent(t, db, "comment-1", model.HandoffFallbackAdmin)

	if sent, err := sendImmediateHandoffs(db, handoffTestPoller(db), handoffPayloads()); err != nil || sent != 0 {
		t.Fatalf("fallback sent immediately: sent=%d err=%v", sent, err)
	}
	if rows := handoffOutboxRows(t, db); len(rows) != 0 {
		t.Fatalf("fallback queued a forum signal: %+v", rows)
	}
	if sent, err := sendForumMorningDigests(digestTestConfig(), db, time.Date(2026, 11, 16, 9, 0, 0, 0, jst), "2026-11-16"); err != nil || sent != 1 {
		t.Fatalf("digest sent=%d err=%v", sent, err)
	}
	if fixture.sendsFor("111111111111111111") != 1 {
		t.Fatalf("admin digest sends = %d", fixture.sendsFor("111111111111111111"))
	}
	// The next morning lists the same unanswered handoff again.
	if _, err := sendForumMorningDigests(digestTestConfig(), db, time.Date(2026, 11, 17, 9, 0, 0, 0, jst), "2026-11-17"); err != nil {
		t.Fatal(err)
	}
	if fixture.sendsFor("111111111111111111") != 2 {
		t.Fatalf("unanswered handoff not repeated: sends = %d", fixture.sendsFor("111111111111111111"))
	}
	if state := handoffState(t, db, "comment-1"); state != model.HandoffEventPending {
		t.Fatalf("state = %q, want pending until answered", state)
	}
}

// The fallback destination narrows to the Guild's members holding a role with
// the Discord Administrator permission (2026-11-19 owner decision): the
// non-admin linked user falls off, and every linked administrator resolves.
func TestHandoffAdminFallbackReachesOnlyGuildAdministrators(t *testing.T) {
	db := handoffNotifyDB(t, model.HandoffTimingMixed)
	fixture := newDMFixture(t)
	stubHandoffIdentity(t, map[string]string{"person-admin": "111111111111111111"})
	// person-comp stays a linked UserMap member but holds no Administrator role.
	for _, user := range []model.UserMap{
		{KitsuID: "person-admin", DiscordGuildID: "guild-1", DiscordID: "111111111111111111"},
		{KitsuID: "person-comp", DiscordGuildID: "guild-1", DiscordID: "222222222222222222"},
	} {
		if err := db.Create(&user).Error; err != nil {
			t.Fatal(err)
		}
	}
	// The OWNER decision of 2026-11-19 narrows the fallback to the Guild's
	// administrators, so the resolver seam feeds the waiting admin directly.
	old := resolveHandoffAdminKitsuPersonIDs
	resolveHandoffAdminKitsuPersonIDs = func(db *gorm.DB, productionID string) []string {
		return []string{"person-admin"}
	}
	t.Cleanup(func() { resolveHandoffAdminKitsuPersonIDs = old })

	handoffEvent(t, db, "comment-1", model.HandoffFallbackAdmin)
	// The fallback waits for the morning digest, and the narrowing shows in
	// who the digest reaches: only the administrator, never the non-admin
	// linked user.
	if sent, err := sendForumMorningDigests(digestTestConfig(), db, time.Date(2026, 11, 16, 9, 0, 0, 0, jst), "2026-11-16"); err != nil || sent != 1 {
		t.Fatalf("digest sent=%d err=%v", sent, err)
	}
	if fixture.sendsFor("111111111111111111") != 1 || fixture.sendsFor("222222222222222222") != 0 {
		t.Fatalf("admin sends = %d, non-admin sends = %d", fixture.sendsFor("111111111111111111"), fixture.sendsFor("222222222222222222"))
	}
	if state := handoffState(t, db, "comment-1"); state != model.HandoffEventPending {
		t.Fatalf("state = %q, want pending until answered", state)
	}
}

// Zero administrators resolve to no destination: the poll ends normally
// without an error instead of falling back to every linked user.
func TestHandoffNoAdministratorResolvesToNoDestination(t *testing.T) {
	db := handoffNotifyDB(t, model.HandoffTimingMixed)
	fixture := newDMFixture(t)
	stubHandoffIdentity(t, map[string]string{"person-comp": "222222222222222222"})
	if err := db.Create(&model.UserMap{KitsuID: "person-comp", DiscordGuildID: "guild-1", DiscordID: "222222222222222222"}).Error; err != nil {
		t.Fatal(err)
	}
	old := resolveHandoffAdminKitsuPersonIDs
	resolveHandoffAdminKitsuPersonIDs = func(db *gorm.DB, productionID string) []string {
		return nil
	}
	t.Cleanup(func() { resolveHandoffAdminKitsuPersonIDs = old })

	handoffEvent(t, db, "comment-1", model.HandoffFallbackAdmin)
	sent, err := sendImmediateHandoffs(db, handoffTestPoller(db), handoffPayloads())
	if err != nil || sent != 0 {
		t.Fatalf("zero administrators must end normally: sent=%d err=%v", sent, err)
	}
	if sent, err := sendForumMorningDigests(digestTestConfig(), db, time.Date(2026, 11, 19, 9, 0, 0, 0, jst), "2026-11-19"); err != nil || sent != 0 {
		t.Fatalf("digest sent=%d err=%v", sent, err)
	}
	if fixture.sendsFor("222222222222222222") != 0 {
		t.Fatalf("non-admin notified: sends = %d", fixture.sendsFor("222222222222222222"))
	}
}

// An assigned handoff that was already sent immediately is listed again in
// the morning while it stays unanswered.
func TestHandoffDigestListsUnansweredNotifiedHandoff(t *testing.T) {
	db := handoffNotifyDB(t, model.HandoffTimingMixed)
	fixture := newDMFixture(t)
	stubHandoffIdentity(t, map[string]string{"person-comp": "222222222222222222"})
	handoffEvent(t, db, "comment-1", model.HandoffFallbackNone, "person-comp")
	event, err := model.FindHandoffEvent(db, "comment-1")
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := model.MarkHandoffNotified(db, event.ID); err != nil || !ok {
		t.Fatalf("notify: ok=%v err=%v", ok, err)
	}

	if sent, err := sendForumMorningDigests(digestTestConfig(), db, time.Date(2026, 11, 16, 9, 0, 0, 0, jst), "2026-11-16"); err != nil || sent != 1 {
		t.Fatalf("sent=%d err=%v", sent, err)
	}
	if fixture.sendsFor("222222222222222222") != 1 {
		t.Fatalf("sends = %d", fixture.sendsFor("222222222222222222"))
	}
}

// The timing is fixed by the signal kind (ruling G): named recipients are
// immediate, a fallback destination waits for the digest.
func TestHandoffImmediateRule(t *testing.T) {
	ids := []string{"9"}
	cases := []struct {
		fallb   string
		ids     []string
		want    bool
		comment string
	}{
		{model.HandoffFallbackNone, ids, true, "assigned without a fallback flag"},
		{model.HandoffFallbackAdmin, ids, false, "admin fallback"},
		{model.HandoffFallbackUsers, ids, false, "chosen user fallback"},
		{"", nil, false, "nobody resolved"},
	}
	for _, tc := range cases {
		if got := handoffImmediate(tc.fallb, tc.ids); got != tc.want {
			t.Fatalf("%s: got %v", tc.comment, got)
		}
	}
}

func TestHandoffCardLineMaskedLink(t *testing.T) {
	event := model.HandoffEvent{
		ProductionID:       "p1",
		EntityKind:         "shot",
		EntityName:         "sq010_sh001",
		ProductName:        "anim",
		ProductVersion:     "v01",
		SourceAuthorName:   "Taro",
		SourceTaskTypeName: "Animation",
		NotifyTaskID:       "task-comp-1",
	}

	plain := handoffCardLine(event, "", "ja")
	wantPlain := "sq010_sh001: anim v01 ← Taro の Animation"
	if plain != wantPlain {
		t.Fatalf("plain line = %q, want %q", plain, wantPlain)
	}

	linked := handoffCardLine(event, "https://kitsu.example", "ja")
	wantURL := "https://kitsu.example/productions/p1/shots/tasks/task-comp-1"
	wantLinked := "[" + wantPlain + "](" + wantURL + ")"
	if linked != wantLinked {
		t.Fatalf("linked line = %q, want %q", linked, wantLinked)
	}

	enLinked := handoffCardLine(event, "https://kitsu.example", "en")
	wantEN := "[sq010_sh001: anim v01 ← from Taro's Animation](" + wantURL + ")"
	if enLinked != wantEN {
		t.Fatalf("en linked line = %q, want %q", enLinked, wantEN)
	}
}

// A crafted task title in the morning digest cannot produce a masked link to
// its own URL, with or without the link to the real task, and two neighbouring
// titles cannot join into one link either.
func TestForumDigestLinesNeutralizeMaskedLinksInTitles(t *testing.T) {
	items := []forumDigestItem{
		{TaskID: "t1", EntityKind: "shot", Title: "[x](https://evil.example)"},
		{TaskID: "t2", EntityKind: "shot", Title: "[half"},
		{TaskID: "t3", EntityKind: "shot", Title: "](https://evil.example)"},
	}
	for _, publicURL := range []string{"https://kitsu.example", ""} {
		lines := forumDigestLines(items, "p1", publicURL)
		joined := strings.Join(lines, ", ")
		wantLive := len(items)
		if publicURL == "" {
			wantLive = 0
		}
		if got := liveMaskedLinkCount(joined); got != wantLive {
			t.Fatalf("publicURL=%q: %d live masked links, want %d: %q", publicURL, got, wantLive, joined)
		}
		if strings.Contains(joined, "](https://evil.example)") && !strings.Contains(joined, `\](https://evil.example)`) {
			t.Fatalf("publicURL=%q: crafted link target survived: %q", publicURL, joined)
		}
	}
}

// liveMaskedLinkCount counts "](" sequences that are not escaped, i.e. the
// ones Discord would read as the target part of a masked link.
func liveMaskedLinkCount(text string) int {
	return strings.Count(text, "](") - strings.Count(text, `\](`)
}

// A Kitsu-originated name must not be able to turn the handoff line into a
// masked link to another URL, whether it carries a whole link or only half of
// one that the neighbouring field would complete.
func TestHandoffCardLineNeutralizesMaskedLinksInNames(t *testing.T) {
	wantURL := "https://kitsu.example/productions/p1/shots/tasks/task-comp-1"
	base := model.HandoffEvent{
		ProductionID:       "p1",
		EntityKind:         "shot",
		EntityName:         "sq010_sh001",
		ProductName:        "anim",
		ProductVersion:     "v01",
		SourceAuthorName:   "Taro",
		SourceTaskTypeName: "Animation",
		NotifyTaskID:       "task-comp-1",
	}
	check := func(name string, mutate func(*model.HandoffEvent)) {
		t.Run(name, func(t *testing.T) {
			event := base
			mutate(&event)
			linked := handoffCardLine(event, "https://kitsu.example", "ja")
			if !strings.HasSuffix(linked, "]("+wantURL+")") || liveMaskedLinkCount(linked) != 1 {
				t.Fatalf("linked line carries a second masked link: %q", linked)
			}
			plain := handoffCardLine(event, "", "ja")
			if liveMaskedLinkCount(plain) != 0 {
				t.Fatalf("plain line carries a masked link: %q", plain)
			}
		})
	}
	check("entity name", func(e *model.HandoffEvent) { e.EntityName = "[x](https://evil.example)" })
	check("author name", func(e *model.HandoffEvent) { e.SourceAuthorName = "[x](https://evil.example)" })
	check("product name", func(e *model.HandoffEvent) { e.ProductName = "[x](https://evil.example)" })
	check("split across fields", func(e *model.HandoffEvent) {
		e.EntityName = "[a"
		e.SourceAuthorName = "](https://evil.example)"
	})
}

func seedWatcherPoliciesAndRoute(t *testing.T, db *gorm.DB) {
	t.Helper()
	if err := db.AutoMigrate(&model.StudioStatusPolicy{}, &model.NotificationDecision{}); err != nil {
		t.Fatal(err)
	}
	for _, policy := range []model.StudioStatusPolicy{
		{StatusID: "s-wip", StatusName: "Work In Progress", Nature: model.StatusNatureWIP},
		{StatusID: "s-wfa", StatusName: "WFA", Nature: model.StatusNatureReview},
		{StatusID: "s-retake", StatusName: "Retake", Nature: model.StatusNatureRetake},
		{StatusID: "s-done", StatusName: "Done", Nature: model.StatusNatureDone},
	} {
		if err := db.Create(&policy).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := model.SaveStudioTaskRoute(db, model.StudioTaskRoute{
		FromTaskTypeID:    "tt-lay",
		FromTaskTypeName:  "Layout",
		NotifyTaskTypeIDs: "tt-comp",
	}); err != nil {
		t.Fatal(err)
	}
}

func handoffSourcePayload(assignees ...string) kitsu.MessagePayload {
	payload := kitsu.MessagePayload{}
	payload.Project.Project.ID = "p1"
	payload.Task.Task.ID = "task-lay-1"
	payload.Task.Task.TaskTypeID = "tt-lay"
	payload.Task.Task.EntityID = "shot-1"
	payload.Task.Task.TaskStatusID = "s-done"
	payload.Entity.Entity.ID = "shot-1"
	payload.Entity.Entity.Name = "sq010_sh001"
	payload.Parent.Entity.Name = "sq010"
	payload.EntityType.EntityType.Name = "Shot"
	payload.TaskType.TaskType.ID = "tt-lay"
	payload.TaskType.TaskType.Name = "Layout"
	payload.TaskStatus.TaskStatus.ID = "s-done"
	payload.TaskStatus.TaskStatus.Name = "Done"
	for _, id := range assignees {
		payload.Assignees = append(payload.Assignees, kitsu.Person{ID: id})
	}
	return payload
}

func TestHandoffSelfSuppressMixedOverlapEndToEnd(t *testing.T) {
	db := handoffNotifyDB(t, model.HandoffTimingMixed)
	seedWatcherPoliciesAndRoute(t, db)
	fixture := newDMFixture(t)
	stubHandoffIdentity(t, map[string]string{
		"person-shared": "222222222222222222",
		"person-other":  "333333333333333333",
	})
	for _, u := range []model.UserMap{
		{KitsuID: "person-shared", DiscordGuildID: "guild-1", DiscordID: "222222222222222222"},
		{KitsuID: "person-other", DiscordGuildID: "guild-1", DiscordID: "333333333333333333"},
	} {
		if err := db.Create(&u).Error; err != nil {
			t.Fatal(err)
		}
	}
	seedHandoffForumTask(t, db, "thread-1")
	if err := db.Create(&model.ForumTransition{TaskID: "task-lay-1", At: time.Now().UTC(), FromStatusID: "s-wip", ToStatusID: "s-done"}).Error; err != nil {
		t.Fatal(err)
	}

	receiver := handoffReceiverPayload("person-shared")
	receiver.Assignees = append(receiver.Assignees, kitsu.Person{ID: "person-other"})
	payloads := []kitsu.MessagePayload{handoffSourcePayload("person-shared"), receiver}

	res, err := (forum.HandoffWatcher{DB: db}).WatchHandoffs(payloads, 0)
	if err != nil || res.Fired != 1 {
		t.Fatalf("watch: res=%+v err=%v", res, err)
	}
	sent, err := sendImmediateHandoffs(db, handoffTestPoller(db), payloads)
	if err != nil || sent != 1 {
		t.Fatalf("sendImmediateHandoffs: sent=%d err=%v", sent, err)
	}
	rows := handoffOutboxRows(t, db)
	if len(rows) != 1 {
		t.Fatalf("outbox = %+v", rows)
	}
	var outPayload model.ForumPostMessagePayload
	if err := json.Unmarshal([]byte(rows[0].Payload), &outPayload); err != nil {
		t.Fatal(err)
	}
	if len(outPayload.Mentions) != 1 || outPayload.Mentions[0] != "person-other" {
		t.Fatalf("forum mentions = %v, want [person-other]", outPayload.Mentions)
	}
	recipients := forum.Recipients{
		DB: db,
		ResolveAssignees: func(projectID string, ids []string) []string {
			return discord.ResolveAssigneeDiscordIDsWithIdentity(projectID, ids, forumAssigneeIdentity)
		},
	}
	users, _, err := recipients.ForTask("task-comp-1", outPayload)
	if err != nil || len(users) != 1 || users[0] != "333333333333333333" {
		t.Fatalf("ForTask users = %v err=%v, want [333333333333333333]", users, err)
	}

	// Align the watcher-created event's DetectedAt with the simulated prior day
	// so the N4 same-day exclusion matches the test's 2026-11-17 digest date.
	if err := db.Model(&model.HandoffEvent{}).Where("1 = 1").
		Update("detected_at", time.Date(2026, 11, 16, 10, 0, 0, 0, jst)).Error; err != nil {
		t.Fatal(err)
	}

	// Morning digest reaches only person-other, not person-shared.
	if _, err := sendForumMorningDigests(digestTestConfig(), db, time.Date(2026, 11, 17, 9, 0, 0, 0, jst), "2026-11-17"); err != nil {
		t.Fatal(err)
	}
	if fixture.sendsFor("222222222222222222") != 0 || fixture.sendsFor("333333333333333333") != 1 {
		t.Fatalf("digest sends: shared=%d other=%d, want 0 and 1", fixture.sendsFor("222222222222222222"), fixture.sendsFor("333333333333333333"))
	}

	// Only person-other is an expected responder for OK/reply.
	var events []model.HandoffEvent
	if err := db.Find(&events).Error; err != nil || len(events) != 1 {
		t.Fatalf("events = %+v err=%v", events, err)
	}
	setPollPersonIdentities(map[string]kitsuPersonIdentity{
		"person-shared": {name: "Shared"},
		"person-other":  {name: "Other"},
	})
	t.Cleanup(func() { setPollPersonIdentities(nil) })
	if _, _, refusal := handoffForInteraction(db, discordInteraction{User: &discordInteractionUser{ID: "222222222222222222"}}, events[0].ID); refusal == "" {
		t.Fatalf("expected refusal for suppressed person-shared")
	}
	if _, _, refusal := handoffForInteraction(db, discordInteraction{User: &discordInteractionUser{ID: "333333333333333333"}}, events[0].ID); refusal != "" {
		t.Fatalf("unexpected refusal for person-other: %q", refusal)
	}
}

func TestHandoffSelfSuppressFullOverlapEndToEnd(t *testing.T) {
	db := handoffNotifyDB(t, model.HandoffTimingMixed)
	seedWatcherPoliciesAndRoute(t, db)
	fixture := newDMFixture(t)
	stubHandoffIdentity(t, map[string]string{
		"person-shared": "222222222222222222",
		"person-admin":  "111111111111111111",
	})
	old := resolveHandoffAdminKitsuPersonIDs
	resolveHandoffAdminKitsuPersonIDs = func(db *gorm.DB, productionID string) []string {
		return []string{"person-admin"}
	}
	t.Cleanup(func() { resolveHandoffAdminKitsuPersonIDs = old })
	for _, u := range []model.UserMap{
		{KitsuID: "person-shared", DiscordGuildID: "guild-1", DiscordID: "222222222222222222"},
		{KitsuID: "person-admin", DiscordGuildID: "guild-1", DiscordID: "111111111111111111"},
	} {
		if err := db.Create(&u).Error; err != nil {
			t.Fatal(err)
		}
	}
	seedHandoffForumTask(t, db, "thread-1")
	if err := db.Create(&model.ForumTransition{TaskID: "task-lay-1", At: time.Now().UTC(), FromStatusID: "s-wip", ToStatusID: "s-done"}).Error; err != nil {
		t.Fatal(err)
	}

	payloads := []kitsu.MessagePayload{
		handoffSourcePayload("person-shared"),
		handoffReceiverPayload("person-shared"),
	}
	res, err := (forum.HandoffWatcher{DB: db}).WatchHandoffs(payloads, 0)
	if err != nil || res.Fired != 0 || res.Suppressed != 1 {
		t.Fatalf("watch: res=%+v err=%v", res, err)
	}
	sent, err := sendImmediateHandoffs(db, handoffTestPoller(db), payloads)
	if err != nil || sent != 0 {
		t.Fatalf("sendImmediateHandoffs: sent=%d err=%v", sent, err)
	}
	if rows := handoffOutboxRows(t, db); len(rows) != 0 {
		t.Fatalf("outbox = %+v, want empty", rows)
	}
	digestSent, err := sendForumMorningDigests(digestTestConfig(), db, time.Date(2026, 11, 17, 9, 0, 0, 0, jst), "2026-11-17")
	if err != nil || digestSent != 0 {
		t.Fatalf("digest sent=%d err=%v, want 0", digestSent, err)
	}
	if fixture.sendsFor("222222222222222222") != 0 || fixture.sendsFor("111111111111111111") != 0 {
		t.Fatalf("digest sends: shared=%d admin=%d, want 0 and 0", fixture.sendsFor("222222222222222222"), fixture.sendsFor("111111111111111111"))
	}
	var events []model.HandoffEvent
	if err := db.Find(&events).Error; err != nil || len(events) != 1 {
		t.Fatalf("events = %+v err=%v", events, err)
	}
	if events[0].State != model.HandoffEventSuppressed {
		t.Fatalf("event state = %q, want %q", events[0].State, model.HandoffEventSuppressed)
	}
}
