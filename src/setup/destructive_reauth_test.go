package setup

import (
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"app/src/model"
	"gorm.io/gorm"
)

func TestDestructiveProjectActionsRedirectWithoutRecentAuth(t *testing.T) {
	actions := []struct {
		action      string
		confirmText string
	}{
		{action: "execute_current_ia_discord_delete", confirmText: "DELETE"},
		{action: "execute_validated_channel_delete", confirmText: "delete"},
		{action: "complete_connection_cleanup", confirmText: "delete"},
		{action: "remove_connection", confirmText: "DISCONNECT"},
	}

	// Non-recent session (valid session, BotEditUntil zero).
	staleToken, err := createSessionTokenChecked("admin@example.test", "kitsu-token", "admin", false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = destroySession(staleToken) })

	for _, tc := range actions {
		t.Run(tc.action, func(t *testing.T) {
			db := newIAViewDB(t)
			project := model.Project{KitsuProjectID: "reauth-test-p", Name: "Reauth Test"}
			if err := db.Create(&project).Error; err != nil {
				t.Fatal(err)
			}

			form := url.Values{
				"action":       {tc.action},
				"project_id":   {project.KitsuProjectID},
				"confirm_text": {tc.confirmText},
			}
			req := httptest.NewRequest(http.MethodPost, "/bot/admin/projects?lang=en", strings.NewReader(form.Encode()))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: staleToken})
			rr := httptest.NewRecorder()

			AdminProjectsHandler(db, "", "")(rr, req)

			if rr.Code != http.StatusSeeOther {
				t.Fatalf("%s without recent auth: status = %d, want %d", tc.action, rr.Code, http.StatusSeeOther)
			}
			loc := rr.Header().Get("Location")
			if !strings.HasPrefix(loc, "/bot/login?") {
				t.Fatalf("%s without recent auth: Location = %q, want /bot/login?...", tc.action, loc)
			}
			if model.FindProjectByKitsuID(db, project.KitsuProjectID) == nil {
				t.Fatalf("%s deleted project without recent auth", tc.action)
			}
		})
	}
}

func extractRenderedConfirmPhrase(t *testing.T, db *gorm.DB, projectID, lang, action string) string {
	t.Helper()
	token, err := createSessionTokenChecked("admin@example.test", "kitsu-token", "admin", true)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = destroySession(token) }()

	req := httptest.NewRequest(http.MethodGet, "/bot/admin/projects?project="+url.QueryEscape(projectID)+"&tab=danger-zone&lang="+url.QueryEscape(lang), nil)
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: token})
	rr := httptest.NewRecorder()
	AdminProjectsHandler(db, "", "")(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET danger-zone (%s) status = %d, want %d", lang, rr.Code, http.StatusOK)
	}

	attrPattern := regexp.MustCompile(`data-require-text="([^"]*)"`)
	actionInput := `name="action" value="` + action + `"`
	for _, segment := range strings.Split(rr.Body.String(), "</form>") {
		if !strings.Contains(segment, actionInput) {
			continue
		}
		if match := attrPattern.FindStringSubmatch(segment); len(match) == 2 && strings.TrimSpace(match[1]) != "" {
			return html.UnescapeString(match[1])
		}
	}
	t.Fatalf("rendered form for action %q (%s) missing data-require-text", action, lang)
	return ""
}

func TestRemoveConnectionAcceptsUIDisconnectPhrase(t *testing.T) {
	for _, lang := range []string{"ja", "en"} {
		t.Run(lang, func(t *testing.T) {
			db := newIAViewDB(t)
			project := model.Project{KitsuProjectID: "disconnect-phrase-p-" + lang, Name: "Disconnect Phrase"}
			if err := db.Create(&project).Error; err != nil {
				t.Fatal(err)
			}
			renderedPhrase := extractRenderedConfirmPhrase(t, db, project.KitsuProjectID, lang, "remove_connection")
			wrongPhrase := extractRenderedConfirmPhrase(t, db, project.KitsuProjectID, lang, "execute_current_ia_discord_delete")

			token, err := createSessionTokenChecked("admin@example.test", "kitsu-token", "admin", true)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = destroySession(token) })

			post := func(phrase string) *httptest.ResponseRecorder {
				form := url.Values{
					"action":       {"remove_connection"},
					"project_id":   {project.KitsuProjectID},
					"confirm_text": {phrase},
				}
				req := httptest.NewRequest(http.MethodPost, "/bot/admin/projects?lang="+lang, strings.NewReader(form.Encode()))
				req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: token})
				rr := httptest.NewRecorder()
				AdminProjectsHandler(db, "", "")(rr, req)
				return rr
			}

			// Wrong phrase (another action's confirmation phrase) must be rejected.
			badRR := post(wrongPhrase)
			if badRR.Code != http.StatusSeeOther || !strings.Contains(badRR.Header().Get("Location"), "msg=error") {
				t.Fatalf("wrong phrase (%q): status=%d loc=%q, want 303 with msg=error", wrongPhrase, badRR.Code, badRR.Header().Get("Location"))
			}
			if model.FindProjectByKitsuID(db, project.KitsuProjectID) == nil {
				t.Fatalf("project disconnected with wrong phrase %q", wrongPhrase)
			}

			// Exact rendered phrase must succeed.
			goodRR := post(renderedPhrase)
			if goodRR.Code != http.StatusSeeOther || !strings.Contains(goodRR.Header().Get("Location"), "msg=saved") {
				t.Fatalf("rendered phrase (%q): status=%d loc=%q, want 303 with msg=saved", renderedPhrase, goodRR.Code, goodRR.Header().Get("Location"))
			}
			if model.FindProjectByKitsuID(db, project.KitsuProjectID) != nil {
				t.Fatal("project still registered after rendered UI-phrase disconnect")
			}
		})
	}
}

func TestCurrentIADiscordDeleteAcceptsUIDeletePhrase(t *testing.T) {
	for _, lang := range []string{"ja", "en"} {
		t.Run(lang, func(t *testing.T) {
			db := newIAViewDB(t)
			project := model.Project{KitsuProjectID: "delete-phrase-p-" + lang, Name: "Delete Phrase"}
			if err := db.Create(&project).Error; err != nil {
				t.Fatal(err)
			}
			renderedPhrase := extractRenderedConfirmPhrase(t, db, project.KitsuProjectID, lang, "execute_current_ia_discord_delete")
			wrongPhrase := extractRenderedConfirmPhrase(t, db, project.KitsuProjectID, lang, "remove_connection")

			token, err := createSessionTokenChecked("admin@example.test", "kitsu-token", "admin", true)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = destroySession(token) })

			post := func(phrase string) *httptest.ResponseRecorder {
				form := url.Values{
					"action":       {"execute_current_ia_discord_delete"},
					"project_id":   {project.KitsuProjectID},
					"confirm_text": {phrase},
				}
				req := httptest.NewRequest(http.MethodPost, "/bot/admin/projects?lang="+lang, strings.NewReader(form.Encode()))
				req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: token})
				rr := httptest.NewRecorder()
				AdminProjectsHandler(db, "", "")(rr, req)
				return rr
			}

			// Wrong phrase (disconnect phrase) must be rejected.
			badRR := post(wrongPhrase)
			if badRR.Code != http.StatusSeeOther || !strings.Contains(badRR.Header().Get("Location"), "msg=error") {
				t.Fatalf("wrong phrase (%q): status=%d loc=%q, want 303 with msg=error", wrongPhrase, badRR.Code, badRR.Header().Get("Location"))
			}
			if model.FindProjectByKitsuID(db, project.KitsuProjectID) == nil {
				t.Fatalf("project deleted with wrong phrase %q", wrongPhrase)
			}

			// Exact rendered phrase must succeed.
			goodRR := post(renderedPhrase)
			if goodRR.Code != http.StatusOK {
				t.Fatalf("rendered phrase (%q): status=%d, want 200", renderedPhrase, goodRR.Code)
			}
			if model.FindProjectByKitsuID(db, project.KitsuProjectID) != nil {
				t.Fatal("project still registered after rendered UI-phrase delete")
			}
		})
	}
}

func TestLegacyDestructiveDeleteFlowsContract(t *testing.T) {
	// execute_validated_channel_delete and complete_connection_cleanup have no
	// rendered form in the current IA, so their contract uses the i18n key
	// checked by the handler (admin.delete_3) vs another action's phrase.
	for _, action := range []string{"execute_validated_channel_delete", "complete_connection_cleanup"} {
		for _, lang := range []string{"ja", "en"} {
			t.Run(action+"/"+lang, func(t *testing.T) {
				db := newIAViewDB(t)
				project := model.Project{KitsuProjectID: action + "-" + lang, Name: "Legacy Delete"}
				if err := db.Create(&project).Error; err != nil {
					t.Fatal(err)
				}
				token, err := createSessionTokenChecked("admin@example.test", "kitsu-token", "admin", true)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = destroySession(token) })

				post := func(phrase string) *httptest.ResponseRecorder {
					form := url.Values{
						"action":       {action},
						"project_id":   {project.KitsuProjectID},
						"confirm_text": {phrase},
					}
					req := httptest.NewRequest(http.MethodPost, "/bot/admin/projects?lang="+lang, strings.NewReader(form.Encode()))
					req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
					req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: token})
					rr := httptest.NewRecorder()
					AdminProjectsHandler(db, "", "")(rr, req)
					return rr
				}

				wrongPhrase := tr(lang, "production.disconnect")
				badRR := post(wrongPhrase)
				if badRR.Code != http.StatusSeeOther || !strings.Contains(badRR.Header().Get("Location"), "msg=error") {
					t.Fatalf("wrong phrase (%q): status=%d loc=%q, want 303 with msg=error", wrongPhrase, badRR.Code, badRR.Header().Get("Location"))
				}
				if model.FindProjectByKitsuID(db, project.KitsuProjectID) == nil {
					t.Fatalf("%s deleted project with wrong phrase %q", action, wrongPhrase)
				}

				expectedPhrase := tr(lang, "admin.delete_3")
				goodRR := post(expectedPhrase)
				if action == "complete_connection_cleanup" {
					if goodRR.Code != http.StatusSeeOther || !strings.Contains(goodRR.Header().Get("Location"), "msg=saved") {
						t.Fatalf("expected phrase (%q): status=%d loc=%q, want 303 with msg=saved", expectedPhrase, goodRR.Code, goodRR.Header().Get("Location"))
					}
				} else if goodRR.Code != http.StatusOK {
					t.Fatalf("expected phrase (%q): status=%d, want 200", expectedPhrase, goodRR.Code)
				}
				if model.FindProjectByKitsuID(db, project.KitsuProjectID) != nil {
					t.Fatalf("%s left project registered after expected phrase %q", action, expectedPhrase)
				}
			})
		}
	}

	t.Run("legacy_setup_delete/en", func(t *testing.T) {
		db := newIAViewDB(t)
		post := func(phrase string) *httptest.ResponseRecorder {
			form := url.Values{
				"action":           {"delete"},
				"kitsu_project_id": {"legacy-setup-p"},
				"project_name":     {"Legacy Setup"},
				"confirm_text":     {phrase},
			}
			req := httptest.NewRequest(http.MethodPost, "/bot/setup?lang=en", strings.NewReader(form.Encode()))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			rr := httptest.NewRecorder()
			Handler("", "", "", db, nil, nil)(rr, req)
			return rr
		}

		badRR := post(tr("en", "production.disconnect"))
		if badRR.Code != http.StatusOK || !strings.Contains(badRR.Body.String(), tr("en", "setup.deletion_confirmation_did_not_match")) {
			t.Fatalf("wrong phrase did not render mismatch error: status=%d", badRR.Code)
		}

		goodRR := post(tr("en", "admin.delete_3"))
		if goodRR.Code != http.StatusOK || strings.Contains(goodRR.Body.String(), tr("en", "setup.deletion_confirmation_did_not_match")) {
			t.Fatalf("expected phrase rendered mismatch error: status=%d", goodRR.Code)
		}
	})
}
