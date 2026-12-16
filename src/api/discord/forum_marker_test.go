package discord

import (
	"encoding/json"
	"strings"
	"testing"
)

// visibleFooter drops the zero-width characters the marker is written with, so
// a test can assert what a Discord user still sees.
func visibleFooter(text string) string {
	replacer := strings.NewReplacer(
		string(forumHiddenZeroBit), "",
		string(forumHiddenOneBit), "",
		string(forumHiddenMarkerEnd), "",
	)
	return replacer.Replace(text)
}

func markerMessage(footer string) ForumMessage {
	return ForumMessage{Embeds: []Embed{{Footer: EmbedFooter{Text: footer}}}}
}

func TestStampForumMarkerLeavesNothingVisibleInTheFooter(t *testing.T) {
	stamped := StampForumMarker([]Embed{{Description: "card"}}, ForumSendMarker(11))
	if len(stamped) != 1 {
		t.Fatalf("embeds = %d, want 1", len(stamped))
	}
	footer := stamped[0].Footer.Text
	if got := visibleFooter(footer); got != "" {
		t.Fatalf("visible footer = %q, want nothing", got)
	}
	for _, visible := range []string{"kitsusync-send:", "kitsusync-task:", "kitsusync"} {
		if strings.Contains(footer, visible) {
			t.Fatalf("footer shows %q: %q", visible, footer)
		}
	}
	if !ForumMessageHasMarker(ForumMessage{Embeds: stamped}, ForumSendMarker(11)) {
		t.Fatal("the hidden marker is not detected")
	}
}

func TestForumMessageHasMarkerMatchesHiddenMarkersExactly(t *testing.T) {
	send12 := StampForumMarker([]Embed{{}}, ForumSendMarker(12))
	send123 := StampForumMarker([]Embed{{}}, ForumSendMarker(123))
	if !ForumMessageHasMarker(ForumMessage{Embeds: send12}, ForumSendMarker(12)) {
		t.Fatal("hidden marker of row 12 not found")
	}
	if ForumMessageHasMarker(ForumMessage{Embeds: send123}, ForumSendMarker(12)) {
		t.Fatal("hidden marker of row 123 matched row 12")
	}

	task := "8f14e45f-ea3b-4c1d-9f2a-6b7c8d9e0f12"
	other := "8f14e45f-ea3b-4c1d-9f2a-6b7c8d9e0f12-extra"
	stamped := StampForumMarker([]Embed{{}}, ForumTaskMarker(task))
	if !ForumMessageHasMarker(ForumMessage{Embeds: stamped}, ForumTaskMarker(task)) {
		t.Fatal("hidden task marker not found")
	}
	if ForumMessageHasMarker(ForumMessage{Embeds: stamped}, ForumTaskMarker(other)) {
		t.Fatal("hidden task marker matched a longer task id")
	}
	if ForumMessageHasMarker(ForumMessage{}, ForumTaskMarker(task)) {
		t.Fatal("empty message matched")
	}
	if ForumMessageHasMarker(ForumMessage{Embeds: stamped}, "") {
		t.Fatal("empty marker matched")
	}
}

// The marker has to come back through Discord, so detection runs on the message
// the API returns: the embeds as the request carried them, parsed back.
func TestForumMessageHasMarkerSurvivesTheDiscordReadBack(t *testing.T) {
	for _, marker := range []string{ForumSendMarker(11), ForumTaskMarker("task-1")} {
		stamped := StampForumMarker([]Embed{{Description: "card"}}, marker)
		body, err := json.Marshal(struct {
			Embeds []Embed `json:"embeds"`
		}{Embeds: stamped})
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		var readBack ForumMessage
		if err := json.Unmarshal(body, &readBack); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if !ForumMessageHasMarker(readBack, marker) {
			t.Fatalf("marker %q lost in the read-back: %s", marker, body)
		}
		if got := visibleFooter(readBack.Embeds[0].Footer.Text); got != "" {
			t.Fatalf("read-back footer shows %q", got)
		}
	}
}

// Markers written by builds before the hiding landed are still visible in
// existing threads and must keep matching, in flight retries included.
func TestForumMessageHasMarkerStillMatchesOldVisibleMarkers(t *testing.T) {
	cases := []struct {
		footer string
		marker string
	}{
		{"kitsusync-send:12", ForumSendMarker(12)},
		{"ステータス：wfa · kitsusync-send:12", ForumSendMarker(12)},
		{"kitsusync-task:task-1", ForumTaskMarker("task-1")},
		{"Status: wfa · kitsusync-task:task-1", ForumTaskMarker("task-1")},
	}
	for _, c := range cases {
		if !ForumMessageHasMarker(markerMessage(c.footer), c.marker) {
			t.Fatalf("old visible marker %q not detected", c.footer)
		}
	}
	if ForumMessageHasMarker(markerMessage("kitsusync-send:123"), ForumSendMarker(12)) {
		t.Fatal("old visible marker of row 123 matched row 12")
	}
}

func TestStampForumMarkerKeepsVisibleFooterText(t *testing.T) {
	stamped := StampForumMarker([]Embed{{Footer: EmbedFooter{Text: "note"}}}, ForumSendMarker(11))
	footer := stamped[0].Footer.Text
	if got := visibleFooter(footer); got != "note" {
		t.Fatalf("visible footer = %q, want %q", got, "note")
	}
	if !strings.HasPrefix(footer, "note") {
		t.Fatalf("footer does not start with the visible text: %q", footer)
	}
	if !ForumMessageHasMarker(ForumMessage{Embeds: stamped}, ForumSendMarker(11)) {
		t.Fatal("marker lost next to an existing footer")
	}
}

func TestStampForumMarkerFitsTheFooterLimit(t *testing.T) {
	long := strings.Repeat("あ", forumFooterMaxRunes)
	stamped := StampForumMarker([]Embed{{Footer: EmbedFooter{Text: long}}}, ForumTaskMarker("task-1"))
	footer := stamped[0].Footer.Text
	if got := len([]rune(footer)); got > forumFooterMaxRunes {
		t.Fatalf("footer = %d runes, want at most %d", got, forumFooterMaxRunes)
	}
	if !ForumMessageHasMarker(ForumMessage{Embeds: stamped}, ForumTaskMarker("task-1")) {
		t.Fatal("marker lost while trimming the visible text")
	}
}

func TestStampForumMarkerLeavesTheInputAlone(t *testing.T) {
	embeds := []Embed{{Footer: EmbedFooter{Text: "note"}}}
	stamped := StampForumMarker(embeds, ForumSendMarker(11))
	if embeds[0].Footer.Text != "note" {
		t.Fatalf("input footer changed: %q", embeds[0].Footer.Text)
	}
	if stamped[0].Footer.Text == embeds[0].Footer.Text {
		t.Fatal("stamped copy is not stamped")
	}
	if got := StampForumMarker(nil, ForumSendMarker(11)); got != nil {
		t.Fatalf("empty embeds = %+v, want nil", got)
	}
	if got := StampForumMarker(embeds, ""); len(got) != 1 || got[0].Footer.Text != "note" {
		t.Fatalf("empty marker changed the embeds: %+v", got)
	}
}
