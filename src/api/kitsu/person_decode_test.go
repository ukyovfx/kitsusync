package kitsu

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"

	"app/src/utils/request"
)

func TestGetPersonsToleratesNonStringShotgunIDAndData(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != "/api/data/persons/" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(`[
			{
				"id": "person-1",
				"first_name": "Taro",
				"last_name": "Yamada",
				"full_name": "Taro Yamada",
				"email": "taro@example.com",
				"shotgun_id": 42,
				"data": {"custom_key": "custom_value", "nested": [1, 2, 3]}
			},
			{
				"id": "person-2",
				"full_name": "Hanako Sato",
				"shotgun_id": null,
				"data": null
			}
		]`))
	}))
	t.Cleanup(server.Close)

	t.Setenv("KITSU_API_BASE_URL", server.URL+"/api/")
	t.Setenv("KitsuJWTToken", "test-token")
	if err := request.ConfigureVerifiedOrigin(request.VerifiedOrigin{
		BaseURL:   server.URL,
		PinnedIPs: []netip.Addr{netip.MustParseAddr("127.0.0.1")},
	}); err != nil {
		t.Fatal(err)
	}

	persons, err := GetPersonsWithContext(context.Background())
	if err != nil {
		t.Fatalf("GetPersonsWithContext failed with non-string shotgun_id/data: %v", err)
	}
	if len(persons.Each) != 2 {
		t.Fatalf("got %d persons, want 2", len(persons.Each))
	}
	if persons.Each[0].ID != "person-1" || persons.Each[0].FullName != "Taro Yamada" {
		t.Fatalf("unexpected person[0]: %+v", persons.Each[0])
	}
}
