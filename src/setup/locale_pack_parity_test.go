package setup

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"app/locales"
)

// localePlaceholderPattern matches printf verbs and HTML tags, the placeholders
// that must survive translation unchanged.
var localePlaceholderPattern = regexp.MustCompile(`%[a-zA-Z]|</?[a-zA-Z][a-zA-Z0-9]*[^>]*>`)

func localePlaceholders(value string) string {
	found := localePlaceholderPattern.FindAllString(value, -1)
	sort.Strings(found)
	return strings.Join(found, "\x00")
}

// TestLocalePackParity checks every embedded locale against the English UI
// catalog. The notifications.* keys have no English reference in the Go code,
// so for those the test only requires every locale to carry the same key set.
func TestLocalePackParity(t *testing.T) {
	reference := uiText["en"]
	firstCode := ""
	firstNotificationKeys := ""
	for _, lang := range locales.All() {
		if !lang.Embedded {
			continue
		}
		values, err := locales.Catalog(lang.Code)
		if err != nil {
			t.Fatalf("%s: %v", lang.Code, err)
		}
		for key, value := range values {
			if strings.TrimSpace(value) == "" {
				t.Errorf("%s: empty value for %s", lang.Code, key)
			}
		}
		for key, en := range reference {
			value, ok := values[key]
			if !ok {
				t.Errorf("%s: missing UI key %s", lang.Code, key)
				continue
			}
			if localePlaceholders(value) != localePlaceholders(en) {
				t.Errorf("%s: placeholders for %s differ from EN: %q vs %q", lang.Code, key, value, en)
			}
		}
		var notificationKeys []string
		for key := range values {
			if strings.HasPrefix(key, "notifications.") {
				notificationKeys = append(notificationKeys, key)
			}
		}
		sort.Strings(notificationKeys)
		joined := strings.Join(notificationKeys, "\x00")
		if firstCode == "" {
			firstCode = lang.Code
			firstNotificationKeys = joined
		} else if joined != firstNotificationKeys {
			t.Errorf("%s: notifications.* key set differs from %s", lang.Code, firstCode)
		}
		if len(notificationKeys) != 54 {
			t.Errorf("%s: expected 54 notifications.* keys, got %d", lang.Code, len(notificationKeys))
		}
	}
}

// TestLocalePackSelectableLanguages expects every registered language to be
// selectable, which holds only while every embedded pack is complete.
func TestLocalePackSelectableLanguages(t *testing.T) {
	var got []string
	for _, lang := range locales.Selectable(uiText["en"]) {
		got = append(got, lang.Code)
	}
	want := []string{"ja", "en", "ko", "zh-Hans", "zh-Hant", "fr", "es"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("selectable languages = %v, want %v", got, want)
	}
}

// TestLocaleTemplatePresetsExist checks that each registered language points at
// a card template preset directory under tpl/, and that the directory holds
// the five template files the renderer reads.
func TestLocaleTemplatePresetsExist(t *testing.T) {
	files := []string{"author.tpl", "title.tpl", "description.tpl", "footer.tpl", "fields.tpl"}
	for _, lang := range locales.All() {
		dir := filepath.Join("..", "..", "tpl", lang.TplPreset)
		info, err := os.Stat(dir)
		if err != nil || !info.IsDir() {
			t.Errorf("%s: template preset %q not found at %s", lang.Code, lang.TplPreset, dir)
			continue
		}
		for _, name := range files {
			path := filepath.Join(dir, name)
			if info, err := os.Stat(path); err != nil || info.IsDir() {
				t.Errorf("%s: template file %s missing", lang.Code, path)
			}
		}
	}
}
