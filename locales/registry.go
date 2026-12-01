// Package locales is the single registry of languages KitsuSync can show and
// send. ja and en are carried by the Go catalog in src/setup; the other
// languages load their UI and notification strings from the embedded JSON
// files in this directory.
package locales

import (
	"embed"
	"encoding/json"
	"fmt"
)

//go:embed *.json
var catalogFiles embed.FS

// Language describes one language a user can select.
type Language struct {
	// Code is the stored value (for example "zh-Hans").
	Code string
	// NativeName is shown in the language picker, in the language itself.
	NativeName string
	// TplPreset is the card template preset directory under tpl/.
	TplPreset string
	// Embedded is true when the strings come from locales/<Code>.json.
	Embedded bool
}

// registry is the authoritative list. Order is the picker order.
var registry = []Language{
	{Code: "ja", NativeName: "日本語", TplPreset: "rich"},
	{Code: "en", NativeName: "English", TplPreset: "eng"},
	{Code: "ko", NativeName: "한국어", TplPreset: "kor", Embedded: true},
	{Code: "zh-Hans", NativeName: "简体中文", TplPreset: "chs", Embedded: true},
	{Code: "zh-Hant", NativeName: "繁體中文", TplPreset: "cht", Embedded: true},
	{Code: "fr", NativeName: "Français", TplPreset: "fra", Embedded: true},
	{Code: "es", NativeName: "Español", TplPreset: "spa", Embedded: true},
}

// All returns every registered language in picker order.
func All() []Language {
	return append([]Language(nil), registry...)
}

// Lookup returns the registered language for a stored code.
func Lookup(code string) (Language, bool) {
	for _, lang := range registry {
		if lang.Code == code {
			return lang, true
		}
	}
	return Language{}, false
}

// Catalog returns the key→text map of an embedded locale. It fails for ja and
// en, whose catalogs live in the Go code, and for unknown codes.
func Catalog(code string) (map[string]string, error) {
	lang, ok := Lookup(code)
	if !ok || !lang.Embedded {
		return nil, fmt.Errorf("locales: %q has no embedded catalog", code)
	}
	raw, err := catalogFiles.ReadFile(lang.Code + ".json")
	if err != nil {
		return nil, fmt.Errorf("locales: read %s: %w", lang.Code, err)
	}
	var values map[string]string
	if err := json.Unmarshal(raw, &values); err != nil {
		return nil, fmt.Errorf("locales: parse %s: %w", lang.Code, err)
	}
	return values, nil
}

// Selectable returns the languages a user may pick: ja and en always, and each
// embedded locale whose catalog loads, has no empty value, and contains every
// key in reference. Callers pass the English UI key set as reference, so an
// incomplete pack is never offered.
func Selectable(reference map[string]string) []Language {
	var out []Language
	for _, lang := range registry {
		if !lang.Embedded {
			out = append(out, lang)
			continue
		}
		values, err := Catalog(lang.Code)
		if err != nil {
			continue
		}
		if complete(values, reference) {
			out = append(out, lang)
		}
	}
	return out
}

func complete(values, reference map[string]string) bool {
	for key := range reference {
		if values[key] == "" {
			return false
		}
	}
	for _, value := range values {
		if value == "" {
			return false
		}
	}
	return true
}
