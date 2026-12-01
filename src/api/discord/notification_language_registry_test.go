package discord

import (
	"strings"
	"testing"
)

func TestNotificationLanguageResolvesRegisteredCodes(t *testing.T) {
	cases := map[string]string{
		"ko":      "ko",
		" KO ":    "ko",
		"zh-hans": "zh-Hans",
		"ZH-HANT": "zh-Hant",
		"fr":      "fr",
		"es":      "es",
		"EN":      "en",
		"ja":      "ja",
		"xx":      "ja",
		"":        "ja",
		"kor":     "ja", // a template preset name is not a language code
		"ko-KR":   "ja",
	}
	for input, want := range cases {
		if got := NotificationLanguage(input); got != want {
			t.Errorf("NotificationLanguage(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestLocalizedTemplatePresetFollowsRegistry(t *testing.T) {
	cases := []struct{ preset, lang, want string }{
		{"rich", "ja", "rich"},
		{"rich", "en", "eng"},
		{"rich", "ko", "kor"},
		{"rich", "zh-Hans", "chs"},
		{"rich", "zh-Hant", "cht"},
		{"rich", "fr", "fra"},
		{"rich", "es", "spa"},
		{"eng", "en", "eng"},
	}
	for _, c := range cases {
		if got := localizedTemplatePreset(c.preset, c.lang); got != c.want {
			t.Errorf("localizedTemplatePreset(%q, %q) = %q, want %q", c.preset, c.lang, got, c.want)
		}
	}
	if got := sanitizeTemplatePreset("chs"); got != "chs" {
		t.Errorf("sanitizeTemplatePreset(chs) = %q, want chs", got)
	}
	if got := sanitizeTemplatePreset("legacy"); got != "rich" {
		t.Errorf("sanitizeTemplatePreset(legacy) = %q, want rich", got)
	}
}

func TestKoreanStatusLinesComeFromKoPack(t *testing.T) {
	useRepositoryRootForTemplates(t)
	message, emoji := localizedStatusMessageInfo("WFA", "ko")
	if message != "검토를 부탁드립니다" || emoji != "👀" {
		t.Fatalf("ko WFA status = %q %q", message, emoji)
	}

	payload := RenderNotificationPayload(Template{
		EntityType: "Shot", ParentName: "sc001", TaskName: "sh001", TaskType: "Compositing",
		StatusUpper: "WFA", StatusEmoji: "👀", StatusMessage: message, NotificationLanguage: "ko",
		AssigneesStr: "Hong Gil-dong", CommentContent: "Check the rim light", CommentAuthor: "Kim",
	}, "rich")
	if len(payload.Embeds) != 1 {
		t.Fatalf("expected one embed, got %d", len(payload.Embeds))
	}
	description := payload.Embeds[0].Description
	for _, want := range []string{"검토를 부탁드립니다", "**댓글**", "작성자 Kim", "상태: wfa", "담당자: Hong Gil-dong"} {
		if !strings.Contains(description, want) {
			t.Errorf("ko card description missing %q:\n%s", want, description)
		}
	}
	for _, forbidden := range []string{"ステータス", "担当", "Status:", "Assignees:", "Comment"} {
		if strings.Contains(description, forbidden) {
			t.Errorf("ko card description leaked %q:\n%s", forbidden, description)
		}
	}
}

func TestKoreanAssignCardUsesKoTemplatePreset(t *testing.T) {
	useRepositoryRootForTemplates(t)
	data := Template{
		ProjectName: "Production", EntityType: "Shot", ParentName: "sc001", TaskName: "sh001",
		TaskType: "Compositing", IsAssignNotification: true, CurrentStatus: "TODO", StatusUpper: "TODO",
		StatusEmoji: "📋", StatusMessage: "태스크가 배정되었습니다", NotificationLanguage: "ko",
		AssigneesStr: "Hong Gil-dong", AssigneeLabel: "담당자", Color: 1,
	}
	got := RenderNotificationPayload(data, "rich")
	want := RenderNotificationPayload(data, "kor")
	if len(got.Embeds) != 1 || len(want.Embeds) != 1 || got.Embeds[0].Title != want.Embeds[0].Title || got.Embeds[0].Description != want.Embeds[0].Description {
		t.Fatalf("ko assign card did not use the kor preset:\nrich: %+v\nkor: %+v", got, want)
	}
}
