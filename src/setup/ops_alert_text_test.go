package setup

import (
	"fmt"
	"strings"
	"testing"

	"app/locales"
)

// Every selectable language must carry the unrouted Task Type ops alert, name
// both the Production and the Task Type, and read its own pack rather than the
// English fallback.
func TestOpsAlertTextCoversEveryLanguage(t *testing.T) {
	english := OpsAlertText("en", "ops_alert.unrouted_task_type_body")
	if english == "" {
		t.Fatal("the English ops alert body is empty")
	}
	for _, lang := range locales.All() {
		title := OpsAlertText(lang.Code, "ops_alert.unrouted_task_type_title")
		body := OpsAlertText(lang.Code, "ops_alert.unrouted_task_type_body")
		if title == "" || body == "" {
			t.Errorf("%s: empty ops alert text", lang.Code)
			continue
		}
		if strings.Contains(title, "[missing translation") || strings.Contains(body, "[missing translation") {
			t.Errorf("%s: missing ops alert translation: %q / %q", lang.Code, title, body)
		}
		if strings.Count(body, "%s") != 2 {
			t.Errorf("%s: body placeholders = %d, want 2 (Production, Task Type): %q", lang.Code, strings.Count(body, "%s"), body)
		}
		if lang.Embedded && body == english {
			t.Errorf("%s: body is the English fallback: %q", lang.Code, body)
		}
	}
	if got := fmt.Sprintf(OpsAlertText("ja", "ops_alert.unrouted_task_type_body"), "P", "T"); !strings.Contains(got, "P") || !strings.Contains(got, "T") {
		t.Errorf("formatted body = %q, want both names", got)
	}
}
