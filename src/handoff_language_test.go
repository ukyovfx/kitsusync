package main

import (
	"regexp"
	"strings"
	"testing"

	"app/locales"
	"app/src/model"
)

var handoffKanaPattern = regexp.MustCompile(`[\p{Hiragana}\p{Katakana}]`)

// A French production's handoff reply and error text come from the fr pack,
// not from the Japanese fallback.
func TestHandoffReplyTextFollowsFrenchPack(t *testing.T) {
	fr, err := locales.Catalog("fr")
	if err != nil {
		t.Fatal(err)
	}
	body := handoffReplyCommentText(model.HandoffEvent{ID: 7}, "Alice", "fr")
	if !strings.HasPrefix(body, fr["notifications.handoff_reply_comment"]+"\n") {
		t.Fatalf("fr reply body = %q, want the fr pack reply", body)
	}
	if handoffKanaPattern.MatchString(body) {
		t.Fatalf("fr reply contains Japanese kana: %q", body)
	}
	if got := handoffInteractionText("fr", "not_found"); got != fr["notifications.handoff_error_not_found"] {
		t.Fatalf("fr not_found = %q, want pack text", got)
	}
	if got := handoffInteractionText("fr", "unknown"); handoffKanaPattern.MatchString(got) || got != fr["notifications.handoff_error_unknown"] {
		t.Fatalf("fr unknown = %q, want pack text", got)
	}
}

// ja and en keep the exact literals the endpoint has always returned.
func TestHandoffTextKeepsJapaneseAndEnglish(t *testing.T) {
	event := model.HandoffEvent{ID: 7}
	marker := " " + handoffReplierMarkerPrefix + " Alice " + handoffReplyEventTag(event.ID)
	if got := handoffReplyCommentText(event, "Alice", "ja"); got != "OK（受け取りを確認しました）\n"+strings.TrimPrefix(marker, " ") {
		t.Fatalf("ja reply = %q", got)
	}
	if got := handoffReplyCommentText(event, "Alice", "en"); got != "OK — received.\n"+strings.TrimPrefix(marker, " ") {
		t.Fatalf("en reply = %q", got)
	}
	if got := handoffInteractionText("ja", "failed"); got != "Kitsuへの書き込みに失敗しました。もう一度押してください。" {
		t.Fatalf("ja failed = %q", got)
	}
	if got := handoffInteractionText("en", "unknown"); got != "Kitsu did not confirm the reply. Press again: kitsusync checks for an existing reply first, so it is never written twice." {
		t.Fatalf("en unknown = %q", got)
	}
}
