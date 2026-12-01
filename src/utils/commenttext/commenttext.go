// Package commenttext prepares Kitsu comment text for human display. AYON and
// the Web Publisher write machine-readable parts (a submitter marker line and
// markdown tables for parsers) into comments; these must not reach Discord.
package commenttext

import "strings"

// SubmitterMarkerPrefix starts the machine-readable submitter line a Web
// publish writes into its comment: "kitsusync-submitter: <display name>".
const SubmitterMarkerPrefix = "kitsusync-submitter:"

// Normalize converts literal "\n" escape sequences into real line breaks and
// drops carriage returns. Comments written by the publish path can carry the
// two-character escape instead of a newline.
func Normalize(text string) string {
	text = strings.ReplaceAll(text, "\r", "")
	return strings.ReplaceAll(text, `\n`, "\n")
}

// ForDisplay returns the human-readable part of a comment. Submitter marker
// lines and markdown table rows (lines whose trimmed form starts with "|") are
// removed, literal "\n" escapes become line breaks, runs of three or more blank
// lines collapse to one, and leading and trailing blank lines are trimmed.
// Text with none of those parts is returned unchanged.
func ForDisplay(text string) string {
	normalized := Normalize(text)
	escaped := normalized != strings.ReplaceAll(text, "\r", "")
	var kept []string
	machineReadable := false
	for _, line := range strings.Split(normalized, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, SubmitterMarkerPrefix) || strings.HasPrefix(trimmed, "|") {
			machineReadable = true
			continue
		}
		kept = append(kept, line)
	}
	if !machineReadable && !escaped {
		return text
	}

	var out []string
	blankRun := 0
	for _, line := range kept {
		if strings.TrimSpace(line) == "" {
			blankRun++
			continue
		}
		// Blank lines before the first content line are dropped.
		if len(out) > 0 {
			if blankRun >= 3 {
				out = append(out, "")
			} else {
				out = append(out, make([]string, blankRun)...)
			}
		}
		blankRun = 0
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}
