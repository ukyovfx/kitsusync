package discord

import (
	"os"
	"path/filepath"
	"testing"
)

// A preset whose template files are missing renders from the English preset
// instead of an empty embed.
func TestMissingPresetFallsBackToEnglishTemplates(t *testing.T) {
	root := t.TempDir()
	eng := filepath.Join(root, "tpl", "eng")
	if err := os.MkdirAll(eng, 0o755); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"author.tpl":      "Author {{.ProjectName}}",
		"title.tpl":       "English title {{.ProjectName}}",
		"description.tpl": "English body",
		"footer.tpl":      "English footer",
		"fields.tpl":      "[]",
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(eng, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(root)

	payload := renderTemplateNotificationPayload(Template{ProjectName: "Local"}, "kor")
	embed := payload.Embeds[0]
	if embed.Title != "English title Local" || embed.Description != "English body" || embed.Footer.Text != "English footer" {
		t.Fatalf("kor with missing files rendered %#v, want the eng preset", embed)
	}
}

// Presets that exist resolve to themselves, so ja and en output is unchanged.
func TestExistingPresetsResolveToThemselves(t *testing.T) {
	t.Chdir("../../..")
	for _, preset := range []string{"rich", "eng"} {
		if got := templatePresetFor(preset); got != preset {
			t.Errorf("templatePresetFor(%q) = %q", preset, got)
		}
	}
}
