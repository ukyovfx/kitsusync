package commenttext

import "testing"

// publishNote is an AYON publish comment as Kitsu stores it: the escapes are
// literal backslash-n pairs, not line breaks.
const publishNote = `kitsusync-submitter: ukyovfx\n\n| |\n|---|---| | version | 3 |\n| family | render |\n| name | renderRenderingMain |\n| product | renderRenderingMain |`

func TestForDisplayDropsPublishNoteToNothing(t *testing.T) {
	if got := ForDisplay(publishNote); got != "" {
		t.Errorf("ForDisplay(publish note) = %q, want empty", got)
	}
}

func TestForDisplayKeepsHumanRemainderWithRealBreaks(t *testing.T) {
	input := `kitsusync-submitter: ukyovfx\n\n| |\n|---|\n| version | 3 |\n\n確認お願いします\n\n\n\n\n次の行`
	want := "確認お願いします\n\n次の行"
	if got := ForDisplay(input); got != want {
		t.Errorf("ForDisplay = %q, want %q", got, want)
	}
}

func TestForDisplayLeavesPlainCommentByteIdentical(t *testing.T) {
	for _, plain := range []string{
		"ここを直してください",
		"  前後の空白は残す  ",
		"一行目\n\n\n\n三行目の前に空行が多い",
		"",
	} {
		if got := ForDisplay(plain); got != plain {
			t.Errorf("ForDisplay(%q) = %q, want unchanged", plain, got)
		}
	}
}
