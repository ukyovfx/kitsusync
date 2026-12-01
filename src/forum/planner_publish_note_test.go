package forum

import (
	"testing"
	"time"
)

// A publish note with literal \n escapes must not leak its table into the
// quote, and the submitter marker must still read as the name alone.
func TestCommentQuoteDropsPublishNoteTable(t *testing.T) {
	note := `kitsusync-submitter: ukyovfx\n\n| |\n|---|---| | version | 3 |\n| family | render |`
	if got := commentQuote(note); got != "" {
		t.Errorf("quote = %q, want empty for a publish note with no human text", got)
	}
	if got := commentQuote(`本文です\n\n| version | 3 |`); got != "本文です" {
		t.Errorf("quote = %q, want the human line", got)
	}
}

func TestPlannerSubmitterStopsAtMarkerLineWithLiteralEscapes(t *testing.T) {
	db := newForumDB(t)
	now := time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)
	planner := testPlanner(db, now)
	comment := commentInput("comment-1", `提出しました\nkitsusync-submitter: ukyovfx\n\n| |\n|---|---| | version | 3 |`)
	comment.AuthorName = "Web Publisher"
	comment.CreatedAt = "2026-12-02T08:55:00Z"
	planWFAFromWIP(t, db, &planner, comment)

	if got := wfaSignalPayload(t, db).Submitter; got != "ukyovfx" {
		t.Errorf("submitter = %q, want the name alone", got)
	}
}
