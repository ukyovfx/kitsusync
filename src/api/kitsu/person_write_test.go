package kitsu

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestUpdatePersonNameWithContextSendsPutAndExplicitEmptyLastName(t *testing.T) {
	var gotMethod, gotPath, gotAuth string
	var gotRaw map[string]interface{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod, gotPath, gotAuth = r.Method, r.URL.Path, r.Header.Get("Authorization")
		raw, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(raw, &gotRaw); err != nil {
			t.Errorf("request body is not valid JSON: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"person-1","first_name":"UKYOVFX","last_name":"","full_name":"UKYOVFX"}`))
	}))
	defer server.Close()
	t.Setenv("KITSU_API_BASE_URL", server.URL+"/api/")
	t.Setenv("KITSU_HOSTNAME", "")
	t.Setenv("KitsuJWTToken", "write-token")
	configureTestOrigin(t, server.URL)

	person, err := UpdatePersonNameWithContext(context.Background(), "person-1", "UKYOVFX", "")
	if err != nil {
		t.Fatalf("update person name: %v", err)
	}
	if person.ID != "person-1" || person.FirstName != "UKYOVFX" || person.LastName != "" {
		t.Fatalf("person = %+v", person)
	}
	if gotMethod != http.MethodPut || gotPath != "/api/data/persons/person-1" {
		t.Fatalf("request = %s %s", gotMethod, gotPath)
	}
	if gotAuth != "Bearer write-token" {
		t.Fatalf("auth = %q", gotAuth)
	}
	if gotFirst, ok := gotRaw["first_name"]; !ok || gotFirst != "UKYOVFX" {
		t.Fatalf("payload first_name = %#v", gotRaw)
	}
	if gotLast, ok := gotRaw["last_name"]; !ok || gotLast != "" {
		t.Fatalf("payload last_name must be explicitly present and empty, got %#v", gotRaw)
	}
}

func TestGetProjectTeamWithContextReadsTeamEndpoint(t *testing.T) {
	var gotMethod, gotPath, gotAuth string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod, gotPath, gotAuth = r.Method, r.URL.Path, r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"id":"person-1","first_name":"Taro","last_name":"Yamada","full_name":"Taro Yamada"}]`))
	}))
	defer server.Close()
	t.Setenv("KITSU_API_BASE_URL", server.URL+"/api/")
	t.Setenv("KITSU_HOSTNAME", "")
	t.Setenv("KitsuJWTToken", "read-token")
	configureTestOrigin(t, server.URL)

	team, err := GetProjectTeamWithContext(context.Background(), "proj-1")
	if err != nil {
		t.Fatalf("get project team: %v", err)
	}
	if len(team) != 1 || team[0].ID != "person-1" || team[0].FirstName != "Taro" {
		t.Fatalf("team = %+v", team)
	}
	if gotMethod != http.MethodGet || gotPath != "/api/data/projects/proj-1/team" {
		t.Fatalf("request = %s %s", gotMethod, gotPath)
	}
	if gotAuth != "Bearer read-token" {
		t.Fatalf("auth = %q", gotAuth)
	}
}
