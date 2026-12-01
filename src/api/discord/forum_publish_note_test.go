package discord

import (
	"strings"
	"testing"
)

// The AYON publish note reached a WFA card as the submitter line, with its
// markdown table and literal \n escapes shown to humans. The card must show
// only the name.
func TestRenderForumSignalWFACardHidesPublishNoteTable(t *testing.T) {
	signal := RenderForumSignalCard(ForumCardInput{
		Intent:    "wfa",
		TaskType:  "Lighting",
		Submitter: `ukyovfx\n\n| |\n|---|---| | version | 3 |\n| family | render |\n| name | renderRenderingMain |`,
		TaskURL:   "https://kitsu.example/t/1",
		UserIDs:   []string{"222222222222222222"},
	})
	desc := signal.Embeds[0].Description
	if !strings.Contains(desc, "提出：ukyovfx") {
		t.Errorf("description %q missing the submitter name line", desc)
	}
	if strings.Contains(desc, "|") || strings.Contains(desc, `\n`) {
		t.Errorf("description %q leaks the publish note table or literal escapes", desc)
	}
}

func TestRenderForumSignalRetakeCardDropsPublishNoteQuote(t *testing.T) {
	signal := RenderForumSignalCard(ForumCardInput{
		Intent:     "retake",
		TaskType:   "Animation",
		EntityName: "sh010",
		Quote:      `kitsusync-submitter: ukyovfx\n\n| |\n|---|---| | version | 3 |`,
		StatusName: "retake",
		UserIDs:    []string{"222222222222222222"},
	})
	desc := signal.Embeds[0].Description
	if strings.Contains(desc, "> ") {
		t.Errorf("description %q has an empty quote block for a publish-note-only quote", desc)
	}
}

func TestRenderForumSignalCommentCardShowsHumanQuoteOnly(t *testing.T) {
	signal := RenderForumSignalCard(ForumCardInput{
		Intent:   "comment",
		TaskType: "Layout",
		Quote:    `確認お願いします\n\n| version | 3 |`,
		UserIDs:  []string{"111111111111111111"},
	})
	desc := signal.Embeds[0].Description
	if !strings.Contains(desc, "💬 確認お願いします") {
		t.Errorf("description %q missing the human quote", desc)
	}
	if strings.Contains(desc, "|") || strings.Contains(desc, `\n`) {
		t.Errorf("description %q leaks the table or literal escapes", desc)
	}
}
