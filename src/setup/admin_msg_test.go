package setup

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAdminPageMsgToast(t *testing.T) {
	t.Run("msg=error renders failure toast without success text", func(t *testing.T) {
		for _, tc := range []struct {
			lang        string
			wantFail    string
			forbidSaved string
		}{
			{lang: "ja", wantFail: "保存に失敗しました。再度お試しください。", forbidSaved: "保存しました。"},
			{lang: "en", wantFail: "Save failed. Please try again.", forbidSaved: "Saved."},
		} {
			req := httptest.NewRequest(http.MethodGet, "/bot/admin/projects?msg=error", nil)
			rendered := adminPage(tc.lang, "Test", req, "<p>body</p>")
			if !strings.Contains(rendered, tc.wantFail) {
				t.Fatalf("lang=%s: expected failure toast %q, got %s", tc.lang, tc.wantFail, rendered)
			}
			if !strings.Contains(rendered, `class="toast toast-error glass" role="alert"`) {
				t.Fatalf("lang=%s: expected toast-error alert class", tc.lang)
			}
			if strings.Contains(rendered, tc.forbidSaved) {
				t.Fatalf("lang=%s: must not contain success text %q on msg=error", tc.lang, tc.forbidSaved)
			}
		}
	})

	t.Run("success msg values render saved toast", func(t *testing.T) {
		for _, msg := range []string{"saved", "forums_created", "kitsu_bot_saved"} {
			req := httptest.NewRequest(http.MethodGet, "/bot/admin/projects?msg="+msg, nil)
			rendered := adminPage("ja", "Test", req, "<p>body</p>")
			if !strings.Contains(rendered, "保存しました。") {
				t.Fatalf("msg=%s: expected saved toast", msg)
			}
			if strings.Contains(rendered, `class="toast toast-error`) {
				t.Fatalf("msg=%s: must not render toast-error", msg)
			}
		}
	})

	t.Run("unknown msg value renders no toast", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/bot/admin/projects?msg=legacy-user-settings", nil)
		rendered := adminPage("en", "Test", req, "<p>body</p>")
		if strings.Contains(rendered, `class="toast`) {
			t.Fatalf("unknown msg value must not render any toast")
		}
		if strings.Contains(rendered, "Saved.") || strings.Contains(rendered, "Save failed.") {
			t.Fatalf("unknown msg value must not render toast text")
		}
	})
}
