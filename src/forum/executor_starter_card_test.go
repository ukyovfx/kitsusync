package forum

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"app/src/api/discord"
	"app/src/model"
)

// patchesTo returns the PATCH requests the fake recorded, path-filtered.
func patchesTo(fake *fakeDiscord, path string) []recordedRequest {
	var patches []recordedRequest
	for _, request := range fake.snapshot() {
		if request.Method == http.MethodPatch && request.Path == path {
			patches = append(patches, request)
		}
	}
	return patches
}

// enqueuePostMessageRow queues one post_message row with the given payload.
func enqueuePostMessageRow(t *testing.T, executor Executor, dedupeKey string, payload model.ForumPostMessagePayload) model.ForumOutbox {
	t.Helper()
	encoded, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	return enqueue(t, executor.DB, model.ForumOutbox{
		TaskID:    "task-1",
		Kind:      model.ForumOutboxPostMessage,
		DedupeKey: dedupeKey,
		Payload:   string(encoded),
		State:     model.ForumOutboxPending,
		NotBefore: executor.Now(),
		CreatedAt: executor.Now(),
	})
}

func firstEmbedDescription(t *testing.T, body map[string]any) string {
	t.Helper()
	embeds, _ := body["embeds"].([]any)
	if len(embeds) == 0 {
		t.Fatalf("no embeds in %+v", body)
	}
	embed, _ := embeds[0].(map[string]any)
	description, _ := embed["description"].(string)
	return description
}

// The forum list preview reads the thread starter, so a status signal posted to
// an existing thread must also rewrite the starter to the latest card. The
// signal message itself stays, and the starter keeps the task marker while the
// send marker stays on the signal, so the edit cannot be read back as a send.
func TestExecutorMirrorsTheLatestSignalOntoTheStarterCard(t *testing.T) {
	db := newForumDB(t)
	seedForumSettings(t, db)
	seedForumTask(t, db, "thread-1", "s-wfa")
	executor, fake := newExecutor(t, db)
	row := enqueuePostMessageRow(t, executor, "post:starter-mirror", model.ForumPostMessagePayload{Intent: model.ForumIntentStatusWFA})

	if _, err := executor.Drain(10); err != nil {
		t.Fatalf("Drain: %v", err)
	}
	posts := postsTo(fake, "/channels/thread-1/messages")
	if len(posts) != 1 {
		t.Fatalf("signal posts = %d, want the signal message alone: %+v", len(posts), posts)
	}
	patches := patchesTo(fake, "/channels/thread-1/messages/thread-1")
	if len(patches) != 1 {
		t.Fatalf("starter edits = %d, want 1: %+v", len(patches), patches)
	}
	if content, _ := patches[0].Body["content"].(string); content != "" {
		t.Fatalf("starter content = %q, want the card without a mention line", content)
	}
	if want, got := firstEmbedDescription(t, posts[0].Body), firstEmbedDescription(t, patches[0].Body); got != want {
		t.Fatalf("starter description = %q, want the signal card %q", got, want)
	}
	for _, want := range []string{"### 👀 WFA", "https://kitsu.example/tasks/task-1", "ステータス：wfa"} {
		if !strings.Contains(firstEmbedDescription(t, patches[0].Body), want) {
			t.Fatalf("starter card missing %q: %q", want, firstEmbedDescription(t, patches[0].Body))
		}
	}
	footer := firstEmbedFooter(t, patches[0].Body)
	assertNoVisibleMarker(t, patches[0].Body, "kitsusync-task:")
	stamped := discord.ForumMessage{Embeds: []discord.Embed{{Footer: discord.EmbedFooter{Text: footer}}}}
	if !discord.ForumMessageHasMarker(stamped, discord.ForumTaskMarker("task-1")) {
		t.Fatalf("starter footer = %q, want the hidden task marker", footer)
	}
	if discord.ForumMessageHasMarker(stamped, discord.ForumSendMarker(row.ID)) {
		t.Fatalf("starter footer carries the send marker %q; a retry would read the edit as its own send", footer)
	}
}

// A failed starter edit is non-fatal: the signal still reaches the thread
// exactly once and the row finishes, without a second post or a retry.
func TestExecutorStarterEditFailureStillPostsTheSignalOnce(t *testing.T) {
	db := newForumDB(t)
	seedForumSettings(t, db)
	seedForumTask(t, db, "thread-1", "s-wfa")
	executor, fake := newExecutor(t, db)
	fake.respond = func(r *http.Request) (int, string) {
		switch {
		case r.Method == http.MethodPatch:
			return http.StatusInternalServerError, `{"code":0,"message":"edit failed"}`
		case r.Method == http.MethodPost && r.URL.Path == "/channels/thread-1/messages":
			return http.StatusOK, `{"id":"msg-1","channel_id":"thread-1"}`
		}
		return http.StatusNotFound, `{"code":10003,"message":"Unknown Channel"}`
	}
	row := enqueuePostMessageRow(t, executor, "post:starter-edit-failure", model.ForumPostMessagePayload{Intent: model.ForumIntentStatusRetake})

	if _, err := executor.Drain(10); err != nil {
		t.Fatalf("Drain: %v", err)
	}
	if posts := postsTo(fake, "/channels/thread-1/messages"); len(posts) != 1 {
		t.Fatalf("signal posts = %d, want 1", len(posts))
	}
	if patches := patchesTo(fake, "/channels/thread-1/messages/thread-1"); len(patches) != 1 {
		t.Fatalf("starter edits = %d, want the single failed attempt", len(patches))
	}
	got, err := loadOutbox(db, row.ID)
	if err != nil {
		t.Fatalf("load row: %v", err)
	}
	if got.State != model.ForumOutboxDone {
		t.Fatalf("row state = %q, want done: a failed starter edit must not retry the signal", got.State)
	}
}

// The creation path is untouched: the starter already is the signal after the
// single-post fix, so the same transition is neither edited nor posted twice.
func TestExecutorCreationDoesNotEditOrDoublePost(t *testing.T) {
	db := newForumDB(t)
	seedForumSettings(t, db)
	seedForumTask(t, db, "", "s-wfa")
	executor, fake := newExecutor(t, db)
	enqueueCreateThreadRow(t, executor, 0)

	if _, err := executor.Drain(10); err != nil {
		t.Fatalf("Drain: %v", err)
	}
	requests := fake.snapshot()
	if len(requests) != 1 {
		t.Fatalf("requests = %d, want the thread creation alone: %+v", len(requests), requests)
	}
	for _, request := range requests {
		if request.Method == http.MethodPatch || strings.HasSuffix(request.Path, "/messages") {
			t.Fatalf("creation also sent %+v", request)
		}
	}
}

// Only status signals carry the status a preview should show; a comment signal
// leaves the starter alone.
func TestExecutorCommentSignalDoesNotTouchTheStarterCard(t *testing.T) {
	db := newForumDB(t)
	seedForumSettings(t, db)
	seedForumTask(t, db, "thread-1", "s-wfa")
	executor, fake := newExecutor(t, db)
	enqueuePostMessageRow(t, executor, "post:starter-comment", model.ForumPostMessagePayload{Intent: model.ForumIntentComment, Quote: "パーティクルを追加しました"})

	if _, err := executor.Drain(10); err != nil {
		t.Fatalf("Drain: %v", err)
	}
	if posts := postsTo(fake, "/channels/thread-1/messages"); len(posts) != 1 {
		t.Fatalf("signal posts = %d, want 1", len(posts))
	}
	for _, request := range fake.snapshot() {
		if request.Method == http.MethodPatch {
			t.Fatalf("a comment signal edited the starter: %+v", request)
		}
	}
}
