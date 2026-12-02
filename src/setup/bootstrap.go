package setup

import (
	"fmt"
	"net/http"
)

func renderSetupRequiredPage(lang string, r *http.Request) string {
	body := fmt.Sprintf(`<div class="setup-required-state"><p class="setup-required-message">%s</p><div class="button-row"><a class="btn" href="%s">%s</a></div></div>`,
		tr(lang, "bootstrap.configure_the_kitsu_connection_before_notificati"),
		withLang("/bot/admin/bot?edit=1", r), tr(lang, "bootstrap.open_connections"))
	return adminPage(lang, tr(lang, "bootstrap.initial_setup"), r, body)
}

func RuntimeReadyRequired(ready func() bool, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if ready != nil && !ready() {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusServiceUnavailable)
			lang := currentLang(r)
			body := `<div class="section-card glass"><p>` + tr(lang, "bootstrap.kitsu_is_disconnected_and_notifications_are") + `</p><div class="button-row"><a class="btn" href="` + withLang("/bot/admin/bot?edit=1", r) + `">` + tr(lang, "bootstrap.open_kitsu_connection_settings") + `</a></div></div>`
			_, _ = w.Write([]byte(adminPage(lang, tr(lang, "dashboard.setup_required"), r, body)))
			return
		}
		next(w, r)
	}
}
