package setup

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"app/locales"
	"app/src/model"
)

var japaneseKanaPattern = regexp.MustCompile(`[\p{Hiragana}\p{Katakana}]`)

// A test notification for a non-ja/en production renders that language's pack
// strings and no Japanese kana. ja and en keep their existing literals.
func TestTestNotificationFollowsProductionLanguage(t *testing.T) {
	t.Chdir("../..")
	for _, code := range []string{"ko", "zh-Hans", "zh-Hant", "fr", "es"} {
		payload := testNotificationPayload(model.Project{Name: "Local", Language: code}, "hello")
		body, err := json.Marshal(payload.Embeds)
		if err != nil {
			t.Fatal(err)
		}
		if japaneseKanaPattern.Match(body) {
			t.Errorf("%s test notification contains Japanese kana: %s", code, body)
		}
		pack, err := locales.Catalog(code)
		if err != nil {
			t.Fatal(err)
		}
		embed := payload.Embeds[0]
		if !strings.Contains(embed.Description, pack["notifications.test_status_message"]) {
			t.Errorf("%s description lacks the pack status message: %q", code, embed.Description)
		}
		if embed.Footer.Text != pack["notifications.test_card_context"] {
			t.Errorf("%s footer = %q, want pack card context", code, embed.Footer.Text)
		}
		if embed.Author.Name != pack["notifications.test_task_type"] {
			t.Errorf("%s author = %q, want pack task type", code, embed.Author.Name)
		}
		if got, want := testNotificationThreadName(model.Project{Language: code}), "[KitsuSync] "+pack["notifications.test_thread_name"]; got != want {
			t.Errorf("%s thread name = %q, want %q", code, got, want)
		}
	}

	ja := testNotificationPayload(model.Project{Name: "Local", Language: "ja"}, "")
	if ja.Embeds[0].Footer.Text != "テスト通知" || ja.Embeds[0].Author.Name != "アニメーション" {
		t.Errorf("ja test notification changed: %#v", ja.Embeds[0])
	}
	if got := testNotificationThreadName(model.Project{Language: "ja"}); got != "[KitsuSync] KitsuSync テスト通知" {
		t.Errorf("ja thread name = %q", got)
	}
	if got := testNotificationThreadName(model.Project{Language: "en"}); got != "[KitsuSync] KitsuSync test notification" {
		t.Errorf("en thread name = %q", got)
	}
}

func TestTextLangIsCaseInsensitive(t *testing.T) {
	cases := map[string]string{"KO": "ko", "zh-hans": "zh-Hans", "EN": "en", "fr": "fr", "xx": "ja", "": "ja"}
	for in, want := range cases {
		if got := textLang(in); got != want {
			t.Errorf("textLang(%q) = %q, want %q", in, got, want)
		}
	}
}

// The pull-down's aria-label is the catalog value in each language.
func TestLanguageSelectAriaLabelFollowsCatalog(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	cases := map[string]string{"ja": "言語", "en": "Language", "ko": "언어"}
	for lang, want := range cases {
		if got := langSelectHTML(r, lang); !strings.Contains(got, `aria-label="`+want+`"`) {
			t.Errorf("%s pull-down aria-label missing %q: %s", lang, want, got)
		}
	}
}
