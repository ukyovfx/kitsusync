package forum

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"app/src/model"
)

func TestExecutorCreateThreadRetriesOnceWithoutTagsOn400(t *testing.T) {
	db := newForumDB(t)
	seedForumSettings(t, db)
	seedForumTask(t, db, "", "s-wfa")
	executor, fake := newExecutor(t, db)

	calls := 0
	fake.respond = func(r *http.Request) (int, string) {
		calls++
		body := fake.requests[len(fake.requests)-1].Body
		if _, hasTags := body["applied_tags"]; hasTags {
			return http.StatusBadRequest, `{"code":50035,"message":"Invalid Form Body (applied_tags)"}`
		}
		return http.StatusCreated, `{"id":"thread-tagless-1"}`
	}

	payload, _ := json.Marshal(model.ForumCreateThreadPayload{
		ForumID:        "forum-1",
		Name:           "SH010 Animation",
		Role:           model.ForumRoleWFA,
		ArchiveMinutes: model.ForumArchiveOtherMinutes,
		Card:           json.RawMessage(`{"embeds":[{"title":"SH010 Animation"}]}`),
	})
	row := enqueue(t, db, model.ForumOutbox{
		TaskID:    "task-1",
		Kind:      model.ForumOutboxCreateThread,
		DedupeKey: model.ForumCreateThreadDedupeKey("task-1", 0),
		Payload:   string(payload),
		State:     model.ForumOutboxPending,
		NotBefore: executor.Now(),
		CreatedAt: executor.Now(),
	})

	if _, err := executor.Drain(10); err != nil {
		t.Fatalf("Drain: %v", err)
	}
	if calls != 2 {
		t.Fatalf("discord calls = %d, want 2 (tagged 400 + tagless retry)", calls)
	}
	got, err := loadOutbox(db, row.ID)
	if err != nil {
		t.Fatalf("load row: %v", err)
	}
	if got.State != model.ForumOutboxDone {
		t.Fatalf("state = %q, want done after tagless retry", got.State)
	}
	task, err := model.FindForumTaskWithError(db, "task-1")
	if err != nil {
		t.Fatalf("load task: %v", err)
	}
	if task.ThreadID == nil || *task.ThreadID != "thread-tagless-1" {
		t.Fatalf("thread_id = %v, want thread-tagless-1", task.ThreadID)
	}
}

func TestExecutorRecreatesThreadAfterPrunedOutboxUsingLedgerTitleAndFreshCard(t *testing.T) {
	db := newForumDB(t)
	seedForumSettings(t, db)
	seedForumTask(t, db, "thread-deleted", "s-wfa")
	if err := db.Model(&model.ForumTask{}).Where("task_id = ?", "task-1").Update("title", "SQ010 SH020 Compositing").Error; err != nil {
		t.Fatalf("set title: %v", err)
	}
	executor, fake := newExecutor(t, db)
	renderedFresh := false
	executor.RenderCard = func(taskID string) (json.RawMessage, error) {
		renderedFresh = true
		return json.RawMessage(`{"embeds":[{"title":"Fresh Card for ` + taskID + `"}]}`), nil
	}

	fake.respond = func(r *http.Request) (int, string) {
		if strings.Contains(r.URL.Path, "/channels/thread-deleted/messages") {
			return http.StatusNotFound, `{"code":10003,"message":"Unknown Channel"}`
		}
		if strings.Contains(r.URL.Path, "/channels/forum-1/threads") {
			return http.StatusCreated, `{"id":"thread-recreated-1"}`
		}
		return http.StatusOK, `{}`
	}

	// Intentionally NO prior create_thread outbox row (simulating 30-day pruning).
	payload, _ := json.Marshal(model.ForumPostMessagePayload{Intent: model.ForumIntentStatusWFA})
	enqueue(t, db, model.ForumOutbox{
		TaskID:    "task-1",
		Kind:      model.ForumOutboxPostMessage,
		DedupeKey: "post:after-prune",
		Payload:   string(payload),
		State:     model.ForumOutboxPending,
		NotBefore: executor.Now(),
		CreatedAt: executor.Now(),
	})

	if _, err := executor.Drain(10); err != nil {
		t.Fatalf("Drain: %v", err)
	}
	if !renderedFresh {
		t.Fatal("expected executor.RenderCard to be called for replacement thread")
	}

	var replacement model.ForumOutbox
	if err := db.Where("task_id = ? AND kind = ? AND dedupe_key = ?", "task-1", model.ForumOutboxCreateThread, model.ForumCreateThreadDedupeKey("task-1", 1)).First(&replacement).Error; err != nil {
		t.Fatalf("replacement create row not found: %v", err)
	}
	if replacement.State != model.ForumOutboxDone {
		t.Fatalf("replacement state = %q, want done", replacement.State)
	}
	var createPayload model.ForumCreateThreadPayload
	if err := json.Unmarshal([]byte(replacement.Payload), &createPayload); err != nil {
		t.Fatalf("unmarshal replacement payload: %v", err)
	}
	if createPayload.Name != "SQ010 SH020 Compositing" {
		t.Fatalf("replacement name = %q, want %q", createPayload.Name, "SQ010 SH020 Compositing")
	}
	if !strings.Contains(string(createPayload.Card), "Fresh Card for task-1") {
		t.Fatalf("replacement card = %s, want fresh rendered card", string(createPayload.Card))
	}
	task, err := model.FindForumTaskWithError(db, "task-1")
	if err != nil {
		t.Fatalf("load task: %v", err)
	}
	if task.ThreadID == nil || *task.ThreadID != "thread-recreated-1" {
		t.Fatalf("recreated thread_id = %v, want thread-recreated-1", task.ThreadID)
	}
}
