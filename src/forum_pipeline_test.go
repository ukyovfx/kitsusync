package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"app/src/api/discord"
	"app/src/api/kitsu"
	"app/src/model"
	"app/src/utils/config"
)

type forumPipelineRequest struct {
	Method string
	Path   string
	Body   string
}

// forumPipelineDiscord is a minimal Discord fake that records every request.
type forumPipelineDiscord struct {
	mu       sync.Mutex
	requests []forumPipelineRequest
}

func (f *forumPipelineDiscord) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	f.requests = append(f.requests, forumPipelineRequest{Method: r.Method, Path: r.URL.Path, Body: string(body)})
	f.mu.Unlock()
	switch {
	case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/threads"):
		_, _ = w.Write([]byte(`{"id":"thread-1","parent_id":"forum-1"}`))
	case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/messages"):
		_, _ = w.Write([]byte(`{"id":"msg-1","channel_id":"thread-1"}`))
	case r.Method == http.MethodGet:
		_, _ = w.Write([]byte(`{"id":"thread-1","applied_tags":[],"thread_metadata":{"archived":false,"auto_archive_duration":10080}}`))
	case r.Method == http.MethodPatch:
		w.WriteHeader(http.StatusNoContent)
	default:
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"code":10003,"message":"Unknown Channel"}`))
	}
}

func (f *forumPipelineDiscord) posts(pathSuffix string) []forumPipelineRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []forumPipelineRequest
	for _, request := range f.requests {
		if request.Method == http.MethodPost && strings.HasSuffix(request.Path, pathSuffix) {
			out = append(out, request)
		}
	}
	return out
}

// The forum path end to end through runForumPoll: a baseline poll posts
// nothing, a later status change opens exactly one thread and one mention
// message, and polling the same state again posts nothing more. The mention
// aggregation window is skipped by moving the pending rows into the past.
// RETAKE is used because its recipients (the assignees) resolve through the
// user map; WFA reviewers need live Kitsu and Discord guild reads.
func TestForumPollPipelinePostsMentionOnceAfterStatusChange(t *testing.T) {
	db := handoffNotifyDB(t, model.HandoffTimingMixed)
	if err := db.AutoMigrate(&model.StudioStatusPolicy{}, &model.NotificationDecision{}, &model.ForumDMChannel{}); err != nil {
		t.Fatal(err)
	}
	for _, policy := range []model.StudioStatusPolicy{
		{StatusID: "s-wip", StatusName: "Work In Progress", Nature: model.StatusNatureWIP},
		{StatusID: "s-wfa", StatusName: "Waiting For Approval", Nature: model.StatusNatureReview},
		{StatusID: "s-retake", StatusName: "Retake", Nature: model.StatusNatureRetake},
		{StatusID: "s-done", StatusName: "Done", Nature: model.StatusNatureDone},
	} {
		if err := db.Create(&policy).Error; err != nil {
			t.Fatal(err)
		}
	}

	fake := &forumPipelineDiscord{}
	server := httptest.NewServer(fake)
	previous := discord.SetDiscordBotAPIBase(server.URL)
	t.Cleanup(func() {
		discord.SetDiscordBotAPIBase(previous)
		server.Close()
	})
	stubHandoffIdentity(t, map[string]string{"person-comp": "222222222222222222"})

	conf := config.Config{TplPreset: "rich"}
	conf.Discord.BotToken = "pipeline-test-token"
	// A non-nil empty list skips the live status fetch; the policies above are
	// already in the database.
	statuses := []kitsu.TaskStatus{}

	wip := handoffReceiverPayload("person-comp")
	retake := handoffReceiverPayload("person-comp")
	retake.TaskStatus.TaskStatus.ID = "s-retake"
	retake.TaskStatus.TaskStatus.Name = "Retake"
	retake.Task.Task.TaskStatusID = "s-retake"

	// Poll 1: the first observation is a baseline and posts nothing.
	runForumPoll([]kitsu.MessagePayload{wip}, statuses, conf, db)
	if got := len(handoffOutboxRows(t, db)); got != 0 {
		t.Fatalf("baseline poll queued %d outbox rows, want 0", got)
	}
	if got := len(fake.posts("/threads")) + len(fake.posts("/messages")); got != 0 {
		t.Fatalf("baseline poll made %d Discord posts, want 0", got)
	}

	// Poll 2: the status change queues the thread and the mention message.
	runForumPoll([]kitsu.MessagePayload{retake}, statuses, conf, db)
	past := time.Now().Add(-time.Hour).UTC()
	if err := db.Model(&model.ForumOutbox{}).Where("state = ?", model.ForumOutboxPending).
		Updates(map[string]any{"not_before": past, "next_attempt_at": past}).Error; err != nil {
		t.Fatal(err)
	}

	// Poll 3 drains the now-due mention message; polls 4 and 5 change nothing.
	for poll := 3; poll <= 5; poll++ {
		runForumPoll([]kitsu.MessagePayload{retake}, statuses, conf, db)
		if got := len(fake.posts("/threads")); got != 1 {
			t.Fatalf("after poll %d: %d thread creations, want 1", poll, got)
		}
		messages := fake.posts("/channels/thread-1/messages")
		if len(messages) != 1 {
			t.Fatalf("after poll %d: %d messages to the thread, want 1", poll, len(messages))
		}
		// The creation card carries the ping, so the signal that follows keeps
		// its timeline entry without pinging the same assignee again.
		if card := fake.posts("/threads")[0].Body; !strings.Contains(card, `"users":["222222222222222222"]`) {
			t.Fatalf("thread creation card has no mention of the assignee: %s", card)
		}
		if !strings.Contains(messages[0].Body, `"content":""`) || !strings.Contains(messages[0].Body, `"allowed_mentions":{}`) {
			t.Fatalf("thread message repeats the creation card's ping: %s", messages[0].Body)
		}
	}

	postRows := 0
	for _, row := range handoffOutboxRows(t, db) {
		if row.Kind == model.ForumOutboxPostMessage {
			postRows++
			if row.State != model.ForumOutboxDone {
				t.Fatalf("post_message row %d is %q, want %q", row.ID, row.State, model.ForumOutboxDone)
			}
		}
	}
	if postRows != 1 {
		t.Fatalf("post_message rows = %d, want 1", postRows)
	}
}
