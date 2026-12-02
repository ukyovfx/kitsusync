package main

import (
	"app/src/api/kitsu"
	"app/src/utils/config"
	"context"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"time"
	"testing"

	"app/src/utils/request"
)

func configureMainTestOrigin(t *testing.T, raw string) {
	t.Helper()
	if err := request.ConfigureVerifiedOrigin(request.VerifiedOrigin{BaseURL: raw, PinnedIPs: []netip.Addr{netip.MustParseAddr("127.0.0.1")}}); err != nil {
		t.Fatal(err)
	}
}

// forumBKitsuMock serves the metadata endpoints plus per-project tasks and
// per-task comments, counting the comment reads.
func forumBKitsuMock(t *testing.T, tasksByProject map[string]string, commentStatus func(taskID string) (int, string), commentReads *int) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		path := r.URL.Path
		switch {
		case path == "/api/data/task-status/":
			_, _ = w.Write([]byte(`[{"id":"ts1","short_name":"WFA"}]`))
		case path == "/api/data/entities/":
			if pid := r.URL.Query().Get("project_id"); pid != "" {
				_, _ = w.Write([]byte(`[{"id":"entity-1","entity_type_id":"et1","project_id":"` + pid + `"}]`))
			} else {
				_, _ = w.Write([]byte(`[{"id":"entity-1","entity_type_id":"et1","project_id":"p1"}]`))
			}
		case path == "/api/data/entity-types/":
			_, _ = w.Write([]byte(`[{"id":"et1"}]`))
		case path == "/api/data/projects/", path == "/api/data/projects/open":
			ids := make([]string, 0, len(tasksByProject))
			for id := range tasksByProject {
				ids = append(ids, `{"id":"`+id+`","name":"Production"}`)
			}
			_, _ = w.Write([]byte("[" + strings.Join(ids, ",") + "]"))
		case path == "/api/data/task-types/":
			_, _ = w.Write([]byte(`[{"id":"tt1","name":"Animation"},{"id":"tt-lay","name":"Layout"},{"id":"tt-comp","name":"Compositing"}]`))
		case path == "/api/data/persons/":
			_, _ = w.Write([]byte(`[{"id":"person-1","full_name":"Artist A"}]`))
		case strings.HasPrefix(path, "/api/data/projects/") && strings.HasSuffix(path, "/tasks"):
			id := strings.TrimSuffix(strings.TrimPrefix(path, "/api/data/projects/"), "/tasks")
			body, ok := tasksByProject[id]
			if !ok || body == "" {
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"message":"Forbidden"}`))
				return
			}
			_, _ = w.Write([]byte(body))
		case strings.HasPrefix(path, "/api/data/tasks/") && strings.HasSuffix(path, "/comments"):
			*commentReads++
			taskID := strings.TrimSuffix(strings.TrimPrefix(path, "/api/data/tasks/"), "/comments")
			status, body := commentStatus(taskID)
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
		default:
			t.Errorf("unexpected request: %s %s", r.Method, path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Setenv("KITSU_API_BASE_URL", server.URL+"/api/")
	t.Setenv("KitsuJWTToken", "test-token")
	configureMainTestOrigin(t, server.URL)
	replaceTaskCommentCache("", map[string]cachedTaskComments{})
	t.Cleanup(func() { replaceTaskCommentCache("", map[string]cachedTaskComments{}) })
	return server
}

const forumBTaskWithComment = `[{"id":"task-1","updated_at":"2026-08-07T00:00:00","entity_id":"entity-1","task_type_id":"tt1","task_status_id":"ts1","project_id":"p1","assignees":["person-1"],"last_comment_date":"2026-08-07T00:00:00"}]`

func forumBConfig() config.Config {
	var conf config.Config
	conf.Threads = 1
	return conf
}

func TestMakeKitsuResponseContinuesWhenTaskCommentsFail(t *testing.T) {
	reads := 0
	forumBKitsuMock(t, map[string]string{"p1": forumBTaskWithComment}, func(string) (int, string) {
		return http.StatusForbidden, `{"message":"Forbidden"}`
	}, &reads)

	payloads, _, err := MakeKitsuResponse(forumBConfig())
	if err != nil {
		t.Fatalf("a task comments 403 must not fail the whole poll, got error: %v", err)
	}
	if len(payloads) != 1 {
		t.Fatalf("expected 1 payload, got %d", len(payloads))
	}
	if !payloads[0].CommentsUnavailable {
		t.Fatal("payload must be flagged CommentsUnavailable when its comments read fails")
	}
	if payloads[0].Task.ID != "task-1" || payloads[0].TaskStatus.ShortName != "WFA" || len(payloads[0].Assignees) != 1 {
		t.Fatalf("task data must survive a comments fetch failure: %+v", payloads[0])
	}
}

// A task older than ignoreMessagesDaysOld is not notified on, but it must still
// be baselined: otherwise forum mode later treats it as new and posts it.
func TestMakeKitsuResponseBaselinesTasksOlderThanTheAgeFilter(t *testing.T) {
	reads := 0
	oldTask := `[{"id":"task-old","updated_at":"2020-01-01T00:00:00","entity_id":"entity-1","task_type_id":"tt1","task_status_id":"ts1","project_id":"p1","assignees":["person-1"],"last_comment_date":"2020-01-01T00:00:00"}]`
	forumBKitsuMock(t, map[string]string{"p1": oldTask}, func(string) (int, string) {
		return http.StatusOK, `[]`
	}, &reads)
	conf := forumBConfig()
	conf.IgnoreMessagesDaysOld = 5

	notifiable, baseline, err := MakeKitsuResponse(conf)
	if err != nil {
		t.Fatalf("poll: %v", err)
	}
	if len(notifiable) != 0 {
		t.Fatalf("an old task must not be notified on, got %d payloads", len(notifiable))
	}
	if len(baseline) != 1 || baseline[0].Task.ID != "task-old" || baseline[0].Task.TaskTypeID != "tt1" {
		t.Fatalf("an old task must still reach the baseline, got %+v", baseline)
	}
	// The forum poll and the handoff watcher read these fields, so an old task
	// must carry them too.
	old := baseline[0]
	if old.Project.Project.ID != "p1" || old.TaskType.TaskType.ID != "tt1" || old.Entity.Entity.ID != "entity-1" || old.TaskStatus.TaskStatus.ID != "ts1" || len(old.Assignees) != 1 {
		t.Fatalf("an old task must be enriched like any other task: project=%q taskType=%q entity=%q status=%q assignees=%d",
			old.Project.Project.ID, old.TaskType.TaskType.ID, old.Entity.Entity.ID, old.TaskStatus.TaskStatus.ID, len(old.Assignees))
	}
}

func TestMakeKitsuResponseReadsCommentsOnlyWhenLastCommentDateMoves(t *testing.T) {
	reads := 0
	forumBKitsuMock(t, map[string]string{"p1": forumBTaskWithComment}, func(string) (int, string) {
		return http.StatusOK, `[{"id":"c1","object_id":"task-1","person_id":"person-1","text":"hello @Artist A","created_at":"2026-08-07T00:00:00","updated_at":"2026-08-07T00:00:00","mentions":["person-1"]}]`
	}, &reads)

	first, _, err := MakeKitsuResponse(forumBConfig())
	if err != nil || len(first) != 1 {
		t.Fatalf("first poll: %v, %d payloads", err, len(first))
	}
	if first[0].CommentsUnavailable || first[0].LatestComment.Comment.ID != "c1" || first[0].LatestComment.Author.ID != "person-1" {
		t.Fatalf("first poll must carry the latest comment: %+v", first[0].LatestComment)
	}
	if got := first[0].LatestComment.Comment.Mentions; len(got) != 1 || got[0] != "person-1" {
		t.Fatalf("comment mentions must be decoded, got %v", got)
	}
	second, _, err := MakeKitsuResponse(forumBConfig())
	if err != nil || len(second) != 1 {
		t.Fatalf("second poll: %v, %d payloads", err, len(second))
	}
	if reads != 1 {
		t.Fatalf("unchanged last_comment_date must not re-read comments, got %d reads", reads)
	}
	if second[0].LatestComment.Comment.ID != "c1" {
		t.Fatalf("cached comment must still reach the payload: %+v", second[0].LatestComment)
	}
}

func TestMakeKitsuResponseSkipsOnlyTheFailedProject(t *testing.T) {
	reads := 0
	forumBKitsuMock(t, map[string]string{"p1": forumBTaskWithComment, "p2": ""}, func(string) (int, string) {
		return http.StatusOK, `[]`
	}, &reads)

	payloads, _, err := MakeKitsuResponse(forumBConfig())
	if err != nil {
		t.Fatalf("one failed project must not fail the poll: %v", err)
	}
	if len(payloads) != 1 || payloads[0].Task.ID != "task-1" {
		t.Fatalf("tasks of the healthy project must still arrive, got %d payloads", len(payloads))
	}
	if _, failed := lastPollFailedProjects["p2"]; !failed {
		t.Fatal("failed project must be recorded so the liveness monitor skips it")
	}
}

func TestMakeKitsuResponseFailsWhenEveryProjectFails(t *testing.T) {
	reads := 0
	forumBKitsuMock(t, map[string]string{"p1": ""}, func(string) (int, string) { return http.StatusOK, `[]` }, &reads)
	if _, _, err := MakeKitsuResponse(forumBConfig()); err == nil {
		t.Fatal("poll must fail when every project read fails")
	}
}


func TestTaskCommentCacheDoesNotCrossConnections(t *testing.T) {
	reads := 0
	forumBKitsuMock(t, map[string]string{"p1": forumBTaskWithComment}, func(string) (int, string) {
		return http.StatusOK, `[{"id":"c1","object_id":"task-1","person_id":"person-1","text":"hi","created_at":"2026-08-07T00:00:00","updated_at":"2026-08-07T00:00:00"}]`
	}, &reads)

	if _, _, err := MakeKitsuResponse(forumBConfig()); err != nil {
		t.Fatal(err)
	}
	if _, _, err := MakeKitsuResponse(forumBConfig()); err != nil {
		t.Fatal(err)
	}
	if reads != 1 {
		t.Fatalf("same connection must reuse the cache, got %d reads", reads)
	}
	// A different token is a different connection: the task has the same ID and
	// last_comment_date there, yet its comments must be read again.
	t.Setenv("KitsuJWTToken", "another-token")
	if _, _, err := MakeKitsuResponse(forumBConfig()); err != nil {
		t.Fatal(err)
	}
	if reads != 2 {
		t.Fatalf("a switched connection must not reuse the previous cache, got %d reads", reads)
	}
}

func TestFetchProjectTasksIsBoundedAndKeepsOrder(t *testing.T) {
	var inFlight, peak int32
	var mu sync.Mutex
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		inFlight++
		if inFlight > peak {
			peak = inFlight
		}
		mu.Unlock()
		time.Sleep(40 * time.Millisecond)
		mu.Lock()
		inFlight--
		mu.Unlock()
		// Fixed bodies looked up by project ID: nothing taken from the request is
		// echoed into the response.
		id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/data/projects/"), "/tasks")
		bodies := map[string]string{
			"a": `[{"id":"task-a","project_id":"a"}]`, "b": `[{"id":"task-b","project_id":"b"}]`,
			"c": `[{"id":"task-c","project_id":"c"}]`, "d": `[{"id":"task-d","project_id":"d"}]`,
			"e": `[{"id":"task-e","project_id":"e"}]`, "f": `[{"id":"task-f","project_id":"f"}]`,
		}
		w.Header().Set("Content-Type", "application/json")
		if body, ok := bodies[id]; ok {
			_, _ = w.Write([]byte(body))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()
	t.Setenv("KITSU_API_BASE_URL", server.URL+"/api/")
	t.Setenv("KitsuJWTToken", "test-token")
	configureMainTestOrigin(t, server.URL)

	projects := []kitsu.Project{{ID: "a"}, {ID: "b"}, {ID: "c"}, {ID: "d"}, {ID: "e"}, {ID: "f"}}
	results := fetchProjectTasks(context.Background(), projects, 2)
	mu.Lock()
	gotPeak := peak
	mu.Unlock()
	if gotPeak > 2 {
		t.Fatalf("at most 2 reads may be in flight, saw %d", gotPeak)
	}
	if gotPeak < 2 {
		t.Fatalf("reads must actually run in parallel, peak was %d", gotPeak)
	}
	for i, project := range projects {
		if results[i].err != nil || len(results[i].tasks) != 1 || results[i].tasks[0].ProjectID != project.ID {
			t.Fatalf("result %d out of order or failed: %+v", i, results[i])
		}
	}
	if got := fetchProjectTasks(context.Background(), projects[:1], 0); len(got) != 1 || got[0].err != nil {
		t.Fatalf("a limit below 1 must still read, got %+v", got)
	}
}

func TestMakeKitsuResponseFetchesEntitiesOnlyForRegisteredOpenProjects(t *testing.T) {
	var mu sync.Mutex
	requestedPaths := []string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requestedPaths = append(requestedPaths, r.URL.RequestURI())
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/data/projects/open":
			_, _ = w.Write([]byte(`[{"id":"p-reg","name":"Registered Open"},{"id":"p-unreg","name":"Unregistered Open"}]`))
		case "/api/data/projects/p-reg/tasks":
			_, _ = w.Write([]byte(`[{"id":"task-1","updated_at":"2026-08-07T00:00:00","entity_id":"ent-reg","task_type_id":"tt1","task_status_id":"ts1","project_id":"p-reg"}]`))
		case "/api/data/entities/":
			_, _ = w.Write([]byte(`[{"id":"ent-reg","name":"SH010","entity_type_id":"et1","project_id":"p-reg"}]`))
		case "/api/data/task-status/":
			_, _ = w.Write([]byte(`[{"id":"ts1","name":"Waiting For Approval"}]`))
		case "/api/data/entity-types/":
			_, _ = w.Write([]byte(`[{"id":"et1","name":"Shot"}]`))
		case "/api/data/task-types/":
			_, _ = w.Write([]byte(`[{"id":"tt1","name":"Animation"}]`))
		case "/api/data/persons/":
			_, _ = w.Write([]byte(`[{"id":"person-1","full_name":"Artist A"}]`))
		case "/api/data/tasks/task-1/comments":
			_, _ = w.Write([]byte(`[]`))
		default:
			t.Errorf("unexpected request path: %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)
	t.Setenv("KITSU_API_BASE_URL", server.URL+"/api/")
	t.Setenv("KitsuJWTToken", "test-token")
	configureMainTestOrigin(t, server.URL)
	replaceTaskCommentCache("", map[string]cachedTaskComments{})
	t.Cleanup(func() { replaceTaskCommentCache("", map[string]cachedTaskComments{}) })

	ctx := withRegisteredProjectIDs(context.Background(), map[string]struct{}{"p-reg": {}})
	notifiable, baseline, err := MakeKitsuResponseContext(ctx, forumBConfig())
	if err != nil {
		t.Fatalf("MakeKitsuResponseContext: %v", err)
	}
	if len(notifiable) != 1 || len(baseline) != 1 {
		t.Fatalf("got notifiable=%d baseline=%d, want 1 and 1", len(notifiable), len(baseline))
	}
	if baseline[0].Entity.Entity.ID != "ent-reg" {
		t.Fatalf("entity = %+v, want ent-reg", baseline[0].Entity.Entity)
	}
	for _, p := range requestedPaths {
		if p == "/api/data/entities/" || p == "/api/data/projects/" || strings.Contains(p, "p-unreg") {
			t.Fatalf("must not fetch global entities/projects or unregistered project, saw %q", p)
		}
		if strings.HasPrefix(p, "/api/data/entities/") && !strings.Contains(p, "project_id=p-reg") {
			t.Fatalf("entities fetch must be scoped to the registered project, saw %q", p)
		}
	}
}
