package setup

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"app/src/api/kitsu"
	"app/src/model"
	"gorm.io/gorm"
)

func stubForumCreate(t *testing.T, created *[]string) {
	t.Helper()
	old := forumCreateChannel
	t.Cleanup(func() { forumCreateChannel = old })
	forumCreateChannel = func(guildID, parentID, name string, tags []forumAutoTag, botToken string) (forumChannelInfo, error) {
		*created = append(*created, name)
		forum := forumChannelInfo{ID: "new-" + name, Name: name}
		for _, tag := range tags {
			forum.Tags = append(forum.Tags, forumTagInfo{ID: "newtag-" + tag.Name, Name: tag.Name})
		}
		return forum, nil
	}
}

// stubNoExistingForums empties the Discord forum list, so the auto-create
// action creates every forum instead of reusing one that is already there.
func stubNoExistingForums(t *testing.T) {
	t.Helper()
	old := forumChannelLister
	t.Cleanup(func() { forumChannelLister = old })
	forumChannelLister = func(string, string) ([]forumChannelInfo, error) { return nil, nil }
}

func TestForumAutoCreateMakesForumAndTagsPerTaskType(t *testing.T) {
	stubForumLookups(t, nil)
	stubNoExistingForums(t)
	var created []string
	stubForumCreate(t, &created)
	db := newForumPageDB(t)

	form := url.Values{"project": {"p1"}, "mode": {"forum"}, "guild_id": {"g1"}, "action": {"create_forums"}}
	form["tt_id"], form["tt_name"], form["tt_forum"] = []string{"tt-anim", "tt-comp"}, []string{"Animation", "Compositing"}, []string{"", ""}
	form["tt_create"] = []string{"tt-anim", "tt-comp"}
	form["st_id"], form["st_name"], form["st_role"] = []string{"s-wfa", "s-retake", "s-done"}, []string{"WFA", "Retake", "Done"}, []string{"wfa", "retake", "done"}
	w := forumPost(t, db, form)
	if w.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, body: %s", w.Code, w.Body.String())
	}
	if strings.Join(created, ",") != "Animation,Compositing" {
		t.Fatalf("created forums = %v", created)
	}
	loaded, ok, err := model.LoadProductionForumSettings(db, "p1")
	if err != nil || !ok {
		t.Fatalf("load: ok=%v err=%v", ok, err)
	}
	if loaded.Routes[0].ForumChannelID != "new-Animation" || loaded.Routes[1].ForumChannelID != "new-Compositing" {
		t.Fatalf("routes = %+v", loaded.Routes)
	}
	want := map[string]string{"new-Animation|wfa": "newtag-WFA", "new-Animation|retake": "newtag-RETAKE", "new-Animation|done": "newtag-DONE"}
	for _, tag := range loaded.Tags {
		if key, ok := want[tag.ForumChannelID+"|"+tag.Role]; ok && tag.TagID != key {
			t.Fatalf("tag %s = %s, want %s", tag.ForumChannelID+"|"+tag.Role, tag.TagID, key)
		}
	}
	if len(loaded.Tags) != 8 {
		t.Fatalf("tags = %+v", loaded.Tags)
	}
}

func TestForumAutoCreateDoesNotDuplicateExistingForums(t *testing.T) {
	stubForumLookups(t, nil)
	var created []string
	stubForumCreate(t, &created)
	db := newForumPageDB(t)
	if w := forumPost(t, db, completeForumForm()); w.Code != http.StatusSeeOther {
		t.Fatalf("seed save status = %d", w.Code)
	}
	form := url.Values{"project": {"p1"}, "mode": {"forum"}, "guild_id": {"g1"}, "action": {"create_forums"}}
	form["tt_id"], form["tt_name"], form["tt_forum"] = []string{"tt-anim", "tt-comp"}, []string{"Animation", "Compositing"}, []string{"f-anim", "f-comp"}
	form["tt_create"] = []string{"tt-anim", "tt-comp"}
	if w := forumPost(t, db, form); w.Code != http.StatusSeeOther {
		t.Fatalf("status = %d", w.Code)
	}
	if len(created) != 0 {
		t.Fatalf("created forums = %v, want none", created)
	}
}

func TestForumAutoCreateWithoutStatusRolesAppliesTemplateRoles(t *testing.T) {
	stubForumLookups(t, nil)
	stubNoExistingForums(t)
	var created []string
	stubForumCreate(t, &created)
	db := newForumPageDB(t)

	// One press with nothing mapped: the Bot seeds the routes from the Kitsu
	// Task Type list, creates the forums and tags, applies the template status
	// roles and saves — no dead end asking for roles.
	form := url.Values{"project": {"p1"}, "guild_id": {"g1"}, "action": {"create_forums"}}
	w := forumPost(t, db, form)
	if w.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, body: %s", w.Code, w.Body.String())
	}
	if strings.Join(created, ",") != "Animation,Compositing" {
		t.Fatalf("created forums = %v", created)
	}
	loaded, ok, err := model.LoadProductionForumSettings(db, "p1")
	if err != nil || !ok {
		t.Fatalf("load: ok=%v err=%v", ok, err)
	}
	roles := map[string]string{}
	for _, row := range loaded.StatusRoles {
		roles[row.StatusID] = row.Role
	}
	if len(roles) != 4 || roles["s-wfa"] != "wfa" || roles["s-retake"] != "retake" || roles["s-done"] != "done" || roles["s-wip"] != "wip" {
		t.Fatalf("template status roles = %v", roles)
	}
	if len(loaded.Tags) != 8 {
		t.Fatalf("tags = %+v", loaded.Tags)
	}
}

func TestForumAutoCreateFromBrowserFormShape(t *testing.T) {
	// The browser POST carries the whole rendered form: Task Type rows with no
	// forum chosen yet and their create boxes ticked, and the template status
	// roles pre-filled.
	stubForumLookups(t, nil)
	stubNoExistingForums(t)
	var created []string
	stubForumCreate(t, &created)
	db := newForumPageDB(t)

	form := url.Values{
		"project":   {"p1"},
		"guild_id":  {""},
		"action":    {"create_forums"},
		"tt_id":     {"tt-anim", "tt-comp"},
		"tt_name":   {"Animation", "Compositing"},
		"tt_forum":  {"", ""},
		"tt_create": {"tt-anim", "tt-comp"},
		"st_id":     {"s-wfa", "s-retake", "s-done", "s-wip"},
		"st_name":   {"Waiting For Approval", "Retake", "Done", "WIP"},
		"st_role":   {"wfa", "retake", "done", ""},
	}
	w := forumPost(t, db, form)
	if w.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, body: %s", w.Code, w.Body.String())
	}
	if strings.Join(created, ",") != "Animation,Compositing" {
		t.Fatalf("created forums = %v", created)
	}
	loaded, ok, err := model.LoadProductionForumSettings(db, "p1")
	if err != nil || !ok {
		t.Fatalf("load: ok=%v err=%v", ok, err)
	}
	if len(loaded.Routes) != 2 || len(loaded.Tags) != 8 {
		t.Fatalf("routes = %+v tags = %+v", loaded.Routes, loaded.Tags)
	}
}

// The create button acts on the rows the operator ticked. A row with an empty
// forum select that nobody ticked is a Task Type the operator keeps unrouted,
// so pressing the button for one new type no longer creates a forum for it.
func TestForumAutoCreateActsOnTickedRowsOnly(t *testing.T) {
	stubForumLookups(t, nil)
	stubNoExistingForums(t)
	var created []string
	stubForumCreate(t, &created)
	db := newForumPageDB(t)

	form := url.Values{"project": {"p1"}, "mode": {"forum"}, "guild_id": {"g1"}, "action": {"create_forums"}}
	form["tt_id"], form["tt_name"], form["tt_forum"] = []string{"tt-anim", "tt-comp"}, []string{"Animation", "Compositing"}, []string{"", ""}
	form["tt_create"] = []string{"tt-anim"}
	form["st_id"], form["st_name"], form["st_role"] = []string{"s-wfa", "s-retake", "s-done"}, []string{"WFA", "Retake", "Done"}, []string{"wfa", "retake", "done"}
	w := forumPost(t, db, form)
	if w.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, body: %s", w.Code, w.Body.String())
	}
	if strings.Join(created, ",") != "Animation" {
		t.Fatalf("created forums = %v, want only the ticked row", created)
	}
	loaded, ok, err := model.LoadProductionForumSettings(db, "p1")
	if err != nil || !ok {
		t.Fatalf("load: ok=%v err=%v", ok, err)
	}
	if len(loaded.Routes) != 1 || loaded.Routes[0].TaskTypeID != "tt-anim" || loaded.Routes[0].ForumChannelID != "new-Animation" {
		t.Fatalf("routes = %+v, want only the ticked Task Type created", loaded.Routes)
	}
}

// A page that listed Task Type rows and came back with none of them ticked
// creates nothing and says so, instead of taking the Kitsu list and creating a
// forum for every Task Type, the deliberately unrouted ones included.
func TestForumAutoCreateWithNoTickedRowsCreatesNothing(t *testing.T) {
	stubForumLookups(t, nil)
	stubNoExistingForums(t)
	var created []string
	stubForumCreate(t, &created)
	db := newForumPageDB(t)

	form := url.Values{"project": {"p1"}, "mode": {"forum"}, "guild_id": {"g1"}, "action": {"create_forums"}}
	form["tt_id"], form["tt_name"], form["tt_forum"] = []string{"tt-anim", "tt-comp"}, []string{"Animation", "Compositing"}, []string{"", ""}
	form["st_id"], form["st_name"], form["st_role"] = []string{"s-wfa", "s-retake", "s-done"}, []string{"WFA", "Retake", "Done"}, []string{"wfa", "retake", "done"}
	w := forumPost(t, db, form)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 when no row is ticked: %s", w.Code, w.Body.String())
	}
	if len(created) != 0 {
		t.Fatalf("created forums = %v, want none", created)
	}
	if !strings.Contains(w.Body.String(), "Tick the Task Types that should get a forum") {
		t.Fatalf("the page does not say what to do: %s", w.Body.String())
	}
	if loaded, ok, _ := model.LoadProductionForumSettings(db, "p1"); ok && len(loaded.Routes) != 0 {
		t.Fatalf("routes = %+v, want none saved", loaded.Routes)
	}
}

func TestForumAutoCreateResumesFromCreatedButUnsavedForums(t *testing.T) {
	stubForumLookups(t, nil)
	var created []string
	stubForumCreate(t, &created)
	// Discord already has both forums (an earlier run was interrupted before the
	// save), so the retry must reuse them instead of creating duplicates.
	oldLister := forumChannelLister
	t.Cleanup(func() { forumChannelLister = oldLister })
	forumChannelLister = func(string, string) ([]forumChannelInfo, error) {
		tags := []forumTagInfo{{ID: "t1", Name: "WFA"}, {ID: "t2", Name: "RETAKE"}, {ID: "t3", Name: "DONE"}, {ID: "t4", Name: "WIP"}}
		return []forumChannelInfo{
			{ID: "f-anim", Name: "animation", ParentID: "cat-1", Tags: tags},
			{ID: "f-comp", Name: "compositing", ParentID: "cat-1", Tags: tags},
		}, nil
	}
	db := newForumPageDB(t)
	guildChannelListCache.entries["g1"] = &guildChannelCacheEntry{
		body: []byte(`[{"id":"cat-1","name":"Category","type":4},{"id":"f-anim","name":"animation","type":15,"parent_id":"cat-1"},{"id":"f-comp","name":"compositing","type":15,"parent_id":"cat-1"}]`),
	}
	if err := db.Model(&model.Project{}).Where("kitsu_project_id = ?", "p1").Update("discord_category_id", "cat-1").Error; err != nil {
		t.Fatal(err)
	}

	form := url.Values{"project": {"p1"}, "guild_id": {"g1"}, "action": {"create_forums"}}
	w := forumPost(t, db, form)
	if w.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, body: %s", w.Code, w.Body.String())
	}
	if len(created) != 0 {
		t.Fatalf("retry created = %v, want no duplicates", created)
	}
	loaded, ok, err := model.LoadProductionForumSettings(db, "p1")
	if err != nil || !ok {
		t.Fatalf("load: ok=%v err=%v", ok, err)
	}
	if len(loaded.Routes) != 2 || loaded.Routes[0].ForumChannelID != "f-anim" || loaded.Routes[1].ForumChannelID != "f-comp" {
		t.Fatalf("routes = %+v", loaded.Routes)
	}
	if len(loaded.Tags) != 8 {
		t.Fatalf("tags = %+v", loaded.Tags)
	}
}

func TestForumAutoCreateAddsMissingTagsToReusedForum(t *testing.T) {
	stubForumLookups(t, nil)
	var created []string
	stubForumCreate(t, &created)
	// Discord already has the Animation forum with only a WIP tag (an earlier
	// run or a hand-built channel). The retry must add the missing role tags
	// and keep the existing ones, instead of looping on the same forum.
	oldLister := forumChannelLister
	t.Cleanup(func() { forumChannelLister = oldLister })
	forumChannelLister = func(string, string) ([]forumChannelInfo, error) {
		return []forumChannelInfo{
			{ID: "f-anim", Name: "Animation", ParentID: "cat-1", Tags: []forumTagInfo{{ID: "t4", Name: "WIP"}}},
			{ID: "f-comp", Name: "Compositing", ParentID: "cat-1", Tags: []forumTagInfo{{ID: "t1", Name: "WFA"}, {ID: "t2", Name: "RETAKE"}, {ID: "t3", Name: "DONE"}, {ID: "t4", Name: "WIP"}}},
		}, nil
	}
	var patchedForums, keptTags, desiredTags []string
	oldUpdater := forumTagUpdater
	t.Cleanup(func() { forumTagUpdater = oldUpdater })
	forumTagUpdater = func(channelID string, existing []forumTagInfo, desired []forumAutoTag, botToken string) ([]forumTagInfo, error) {
		patchedForums = append(patchedForums, channelID)
		for _, tag := range existing {
			keptTags = append(keptTags, tag.ID)
		}
		for _, tag := range desired {
			desiredTags = append(desiredTags, tag.Name)
		}
		tags := append([]forumTagInfo{}, existing...)
		for _, tag := range desired {
			added := true
			for _, have := range existing {
				if strings.EqualFold(have.Name, tag.Name) {
					added = false
					break
				}
			}
			if added {
				tags = append(tags, forumTagInfo{ID: "added-" + tag.Name, Name: tag.Name})
			}
		}
		return tags, nil
	}
	db := newForumPageDB(t)
	guildChannelListCache.entries["g1"] = &guildChannelCacheEntry{
		body: []byte(`[{"id":"cat-1","name":"Category","type":4},{"id":"f-anim","name":"animation","type":15,"parent_id":"cat-1"},{"id":"f-comp","name":"compositing","type":15,"parent_id":"cat-1"}]`),
	}
	if err := db.Model(&model.Project{}).Where("kitsu_project_id = ?", "p1").Update("discord_category_id", "cat-1").Error; err != nil {
		t.Fatal(err)
	}

	form := url.Values{"project": {"p1"}, "guild_id": {"g1"}, "action": {"create_forums"}}
	w := forumPost(t, db, form)
	if w.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, body: %s", w.Code, w.Body.String())
	}
	if len(created) != 0 {
		t.Fatalf("created forums = %v, want reuse only", created)
	}
	if strings.Join(patchedForums, ",") != "f-anim" {
		t.Fatalf("patched forums = %v", patchedForums)
	}
	if strings.Join(desiredTags, ",") != "WFA,RETAKE,DONE,WIP" {
		t.Fatalf("desired tags sent to Discord = %v", desiredTags)
	}
	if strings.Join(keptTags, ",") != "t4" {
		t.Fatalf("existing tags sent to Discord = %v, want kept", keptTags)
	}
	loaded, ok, err := model.LoadProductionForumSettings(db, "p1")
	if err != nil || !ok {
		t.Fatalf("load: ok=%v err=%v", ok, err)
	}
	if len(loaded.Routes) != 2 || len(loaded.Tags) != 8 {
		t.Fatalf("routes = %+v tags = %+v", loaded.Routes, loaded.Tags)
	}
	// The added tags are mapped with the IDs Discord reported back, and the
	// forum's pre-existing tag keeps its own ID.
	got := map[string]string{}
	for _, tag := range loaded.Tags {
		got[tag.ForumChannelID+"|"+tag.Role] = tag.TagID
	}
	if got["f-anim|wfa"] != "added-WFA" || got["f-anim|retake"] != "added-RETAKE" || got["f-anim|done"] != "added-DONE" {
		t.Fatalf("added tag mapping = %v", got)
	}
	if got["f-anim|wip"] != "t4" {
		t.Fatalf("existing tag not kept: %v", got)
	}
}

func TestForumAutoCreateDoesNotShareForumBetweenCollidingTaskTypes(t *testing.T) {
	stubForumLookups(t, nil)
	var created []string
	stubForumCreate(t, &created)
	// Two Task Types whose normalized names collide ("Layout BG" and
	// "layout bg" both become "layout-bg") must not reuse the same channel.
	oldTypes := forumTaskTypeLister
	t.Cleanup(func() { forumTaskTypeLister = oldTypes })
	forumTaskTypeLister = func(*gorm.DB, string) []kitsu.TaskType {
		return []kitsu.TaskType{{ID: "tt-bg", Name: "Layout BG"}, {ID: "tt-bg2", Name: "layout bg"}}
	}
	oldLister := forumChannelLister
	t.Cleanup(func() { forumChannelLister = oldLister })
	forumChannelLister = func(string, string) ([]forumChannelInfo, error) {
		tags := []forumTagInfo{{ID: "t1", Name: "WFA"}, {ID: "t2", Name: "RETAKE"}, {ID: "t3", Name: "DONE"}, {ID: "t4", Name: "WIP"}}
		return []forumChannelInfo{{ID: "f-collide", Name: "Layout BG", ParentID: "cat-1", Tags: tags}}, nil
	}
	db := newForumPageDB(t)
	guildChannelListCache.entries["g1"] = &guildChannelCacheEntry{
		body: []byte(`[{"id":"cat-1","name":"Category","type":4},{"id":"f-collide","name":"layout-bg","type":15,"parent_id":"cat-1"}]`),
	}
	if err := db.Model(&model.Project{}).Where("kitsu_project_id = ?", "p1").Update("discord_category_id", "cat-1").Error; err != nil {
		t.Fatal(err)
	}

	form := url.Values{"project": {"p1"}, "guild_id": {"g1"}, "action": {"create_forums"}}
	w := forumPost(t, db, form)
	if w.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, body: %s", w.Code, w.Body.String())
	}
	loaded, ok, err := model.LoadProductionForumSettings(db, "p1")
	if err != nil || !ok {
		t.Fatalf("load: ok=%v err=%v", ok, err)
	}
	if len(loaded.Routes) != 2 {
		t.Fatalf("routes = %+v", loaded.Routes)
	}
	if loaded.Routes[0].ForumChannelID == loaded.Routes[1].ForumChannelID {
		t.Fatalf("colliding Task Types share forum %s", loaded.Routes[0].ForumChannelID)
	}
	if loaded.Routes[0].ForumChannelID != "f-collide" {
		t.Fatalf("first route = %+v, want the reused forum", loaded.Routes[0])
	}
}

func TestForumAutoCreateNeedsBotToken(t *testing.T) {
	stubForumLookups(t, nil)
	var created []string
	stubForumCreate(t, &created)
	db := newForumPageDB(t)
	handler := ForumSettingsHandler(db, func() (string, string) { return "", "g1" })
	form := url.Values{"project": {"p1"}, "action": {"create_forums"}}
	r := httptest.NewRequest(http.MethodPost, "/bot/admin/forum?lang=ja", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	handler(w, r)
	if w.Code != http.StatusBadRequest || len(created) != 0 {
		t.Fatalf("status = %d created = %v", w.Code, created)
	}
	if !strings.Contains(w.Body.String(), "Botトークン") {
		t.Fatalf("body = %s", w.Body.String())
	}
}

func TestForumAutoCreateKeepsCreatedForumsWhenALaterCreateFails(t *testing.T) {
	stubForumLookups(t, nil)
	stubNoExistingForums(t)
	var created []string
	old := forumCreateChannel
	t.Cleanup(func() { forumCreateChannel = old })
	forumCreateChannel = func(guildID, parentID, name string, tags []forumAutoTag, botToken string) (forumChannelInfo, error) {
		created = append(created, name)
		if name == "Compositing" {
			return forumChannelInfo{}, errors.New("discord unavailable")
		}
		forum := forumChannelInfo{ID: "new-" + name, Name: name}
		for _, tag := range tags {
			forum.Tags = append(forum.Tags, forumTagInfo{ID: "newtag-" + tag.Name, Name: tag.Name})
		}
		return forum, nil
	}
	db := newForumPageDB(t)

	form := url.Values{"project": {"p1"}, "mode": {"forum"}, "guild_id": {"g1"}, "action": {"create_forums"}}
	form["tt_id"], form["tt_name"], form["tt_forum"] = []string{"tt-anim", "tt-comp"}, []string{"Animation", "Compositing"}, []string{"", ""}
	form["tt_create"] = []string{"tt-anim", "tt-comp"}
	form["st_id"], form["st_name"], form["st_role"] = []string{"s-wfa"}, []string{"WFA"}, []string{"wfa"}
	w := forumPost(t, db, form)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d", w.Code)
	}
	if strings.Join(created, ",") != "Animation,Compositing" {
		t.Fatalf("created forums = %v", created)
	}
	// The forum that was created before the failure must survive in the page,
	// otherwise the retry creates a second Animation forum.
	if !strings.Contains(w.Body.String(), "new-Animation") {
		t.Fatalf("page dropped the created forum: %s", w.Body.String())
	}
}

func TestForumAutoCreateCreatesForumUnderProductionCategory(t *testing.T) {
	stubForumLookups(t, nil)
	stubNoExistingForums(t)
	// Auto-create runs over the seeded Task Type list (empty tt_forum rows are
	// dropped from the form), so keep the list at one type for one create call.
	oldTypes := forumTaskTypeLister
	t.Cleanup(func() { forumTaskTypeLister = oldTypes })
	forumTaskTypeLister = func(*gorm.DB, string) []kitsu.TaskType {
		return []kitsu.TaskType{{ID: "tt-anim", Name: "Animation"}}
	}
	var parents []string
	old := forumCreateChannel
	t.Cleanup(func() { forumCreateChannel = old })
	forumCreateChannel = func(guildID, parentID, name string, tags []forumAutoTag, botToken string) (forumChannelInfo, error) {
		parents = append(parents, parentID)
		forum := forumChannelInfo{ID: "new-" + name, Name: name}
		for _, tag := range tags {
			forum.Tags = append(forum.Tags, forumTagInfo{ID: "newtag-" + tag.Name, Name: tag.Name})
		}
		return forum, nil
	}
	catCalls := 0
	oldCat := forumCategoryCreator
	t.Cleanup(func() { forumCategoryCreator = oldCat })
	forumCategoryCreator = func(string, string, string) (string, error) {
		catCalls++
		return "cat-unexpected", nil
	}
	db := newForumPageDB(t)
	guildChannelListCache.entries["g1"] = &guildChannelCacheEntry{
		body: []byte(`[{"id":"cat-1","name":"Category","type":4},{"id":"f-anim","name":"animation","type":15,"parent_id":"cat-1"},{"id":"f-comp","name":"compositing","type":15,"parent_id":"cat-1"}]`),
	}
	if err := db.Model(&model.Project{}).Where("kitsu_project_id = ?", "p1").Update("discord_category_id", "cat-1").Error; err != nil {
		t.Fatal(err)
	}

	form := url.Values{"project": {"p1"}, "mode": {"forum"}, "guild_id": {"g1"}, "action": {"create_forums"}}
	form["tt_id"], form["tt_name"], form["tt_forum"] = []string{"tt-anim"}, []string{"Animation"}, []string{""}
	form["tt_create"] = []string{"tt-anim"}
	form["st_id"], form["st_name"], form["st_role"] = []string{"s-wfa", "s-retake", "s-done"}, []string{"WFA", "Retake", "Done"}, []string{"wfa", "retake", "done"}
	w := forumPost(t, db, form)
	if w.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, body: %s", w.Code, w.Body.String())
	}
	if catCalls != 0 {
		t.Fatalf("category creator called %d times, want 0 when stored category is valid", catCalls)
	}
	if strings.Join(parents, ",") != "cat-1" {
		t.Fatalf("created forums under parents %v, want cat-1", parents)
	}
}

func TestForumAutoCreateCreatesCategoryWhenStoredIDIsDead(t *testing.T) {
	stubForumLookups(t, nil)
	stubNoExistingForums(t)
	var catNames []string
	oldCat := forumCategoryCreator
	t.Cleanup(func() { forumCategoryCreator = oldCat })
	forumCategoryCreator = func(guildID, name, botToken string) (string, error) {
		catNames = append(catNames, name)
		return "cat-recreated", nil
	}
	var created, parents []string
	oldCreate := forumCreateChannel
	t.Cleanup(func() { forumCreateChannel = oldCreate })
	forumCreateChannel = func(guildID, parentID, name string, tags []forumAutoTag, botToken string) (forumChannelInfo, error) {
		created = append(created, name)
		parents = append(parents, parentID)
		forum := forumChannelInfo{ID: "new-" + name, Name: name}
		for _, tag := range tags {
			forum.Tags = append(forum.Tags, forumTagInfo{ID: "newtag-" + tag.Name, Name: tag.Name})
		}
		return forum, nil
	}
	db := newForumPageDB(t)
	guildChannelListCache.entries["g1"] = &guildChannelCacheEntry{
		body: []byte(`[{"id":"f-anim","name":"Animation","type":15}]`),
	}
	if err := db.Model(&model.Project{}).Where("kitsu_project_id = ?", "p1").Update("discord_category_id", "cat-deleted").Error; err != nil {
		t.Fatal(err)
	}

	form := url.Values{"project": {"p1"}, "guild_id": {"g1"}, "action": {"create_forums"}}
	w := forumPost(t, db, form)
	if w.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, body: %s", w.Code, w.Body.String())
	}
	if strings.Join(catNames, ",") != KitsuSyncCategoryName("Synthetic Production") {
		t.Fatalf("created categories = %v, want [%s]", catNames, KitsuSyncCategoryName("Synthetic Production"))
	}
	if proj := model.FindProjectByKitsuID(db, "p1"); proj == nil || proj.DiscordCategoryID != "cat-recreated" {
		t.Fatalf("persisted DiscordCategoryID = %v, want cat-recreated", proj)
	}
	if strings.Join(created, ",") != "Animation,Compositing" {
		t.Fatalf("created forums = %v, want Animation,Compositing", created)
	}
	if strings.Join(parents, ",") != "cat-recreated,cat-recreated" {
		t.Fatalf("created under parents %v, want cat-recreated,cat-recreated", parents)
	}
}

func TestForumAutoCreateCreatesCategoryWhenStoredParentIsNotCategory(t *testing.T) {
	stubForumLookups(t, nil)
	stubNoExistingForums(t)
	oldTypes := forumTaskTypeLister
	t.Cleanup(func() { forumTaskTypeLister = oldTypes })
	forumTaskTypeLister = func(*gorm.DB, string) []kitsu.TaskType {
		return []kitsu.TaskType{{ID: "tt-anim", Name: "Animation"}}
	}
	var catCalls int
	oldCat := forumCategoryCreator
	t.Cleanup(func() { forumCategoryCreator = oldCat })
	forumCategoryCreator = func(guildID, name, botToken string) (string, error) {
		catCalls++
		return "cat-new", nil
	}
	var parents []string
	oldCreate := forumCreateChannel
	t.Cleanup(func() { forumCreateChannel = oldCreate })
	forumCreateChannel = func(guildID, parentID, name string, tags []forumAutoTag, botToken string) (forumChannelInfo, error) {
		parents = append(parents, parentID)
		forum := forumChannelInfo{ID: "new-" + name, Name: name}
		for _, tag := range tags {
			forum.Tags = append(forum.Tags, forumTagInfo{ID: "newtag-" + tag.Name, Name: tag.Name})
		}
		return forum, nil
	}
	db := newForumPageDB(t)
	guildChannelListCache.entries["g1"] = &guildChannelCacheEntry{
		body: []byte(`[{"id":"ch-text","name":"general","type":0}]`),
	}
	if err := db.Model(&model.Project{}).Where("kitsu_project_id = ?", "p1").Update("discord_category_id", "ch-text").Error; err != nil {
		t.Fatal(err)
	}

	form := url.Values{"project": {"p1"}, "guild_id": {"g1"}, "action": {"create_forums"}}
	w := forumPost(t, db, form)
	if w.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, body: %s", w.Code, w.Body.String())
	}
	if catCalls != 1 {
		t.Fatalf("category creator called %d times, want 1", catCalls)
	}
	if proj := model.FindProjectByKitsuID(db, "p1"); proj == nil || proj.DiscordCategoryID != "cat-new" {
		t.Fatalf("persisted DiscordCategoryID = %v, want cat-new", proj)
	}
	if strings.Join(parents, ",") != "cat-new" {
		t.Fatalf("created under parents %v, want cat-new when stored ID is not a category", parents)
	}
}

func TestForumAutoCreateCreatesCategoryWhenStoredIDIsEmpty(t *testing.T) {
	stubForumLookups(t, nil)
	stubNoExistingForums(t)
	var catNames []string
	oldCat := forumCategoryCreator
	t.Cleanup(func() { forumCategoryCreator = oldCat })
	forumCategoryCreator = func(guildID, name, botToken string) (string, error) {
		catNames = append(catNames, name)
		return "cat-fresh", nil
	}
	var parents []string
	oldCreate := forumCreateChannel
	t.Cleanup(func() { forumCreateChannel = oldCreate })
	forumCreateChannel = func(guildID, parentID, name string, tags []forumAutoTag, botToken string) (forumChannelInfo, error) {
		parents = append(parents, parentID)
		forum := forumChannelInfo{ID: "new-" + name, Name: name}
		for _, tag := range tags {
			forum.Tags = append(forum.Tags, forumTagInfo{ID: "newtag-" + tag.Name, Name: tag.Name})
		}
		return forum, nil
	}
	db := newForumPageDB(t)

	form := url.Values{"project": {"p1"}, "guild_id": {"g1"}, "action": {"create_forums"}}
	w := forumPost(t, db, form)
	if w.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, body: %s", w.Code, w.Body.String())
	}
	if strings.Join(catNames, ",") != KitsuSyncCategoryName("Synthetic Production") {
		t.Fatalf("created categories = %v, want [%s]", catNames, KitsuSyncCategoryName("Synthetic Production"))
	}
	if proj := model.FindProjectByKitsuID(db, "p1"); proj == nil || proj.DiscordCategoryID != "cat-fresh" {
		t.Fatalf("persisted DiscordCategoryID = %v, want cat-fresh", proj)
	}
	if strings.Join(parents, ",") != "cat-fresh,cat-fresh" {
		t.Fatalf("created under parents %v, want cat-fresh,cat-fresh", parents)
	}
}

func TestForumAutoCreateFailsWhenCategoryCreationFails(t *testing.T) {
	stubForumLookups(t, nil)
	stubNoExistingForums(t)
	oldCat := forumCategoryCreator
	t.Cleanup(func() { forumCategoryCreator = oldCat })
	forumCategoryCreator = func(string, string, string) (string, error) {
		return "", errors.New("category create denied")
	}
	forumCalls := 0
	oldCreate := forumCreateChannel
	t.Cleanup(func() { forumCreateChannel = oldCreate })
	forumCreateChannel = func(guildID, parentID, name string, tags []forumAutoTag, botToken string) (forumChannelInfo, error) {
		forumCalls++
		return forumChannelInfo{ID: "new-" + name, Name: name}, nil
	}
	db := newForumPageDB(t)

	form := url.Values{"project": {"p1"}, "guild_id": {"g1"}, "action": {"create_forums"}}
	w := forumPost(t, db, form)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", w.Code)
	}
	if forumCalls != 0 {
		t.Fatalf("forumCreateChannel called %d times, want 0 when category creation fails", forumCalls)
	}
	if !strings.Contains(w.Body.String(), "category create denied") {
		t.Fatalf("error body missing failure reason: %s", w.Body.String())
	}
	if proj := model.FindProjectByKitsuID(db, "p1"); proj == nil || proj.DiscordCategoryID != "" {
		t.Fatalf("DiscordCategoryID = %v, want empty on failure", proj)
	}
}

func TestForumPermissionCheckListsMissingPermissions(t *testing.T) {
	old := forumPermissionGetter
	t.Cleanup(func() { forumPermissionGetter = old })
	// View Channel + Send Messages only.
	forumPermissionGetter = func(string, string, string) (int64, error) { return (1 << 10) | (1 << 11), nil }
	settings := model.ProductionForumSettings{
		Config: model.ProductionForumConfig{GuildID: "guild-1"},
		Routes: []model.ProductionForumRoute{{TaskTypeName: "Compositing", ForumChannelID: "f1"}},
	}
	problems := checkForumPermissions(settings, "token")
	if len(problems) != 1 {
		t.Fatalf("problems = %v", problems)
	}
	for _, want := range []string{"Compositing", "スレッドでメッセージを送信", "スレッドを管理", "埋め込みリンク", "メッセージ履歴を読む"} {
		if !strings.Contains(problems[0], want) {
			t.Fatalf("problem %q is missing %q", problems[0], want)
		}
	}
	missing := problems[0][strings.Index(problems[0], ": ")+2:]
	for _, granted := range []string{"チャンネルを見る", "メッセージを送信"} {
		for _, name := range strings.Split(missing, "、") {
			if name == granted {
				t.Fatalf("reported a permission the Bot has: %q", problems[0])
			}
		}
	}
}

// stubForumTaskTypeList replaces the Kitsu Task Type list a test sees, so a
// Task Type added after a Production's settings were saved can be reproduced.
func stubForumTaskTypeList(t *testing.T, types ...kitsu.TaskType) {
	t.Helper()
	old := forumTaskTypeLister
	t.Cleanup(func() { forumTaskTypeLister = old })
	forumTaskTypeLister = func(*gorm.DB, string) []kitsu.TaskType { return types }
}

// savedTaskTypesPlus returns the two Task Types the forum fixtures save, plus
// the one Kitsu gained afterwards.
func savedTaskTypesPlus(id, name string) []kitsu.TaskType {
	return []kitsu.TaskType{{ID: "tt-anim", Name: "Animation"}, {ID: "tt-comp", Name: "Compositing"}, {ID: id, Name: name}}
}

// forumIDSByTaskType reads the saved forum of each routed Task Type.
func forumIDSByTaskType(t *testing.T, db *gorm.DB) map[string]string {
	t.Helper()
	loaded, ok, err := model.LoadProductionForumSettings(db, "p1")
	if err != nil || !ok {
		t.Fatalf("load: ok=%v err=%v", ok, err)
	}
	forums := map[string]string{}
	for _, route := range loaded.Routes {
		forums[route.TaskTypeID] = route.ForumChannelID
	}
	return forums
}

// A Production whose forum settings are already saved gains a new Task Type in
// Kitsu. The button must create the forum for that Task Type: the operator
// pressed it on a page that showed the row as unassigned.
func TestForumAutoCreateFillsTaskTypeAddedAfterTheSettingsWereSaved(t *testing.T) {
	stubForumLookups(t, nil)
	stubForumTaskTypeList(t, savedTaskTypesPlus("tt-sim", "Simulation")...)
	db := newForumPageDB(t)
	if w := forumPost(t, db, completeForumForm()); w.Code != http.StatusSeeOther {
		t.Fatalf("seed save status = %d: %s", w.Code, w.Body.String())
	}
	stubNoExistingForums(t)
	var created []string
	stubForumCreate(t, &created)
	model.SetSetting(db, forumAutoCreateCheckKey("p1"), "新タスクタイプのフォーラムがありません")

	form := url.Values{"project": {"p1"}, "guild_id": {"g1"}, "action": {"create_forums"}}
	form["tt_id"] = []string{"tt-anim", "tt-comp", "tt-sim"}
	form["tt_create"] = []string{"tt-sim"}
	form["tt_name"] = []string{"Animation", "Compositing", "Simulation"}
	form["tt_forum"] = []string{"f-anim", "f-comp", ""}
	w := forumPost(t, db, form)
	if w.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, body: %s", w.Code, w.Body.String())
	}
	if location := w.Header().Get("Location"); !strings.Contains(location, "msg=forums_created") {
		t.Fatalf("redirect = %q, want the success message", location)
	}
	if strings.Join(created, ",") != "Simulation" {
		t.Fatalf("created forums = %v, want [Simulation]", created)
	}
	if model.GetSetting(db, forumAutoCreateCheckKey("p1")) != "" {
		t.Fatal("needs-check mark left behind after the forum was created")
	}
	if forums := forumIDSByTaskType(t, db); forums["tt-anim"] != "f-anim" || forums["tt-comp"] != "f-comp" || forums["tt-sim"] != "new-Simulation" {
		t.Fatalf("saved forums = %v", forums)
	}
}

// A page rendered before the Task Type arrived carries no row for it, so the
// press cannot fill it. That press must say so instead of reporting success.
func TestForumAutoCreateReportsTaskTypeTheSubmittedPageDidNotCarry(t *testing.T) {
	stubForumLookups(t, nil)
	stubForumTaskTypeList(t, savedTaskTypesPlus("tt-sim", "Simulation")...)
	db := newForumPageDB(t)
	if w := forumPost(t, db, completeForumForm()); w.Code != http.StatusSeeOther {
		t.Fatalf("seed save status = %d: %s", w.Code, w.Body.String())
	}
	stubNoExistingForums(t)
	var created []string
	stubForumCreate(t, &created)
	model.SetSetting(db, forumAutoCreateCheckKey("p1"), "新タスクタイプのフォーラムがありません")

	form := url.Values{"project": {"p1"}, "guild_id": {"g1"}, "action": {"create_forums"}}
	form["tt_id"], form["tt_name"], form["tt_forum"] = []string{"tt-anim", "tt-comp"}, []string{"Animation", "Compositing"}, []string{"f-anim", "f-comp"}
	form["tt_create"] = []string{"tt-anim", "tt-comp"}
	w := forumPost(t, db, form)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 instead of a success redirect: %s", w.Code, w.Body.String())
	}
	if len(created) != 0 {
		t.Fatalf("created forums = %v, want none", created)
	}
	if !strings.Contains(w.Body.String(), "Simulation") {
		t.Fatalf("the page does not name the Task Type without a forum: %s", w.Body.String())
	}
	if model.GetSetting(db, forumAutoCreateCheckKey("p1")) == "" {
		t.Fatal("needs-check mark was cleared although a Task Type still has no forum")
	}
}

// A form that carries only some rows must not drop the routes it did not carry.
func TestForumAutoCreateKeepsSavedRoutesTheFormDidNotCarry(t *testing.T) {
	stubForumLookups(t, nil)
	stubForumTaskTypeList(t, savedTaskTypesPlus("tt-sim", "Simulation")...)
	db := newForumPageDB(t)
	if w := forumPost(t, db, completeForumForm()); w.Code != http.StatusSeeOther {
		t.Fatalf("seed save status = %d: %s", w.Code, w.Body.String())
	}
	stubNoExistingForums(t)
	var created []string
	stubForumCreate(t, &created)

	form := url.Values{"project": {"p1"}, "guild_id": {"g1"}, "action": {"create_forums"}}
	form["tt_id"], form["tt_name"], form["tt_forum"] = []string{"tt-sim"}, []string{"Simulation"}, []string{""}
	form["tt_create"] = []string{"tt-sim"}
	w := forumPost(t, db, form)
	if w.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, body: %s", w.Code, w.Body.String())
	}
	if strings.Join(created, ",") != "Simulation" {
		t.Fatalf("created forums = %v, want [Simulation]", created)
	}
	if forums := forumIDSByTaskType(t, db); forums["tt-anim"] != "f-anim" || forums["tt-comp"] != "f-comp" || forums["tt-sim"] != "new-Simulation" {
		t.Fatalf("saved forums = %v", forums)
	}
}

// The automatic first run and callers that post no form carry no rows at all;
// they still get the missing routes from the Kitsu Task Type list, and the
// Task Types that already have a forum keep it.
func TestForumAutoCreateFillsMissingRoutesFromKitsuWhenTheFormCarriesNoRows(t *testing.T) {
	stubForumLookups(t, nil)
	stubForumTaskTypeList(t, savedTaskTypesPlus("tt-sim", "Simulation")...)
	db := newForumPageDB(t)
	if w := forumPost(t, db, completeForumForm()); w.Code != http.StatusSeeOther {
		t.Fatalf("seed save status = %d: %s", w.Code, w.Body.String())
	}
	stubNoExistingForums(t)
	var created []string
	stubForumCreate(t, &created)

	form := url.Values{"project": {"p1"}, "guild_id": {"g1"}, "action": {"create_forums"}}
	w := forumPost(t, db, form)
	if w.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, body: %s", w.Code, w.Body.String())
	}
	if strings.Join(created, ",") != "Simulation" {
		t.Fatalf("created forums = %v, want only the missing [Simulation]", created)
	}
	if forums := forumIDSByTaskType(t, db); forums["tt-anim"] != "f-anim" || forums["tt-comp"] != "f-comp" || forums["tt-sim"] != "new-Simulation" {
		t.Fatalf("saved forums = %v", forums)
	}
}
