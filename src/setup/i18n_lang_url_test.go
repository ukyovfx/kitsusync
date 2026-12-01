package setup

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"app/locales"
)

// F3: a language choice must keep page state and drop one-shot flash params.
func TestLangURLKeepsPageStateAndDropsFlashParams(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/bot/admin/projects?project=p1&tab=notifications&msg=saved&drive_saved=1&drive_error=save&validated_channels=1&danger_preview=1&lang=ja", nil)
	got := langURL(r, "zh-Hans")
	want := "/bot/admin/projects?lang=zh-Hans&project=p1&tab=notifications"
	if got != want {
		t.Fatalf("language URL = %q, want %q", got, want)
	}
	if plain := langURL(httptest.NewRequest(http.MethodGet, "/bot/admin/users?lang=en", nil), "ja"); plain != "/bot/admin/users?lang=ja" {
		t.Fatalf("language URL without state = %q", plain)
	}
}

// The UI language pull-down lists every registered language by its native
// name, marks the current one, and puts that code on <html lang>.
func TestLanguageSelectListsEveryRegisteredLanguage(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/bot/admin/users?filter=active&lang=ko", nil)
	body := adminPage("ko", "KitsuSync", r, "<p>content</p>")
	if !strings.Contains(body, `<html lang="ko">`) {
		t.Fatal("html lang does not carry the selected language code")
	}
	for _, language := range locales.All() {
		option := `<option value="` + language.Code + `" data-href="`
		if !strings.Contains(body, option) {
			t.Fatalf("language select is missing option for %q", language.Code)
		}
		hasLang := false
		for _, param := range []string{`?lang=` + language.Code + `&amp;`, `?lang=` + language.Code + `"`, `&amp;lang=` + language.Code + `&amp;`, `&amp;lang=` + language.Code + `"`} {
			if strings.Contains(body, param) {
				hasLang = true
			}
		}
		if !hasLang {
			t.Fatalf("language option %q has no page URL", language.Code)
		}
		if !strings.Contains(body, `>`+language.NativeName+`</option>`) {
			t.Fatalf("language option %q is not labelled by its native name %q", language.Code, language.NativeName)
		}
	}
	if !strings.Contains(body, `selected>한국어</option>`) {
		t.Fatal("the current language is not the selected option")
	}
	if strings.Count(body, " selected>") != 1 {
		t.Fatal("more than one language option is selected")
	}
}
