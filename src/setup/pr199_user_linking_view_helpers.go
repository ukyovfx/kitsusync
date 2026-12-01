package setup

import (
	"app/src/model"
	"errors"
	"fmt"
	"sort"
	"strings"

	"gorm.io/gorm"
)

// globalUserLinkingPeopleWithError keeps successful empty Kitsu data distinct
// from a failed live lookup while retaining local-map compatibility when no
// persisted/runtime Kitsu source is configured.
func globalUserLinkingPeopleWithError(db *gorm.DB) ([]KitsuPerson, string, error) {
	if baseURL, token, liveReady := adminRuntimeKitsuDataSource(db); liveReady {
		people, err := cachedKitsuPersons(baseURL, token)
		if err != nil {
			return nil, "live_kitsu_api", err
		}
		return filterAssignablePersons(people, botAccountEmail(db)), "live_kitsu_api", nil
	}

	people := make([]KitsuPerson, 0)
	for _, user := range filterAssignableUsers(model.ListUserMap(db), botAccountEmail(db)) {
		if strings.TrimSpace(user.KitsuName) == "" {
			continue
		}
		people = append(people, KitsuPerson{
			ID:       user.KitsuID,
			FullName: user.KitsuName,
			Email:    user.KitsuEmail,
			Active:   true,
		})
	}
	sort.Slice(people, func(i, j int) bool {
		return strings.ToLower(people[i].FullName) < strings.ToLower(people[j].FullName)
	})
	return people, "local_user_map", nil
}

func kitsuLookupDiagnostic(lookupErr error) string {
	var failure *KitsuLookupError
	if errors.As(lookupErr, &failure) {
		detail := failure.Endpoint + " lookup: " + failure.Class
		if failure.StatusCode > 0 {
			detail += fmt.Sprintf(" (HTTP %d)", failure.StatusCode)
		}
		return detail
	}
	return "Kitsu lookup failed (request)"
}

func globalKitsuLookupMessage(lang string, lookupErr error) string {
	return `<div class="notice notice-warning" role="status"><strong>` +
		esc(tr(lang, "user_linking.kitsu_users_could_not_be_checked")) +
		`</strong><p>` +
		esc(tr(lang, "user_linking.the_kitsu_user_list_could_not")) +
		`</p><div class="button-row"><a class="btn-ghost" href="` + esc(appendLang("/bot/admin/bot", lang)) + `">` +
		esc(tr(lang, "user_linking.check_kitsu_connection")) +
		`</a></div><details class="advanced-details"><summary>` +
		esc(tr(lang, "user_linking.diagnostic_details")) +
		`</summary><p class="field-help">` + esc(kitsuLookupDiagnostic(lookupErr)) + `</p></details></div>`
}

// renderUserLinkingSetupNotice shows only the prerequisite blocking User
// Linking. It intentionally avoids rendering the guild selector, mapping table
// or diagnostic details while configuration is incomplete.
func renderUserLinkingSetupNotice(lang string, kitsuConfigured, discordConfigured bool) string {
	message := tr(lang, "user_linking.configure_kitsu_to_load_kitsu_users")
	if !kitsuConfigured && !discordConfigured {
		message = tr(lang, "user_linking.configure_kitsu_and_the_discord_bot")
	} else if !discordConfigured {
		message = tr(lang, "user_linking.configure_the_discord_bot_to_load")
	}
	action := `<a class="btn-ghost" href="` + esc(appendLang("/bot/admin/bot", lang)) + `">` +
		esc(tr(lang, "common.connection_settings")) + `</a>`
	return `<div class="notice notice-info user-linking-readiness-notice" role="status"><p>` + esc(message) +
		`</p><div class="button-row">` + action + `</div></div>`
}

func renderUserLinkingGuildSelector(lang string, directory globalDiscordDirectory) string {
	var options strings.Builder
	if len(directory.Guilds) > 0 {
		options.WriteString(`<option value="">` + esc(tr(lang, "wizard.select_server")) + `</option>`)
		for _, guild := range directory.Guilds {
			selected := ""
			if strings.TrimSpace(guild.ID) == strings.TrimSpace(directory.SelectedGuild.ID) {
				selected = " selected"
			}
			options.WriteString(`<option value="` + esc(guild.ID) + `"` + selected + `>` + esc(guild.Name) + `</option>`)
		}
	}
	return `<form method="GET" class="form-action-row" aria-label="` + esc(tr(lang, "user_linking.discord_server_selection")) + `">` +
		`<input type="hidden" name="lang" value="` + esc(lang) + `">` +
		`<label for="global-discord-guild">` + esc(tr(lang, "ia.discord_server")) + `</label>` +
		`<select id="global-discord-guild" name="discord_guild_id" onchange="this.form.submit()">` + options.String() + `</select>` +
		`<noscript><button class="btn-ghost" type="submit">` + esc(tr(lang, "user_linking.show")) + `</button></noscript></form>`
}
