package setup

import (
	"net/http"
	"net/url"
	"reflect"
	"testing"

	"app/src/api/kitsu"
	"app/src/model"
	"gorm.io/gorm"
)

func TestForumRoleTagEmojisSplitsConceptAndEntityKinds(t *testing.T) {
	statuses := []kitsu.TaskStatus{
		{ID: "s-done", Name: "Done", Color: "#27ae60"},
		{ID: "s-approved", Name: "Approved", Color: "#3273dc"},
	}
	both := []model.ProductionForumStatusRole{
		{StatusName: "Done", Role: model.ForumRoleDone},
		{StatusName: "Approved", Role: model.ForumRoleDone},
	}
	if got := forumRoleTagEmojis(both, statuses, false); !reflect.DeepEqual(got, map[string]string{model.ForumRoleDone: "🟢"}) {
		t.Fatalf("entity forum done emoji = %v, want the DONE color", got)
	}
	if got := forumRoleTagEmojis(both, statuses, true); !reflect.DeepEqual(got, map[string]string{model.ForumRoleDone: "🔵"}) {
		t.Fatalf("concept forum done emoji = %v, want the APPROVED color", got)
	}

	// A role with no mapped status of the forum's kind keeps the first mapped
	// status of the role, the behavior single-kind productions always had.
	conceptOnly := []model.ProductionForumStatusRole{{StatusName: "Approved", Role: model.ForumRoleDone}}
	if got := forumRoleTagEmojis(conceptOnly, statuses, false); !reflect.DeepEqual(got, map[string]string{model.ForumRoleDone: "🔵"}) {
		t.Fatalf("entity forum fallback emoji = %v, want the mapped APPROVED color", got)
	}
}

func TestForumAutoCreateTagsConceptForumFromConceptStatuses(t *testing.T) {
	stubForumLookups(t, nil)
	stubNoExistingForums(t)
	oldTypes := forumTaskTypeLister
	t.Cleanup(func() { forumTaskTypeLister = oldTypes })
	forumTaskTypeLister = func(*gorm.DB, string) []kitsu.TaskType {
		return []kitsu.TaskType{
			{ID: "tt-anim", Name: "Animation"},
			{ID: "tt-concept", Name: "Concept", ForEntity: "concept"},
		}
	}
	oldStatuses := forumStatusLister
	t.Cleanup(func() { forumStatusLister = oldStatuses })
	forumStatusLister = func(*gorm.DB) ([]kitsu.TaskStatus, error) {
		return []kitsu.TaskStatus{
			{ID: "s-wfa", Name: "Waiting For Approval", Color: "#f5a623"},
			{ID: "s-retake", Name: "Retake", Color: "#ff3860"},
			{ID: "s-done", Name: "Done", Color: "#27ae60"},
			{ID: "s-approved", Name: "Approved", Color: "#3273dc"},
			{ID: "s-wip", Name: "Work In Progress", ShortName: "WIP", Color: "#3273dc"},
		}, nil
	}
	createdTags := map[string][]forumAutoTag{}
	oldCreate := forumCreateChannel
	t.Cleanup(func() { forumCreateChannel = oldCreate })
	forumCreateChannel = func(guildID, parentID, name string, tags []forumAutoTag, botToken string) (forumChannelInfo, error) {
		createdTags[name] = tags
		forum := forumChannelInfo{ID: "new-" + name, Name: name}
		for _, tag := range tags {
			forum.Tags = append(forum.Tags, forumTagInfo{ID: "newtag-" + name + "-" + tag.Name, Name: tag.Name})
		}
		return forum, nil
	}
	db := newForumPageDB(t)

	form := url.Values{"project": {"p1"}, "mode": {"forum"}, "guild_id": {"g1"}, "action": {"create_forums"}}
	form["tt_id"], form["tt_name"], form["tt_forum"] = []string{"tt-anim", "tt-concept"}, []string{"Animation", "Concept"}, []string{"", ""}
	form["tt_create"] = []string{"tt-anim", "tt-concept"}
	form["st_id"] = []string{"s-wfa", "s-retake", "s-done", "s-approved", "s-wip"}
	form["st_name"] = []string{"Waiting For Approval", "Retake", "Done", "Approved", "Work In Progress"}
	form["st_role"] = []string{"wfa", "retake", "done", "done", "wip"}
	w := forumPost(t, db, form)
	if w.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, body: %s", w.Code, w.Body.String())
	}
	wantDone := map[string]string{"Animation": "🟢", "Concept": "🔵"}
	for forumName, wantEmoji := range wantDone {
		tags := createdTags[forumName]
		if len(tags) != 4 {
			t.Fatalf("forum %s tags = %+v, want the four role tags", forumName, tags)
		}
		for _, tag := range tags {
			if tag.Name == "DONE" && tag.Emoji != wantEmoji {
				t.Fatalf("forum %s DONE emoji = %q, want %q", forumName, tag.Emoji, wantEmoji)
			}
		}
	}
}
