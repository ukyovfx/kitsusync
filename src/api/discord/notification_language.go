package discord

import (
	"log/slog"
	"sync"

	"app/locales"
)

// notificationPacks caches the notifications.* strings of each embedded
// language, keyed by registry code.
var notificationPacks sync.Map

// notificationPack returns the embedded catalog for an embedded language code.
// A catalog that fails to load is logged and read as empty, so the English and
// Japanese literals take over instead of dropping the notification.
func notificationPack(code string) map[string]string {
	if cached, ok := notificationPacks.Load(code); ok {
		return cached.(map[string]string)
	}
	pack, err := locales.Catalog(code)
	if err != nil {
		slog.Warn("notification language pack failed to load; using English or Japanese text", "lang", code, "error", err)
		pack = map[string]string{}
	}
	notificationPacks.Store(code, pack)
	return pack
}

// NotificationText exposes notificationText to the setup and handoff code, so
// their literals follow the same ja/en/pack/English fallback as delivery.
func NotificationText(lang, key, english, japanese string) string {
	return notificationText(lang, key, english, japanese)
}

// notificationText picks one notification string for a stored language code.
// ja and en return the Go literals unchanged. Other registered languages return
// their own pack entry for key, then the English literal, then the Japanese one.
func notificationText(lang, key, english, japanese string) string {
	switch code := normalizeNotificationLang(lang); code {
	case "en":
		return english
	case "ja":
		return japanese
	default:
		if text := notificationPack(code)[key]; text != "" {
			return text
		}
		if english != "" {
			return english
		}
		return japanese
	}
}
