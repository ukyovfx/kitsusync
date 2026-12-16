package discord

import (
	"fmt"
	"strings"

	"app/src/model"
	"app/src/utils/commenttext"
	"app/src/utils/truncate"
)

// Forum signal messages. The first message of a thread is the card; every later
// status change is announced with one of these short messages so the thread
// reads as a timeline. Stage E will aggregate them behind the same renderer.

// ForumSignal is one rendered signal message.
type ForumSignal struct {
	Content        string
	Embeds         []Embed
	AllowedUserIDs []string
	AllowedRoleIDs []string
	// Components carries interactive rows (the handoff reply buttons);
	// signals without interaction leave it empty.
	Components []ActionRow
}

// ForumCardInput carries everything the card-shaped signal renderer needs.
// EntityType / ParentName / EntityName / TaskType come from the planned
// payload; LegacyTitle is the task row's space-joined title, the fallback for
// rows queued before the payload carried display fields. Language is the
// Production's notification language ("ja"/"en"); empty falls back to "ja".
type ForumCardInput struct {
	Intent      string
	TaskType    string
	EntityType  string
	ParentName  string
	EntityName  string
	LegacyTitle string
	Quote       string
	Submitter   string
	PublishLine string
	TaskURL     string
	StatusName  string
	Assignees   []string
	UserIDs     []string
	RoleIDs     []string
	Language    string
	// Handoff delivery facts (intent ForumIntentHandoff only).
	HandoffProductName    string
	HandoffProductVersion string
	HandoffSourceTaskType string
	HandoffSourceAuthor   string
	// HandoffEpisodeLabel marks a refired handoff ("再確定（2回目）").
	HandoffEpisodeLabel string
	// Components is attached to the signal message unchanged.
	Components []ActionRow
}

// footerLabels returns the localized footer prefixes so the forum signal
// cards and the notification card footer never drift apart.
func footerLabels(lang string) (status, assignees string) {
	return notificationText(lang, "notifications.footer_status_prefix", "Status: ", "ステータス："),
		notificationText(lang, "notifications.footer_assignees_prefix", "Assignees: ", "担当：")
}

// submitLabel is the WFA submitter line's localized prefix.
func submitLabel(lang string) string {
	return notificationText(lang, "notifications.submit_prefix", "Submitted by: ", "提出：")
}

// forumCardHeading builds the embed title in the card shape
// ("Shot / sq01 - sh002"), falling back to the legacy thread title.
func forumCardHeading(entityType, parent, task, legacyTitle string) string {
	switch {
	case entityType != "" && parent != "" && task != "":
		return entityType + " / " + parent + " - " + task
	case entityType != "" && task != "":
		return entityType + " / " + task
	case parent != "" && task != "":
		return parent + " / " + task
	case entityType != "":
		return entityType
	case parent != "":
		return parent
	case task != "":
		return task
	default:
		return legacyTitle
	}
}

// forumStatusBlock renders the status block of a status signal in the
// notification card's shape — a "### <emoji> <STATUS>" line followed by
// the action line — so forum signals and lane notifications carry the
// same structure and text sizes (owner ruling, 2026-11-24).
func forumStatusBlock(intent, lang string) string {
	switch intent {
	case model.ForumIntentStatusWFA, model.ForumIntentStatusRetake, model.ForumIntentStatusDone:
		message, emoji := localizedStatusMessageInfo(strings.ToUpper(intent), lang)
		block := "### " + emoji + " " + strings.ToUpper(intent)
		if message != "" {
			block += "\n" + message
		}
		return block
	case model.ForumIntentAssign:
		_, emoji := localizedStatusMessageInfo("TODO", lang)
		return emoji + " " + notificationText(lang, "notifications.forum_task_assigned", "You have been assigned to this task.", "このタスクの担当になりました。")
	default:
		return ""
	}
}

// forumCardDescription assembles the embed description in the unified
// card layout: the shot heading as a markdown H2 (the large line), then
// the status block or signal lines, the Kitsu link, and the
// status/assignee footer block.
func forumCardDescription(in ForumCardInput) string {
	var parts []string
	if heading := forumCardHeading(in.EntityType, in.ParentName, in.EntityName, in.LegacyTitle); heading != "" {
		parts = append(parts, "## "+heading)
	}
	switch in.Intent {
	case model.ForumIntentComment:
		if quote := firstDisplayLine(in.Quote); quote != "" {
			parts = append(parts, "💬 "+quote)
		}
	case model.ForumIntentHandoff:
		parts = append(parts, handoffSignalLines(in)...)
	case model.ForumIntentPublish:
		if in.PublishLine != "" {
			parts = append(parts, sanitizeDiscordText(in.PublishLine))
		}
	default:
		if block := forumStatusBlock(in.Intent, in.Language); block != "" {
			parts = append(parts, block)
		}
	}
	if in.Intent == model.ForumIntentStatusWFA {
		if trimmed := strings.TrimSpace(firstDisplayLine(in.Submitter)); trimmed != "" {
			parts = append(parts, submitLabel(in.Language)+sanitizeDiscordText(trimmed))
		}
	}
	if in.Intent == model.ForumIntentStatusRetake {
		if trimmed := strings.TrimSpace(firstDisplayLine(in.Quote)); trimmed != "" {
			parts = append(parts, "> "+sanitizeDiscordText(trimmed))
		}
	}
	if in.TaskURL != "" {
		parts = append(parts, "[🦊 Kitsu]("+in.TaskURL+")")
	}
	footer := forumCardFooter(in.StatusName, in.Assignees, in.Language)
	if footer != "" {
		parts = append(parts, footer)
	}
	return strings.Join(parts, "\n\n")
}

// firstDisplayLine returns the human first line of comment-derived text (a
// quote or submitter). Text with no publish-note parts is returned unchanged,
// so ordinary comments render exactly as before.
func firstDisplayLine(raw string) string {
	display := commenttext.ForDisplay(raw)
	if display == raw {
		return raw
	}
	first, _, _ := strings.Cut(display, "\n")
	return strings.TrimSpace(first)
}

// handoffSignalLines renders the delivery lines of a handoff signal: what
// arrived, and whose task it came from. The wording mirrors the handoff
// digest card so both surfaces read the same.
func handoffSignalLines(in ForumCardInput) []string {
	product := sanitizeDiscordText(strings.TrimSpace(in.HandoffProductName))
	version := sanitizeDiscordText(strings.TrimSpace(in.HandoffProductVersion))
	sourceType := sanitizeDiscordText(strings.TrimSpace(in.HandoffSourceTaskType))
	author := sanitizeDiscordText(strings.TrimSpace(in.HandoffSourceAuthor))
	var lines []string
	episodeLabel := sanitizeDiscordText(strings.TrimSpace(in.HandoffEpisodeLabel))
	if normalizeNotificationLang(in.Language) == "en" {
		head := "🔁 Handoff received"
		if product != "" {
			head += " — " + product
		}
		lines = append(lines, head)
		if episodeLabel != "" {
			lines = append(lines, episodeLabel)
		}
		if version != "" {
			lines = append(lines, "Version: "+version)
		}
		if sourceType != "" {
			if author != "" {
				lines = append(lines, "Delivered from "+author+"'s "+sourceType+" task.")
			} else {
				lines = append(lines, "Delivered from the "+sourceType+" task.")
			}
		}
		return lines
	}
	head := "🔁 素材の受け渡し"
	if product != "" {
		head += " — " + product
	}
	lines = append(lines, head)
	if episodeLabel != "" {
		lines = append(lines, episodeLabel)
	}
	if version != "" {
		lines = append(lines, "版: "+version)
	}
	if sourceType != "" {
		if author != "" {
			lines = append(lines, author+" の "+sourceType+" から届きました。")
		} else {
			lines = append(lines, sourceType+" から届きました。")
		}
	}
	return lines
}

// forumCardFooter renders the footer block: status / assignees. Japanese keeps
// the full-width colon; English uses the plain one.
func forumCardFooter(statusName string, assignees []string, lang string) string {
	statusLabel, assigneeLabel := footerLabels(lang)
	var lines []string
	if status := strings.ToLower(strings.TrimSpace(statusName)); status != "" {
		lines = append(lines, statusLabel+status)
	}
	if names := sanitizeAssigneeNames(assignees); len(names) > 0 {
		lines = append(lines, assigneeLabel+strings.Join(names, " "))
	}
	return strings.Join(lines, "\n")
}

func sanitizeAssigneeNames(names []string) []string {
	out := make([]string, 0, len(names))
	for _, name := range names {
		if trimmed := sanitizeDiscordText(strings.TrimSpace(name)); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

// RenderForumSignalCard renders a signal as a card-shaped embed. Content
// carries the mention line only; description, links and the status/assignee
// footer live in the embed. Comment and publish signals are neutral: only
// WFA / RETAKE / DONE use the status colors.
func RenderForumSignalCard(in ForumCardInput) ForumSignal {
	color := neutralEmbedColor
	if in.Intent == model.ForumIntentStatusWFA || in.Intent == model.ForumIntentStatusRetake || in.Intent == model.ForumIntentStatusDone {
		color = notificationStatusColor(in.Intent)
	}
	embed := Embed{
		Description: truncate.TruncateString(forumCardDescription(in), 4096),
		Color:       color,
		Author:      EmbedAuthor{Name: truncate.TruncateString(strings.TrimSpace(in.TaskType), 256)},
	}
	return ForumSignal{
		Content:        forumMentionText(in.UserIDs, in.RoleIDs),
		Embeds:         []Embed{embed},
		AllowedUserIDs: uniqueDiscordIDs(in.UserIDs),
		AllowedRoleIDs: uniqueDiscordRoleIDs(in.RoleIDs),
		Components:     in.Components,
	}
}

// forumMentionText builds the leading mention text for a signal.
func forumMentionText(userIDs, roleIDs []string) string {
	users := uniqueDiscordIDs(userIDs)
	roles := uniqueDiscordRoleIDs(roleIDs)
	parts := make([]string, 0, len(users)+len(roles))
	for _, id := range users {
		parts = append(parts, "<@"+id+">")
	}
	for _, id := range roles {
		parts = append(parts, "<@&"+id+">")
	}
	return strings.Join(parts, " ")
}

// ForumFirstMessage builds the starter message of a new thread from an existing
// card payload without naming anybody: the card is unchanged, only the content
// is emptied and mentions are suppressed (D-04).
func ForumFirstMessage(card Payload) ForumThreadMessage {
	return ForumFirstMessageMentions(card, nil, nil)
}

// ForumFirstMessageMentions builds the starter message of a new thread that
// already names the recipients of the transition which opened it: the content
// carries the mention line and allowed_mentions lists exactly those IDs, so the
// ping lands with the card instead of a delayed signal, and nothing else in the
// card text (@everyone, @here, role syntax) is ever parsed.
func ForumFirstMessageMentions(card Payload, userIDs, roleIDs []string) ForumThreadMessage {
	return ForumThreadMessage{
		Content:         forumMentionText(userIDs, roleIDs),
		Embeds:          card.Embeds,
		AllowedMentions: &AllowedMentions{Parse: []string{}, Users: uniqueDiscordIDs(userIDs), Roles: uniqueDiscordRoleIDs(roleIDs)},
	}
}

// ForumSignalMessage builds the request body for a signal message. No flags:
// SUPPRESS_EMBEDS would hide the whole signal, which lives in the embed.
func ForumSignalMessage(signal ForumSignal, nonce string) ForumMessageCreate {
	return ForumMessageCreate{
		Content: signal.Content,
		Embeds:  signal.Embeds,
		AllowedMentions: &AllowedMentions{
			Parse: []string{},
			Users: signal.AllowedUserIDs,
			Roles: signal.AllowedRoleIDs,
		},
		Components:   signal.Components,
		Nonce:        nonce,
		EnforceNonce: nonce != "",
	}
}

// forumNonceMaxLen is Discord's limit for message nonces.
const forumNonceMaxLen = 25

// ForumNonce derives a deterministic nonce so a retried send is deduplicated by
// Discord instead of creating a second message. Discord rejects nonces longer
// than 25 characters, so the outbox id carries the uniqueness and the task id is
// only a readable suffix.
func ForumNonce(taskID string, outboxID uint) string {
	nonce := fmt.Sprintf("kitsusync-%d", outboxID)
	if taskID == "" {
		return nonce
	}
	room := forumNonceMaxLen - len(nonce) - 1
	if room <= 0 {
		return nonce
	}
	trimmed := taskID
	if len(trimmed) > room {
		trimmed = trimmed[len(trimmed)-room:]
	}
	return nonce + "-" + trimmed
}

// Markers kitsusync stamps into the footer of the messages it posts to a forum
// so a retried send can tell from the thread itself that an earlier attempt
// already landed. Discord only deduplicates by nonce for a few minutes, and a
// listed message does not reliably echo its nonce.
//
// Users must not see the marker, so it is not written as text: the footer gains
// a run of zero-width characters that carry the marker one bit per character
// (forumHiddenZeroBit / forumHiddenOneBit), closed by forumHiddenMarkerEnd.
// These are Unicode format characters with no glyph, and Discord stores embed
// footer text as the bot sent it and returns it unchanged, so the run survives
// the read-back that detection needs. The readable prefixes below still build
// the marker string that gets encoded; they also name the visible markers older
// builds left in existing threads, which keep matching so a retry in flight
// across the upgrade still dedupes.
const (
	forumSendMarkerPrefix = "kitsusync-send:"
	forumTaskMarkerPrefix = "kitsusync-task:"
	forumMarkerSeparator  = " · "

	forumHiddenZeroBit   = '\u200b' // zero width space
	forumHiddenOneBit    = '\u2060' // word joiner
	forumHiddenMarkerEnd = '\uFEFF' // zero width no-break space

	// forumFooterMaxRunes is Discord's limit for footer text.
	forumFooterMaxRunes = 2048
)

// ForumSendMarker identifies one outbox row's message.
func ForumSendMarker(outboxID uint) string {
	return fmt.Sprintf("%s%d", forumSendMarkerPrefix, outboxID)
}

// ForumTaskMarker identifies the thread opened for one Kitsu task.
func ForumTaskMarker(taskID string) string {
	return forumTaskMarkerPrefix + strings.TrimSpace(taskID)
}

// hiddenMarkerText encodes marker as zero-width characters: eight characters
// per byte, most significant bit first, then forumHiddenMarkerEnd. The closing
// character keeps a shorter marker from matching a longer one that starts with
// it (send:12 must not match send:123).
func hiddenMarkerText(marker string) string {
	var b strings.Builder
	b.Grow(len(marker)*8 + 1)
	for _, char := range []byte(marker) {
		for bit := 7; bit >= 0; bit-- {
			if char&(1<<uint(bit)) != 0 {
				b.WriteRune(forumHiddenOneBit)
				continue
			}
			b.WriteRune(forumHiddenZeroBit)
		}
	}
	b.WriteRune(forumHiddenMarkerEnd)
	return b.String()
}

// StampForumMarker returns the embeds with marker appended to the first embed's
// footer in its hidden form. Text the footer already shows stays visible and
// unchanged; it is only shortened when the hidden run would push the footer
// past Discord's limit. The input slice is not modified.
func StampForumMarker(embeds []Embed, marker string) []Embed {
	if len(embeds) == 0 || marker == "" {
		return embeds
	}
	stamped := make([]Embed, len(embeds))
	copy(stamped, embeds)
	hidden := hiddenMarkerText(marker)
	visible := strings.TrimSpace(stamped[0].Footer.Text)
	if room := forumFooterMaxRunes - len([]rune(hidden)); len([]rune(visible)) > room {
		visible = truncate.TruncateString(visible, room)
	}
	stamped[0].Footer = EmbedFooter{Text: visible + hidden}
	return stamped
}

// ForumMessageHasMarker reports whether a posted message carries exactly the
// marker (not merely a marker that has it as a prefix, like task 12 and 123).
// Both the hidden form this build stamps and the visible form older builds left
// in existing threads are recognized.
func ForumMessageHasMarker(message ForumMessage, marker string) bool {
	if marker == "" {
		return false
	}
	hidden := hiddenMarkerText(marker)
	for _, embed := range message.Embeds {
		if strings.Contains(embed.Footer.Text, hidden) {
			return true
		}
		for _, part := range strings.Split(embed.Footer.Text, forumMarkerSeparator) {
			if strings.TrimSpace(part) == marker {
				return true
			}
		}
	}
	return false
}

// ForumArchiveMinutes returns the archive duration for a role.
func ForumArchiveMinutes(role string) int {
	if role == "done" {
		return 4320
	}
	return 10080
}

// ForumSyncPlan is the ordered set of thread changes for a status.
type ForumSyncPlan struct {
	NeedUnarchive  bool
	ArchiveMinutes int
	NeedRetag      bool
	AppliedTags    []string
}

// PlanForumSync computes the thread changes for the current role. Managed tags
// are replaced; human tags are kept. Unarchive and retag are separate calls
// because a combined PATCH hits the rate limit and archived threads reject tag
// changes.
func PlanForumSync(current ForumThread, managedTags []string, roleTag string, role string, extraTags []string) ForumSyncPlan {
	archiveMinutes := ForumArchiveMinutes(role)
	plan := ForumSyncPlan{ArchiveMinutes: archiveMinutes}
	if current.ThreadMetadata != nil && current.ThreadMetadata.Archived {
		plan.NeedUnarchive = true
	}
	managed := map[string]struct{}{}
	for _, tag := range managedTags {
		if tag != "" {
			managed[tag] = struct{}{}
		}
	}
	next := make([]string, 0, len(current.AppliedTags)+1)
	for _, tag := range current.AppliedTags {
		if _, isManaged := managed[tag]; isManaged {
			continue
		}
		next = append(next, tag)
	}
	for _, tag := range extraTags {
		if tag != "" {
			next = append(next, tag)
		}
	}
	if roleTag != "" {
		next = append(next, roleTag)
	}
	next = dedupeStrings(next)
	// Discord allows at most 5 applied tags; drop extra unmanaged tags last-in
	// first so the role tag survives.
	if len(next) > 5 {
		next = next[len(next)-5:]
		if roleTag != "" && !containsString(next, roleTag) {
			next = append(next[:4], roleTag)
		}
	}
	plan.AppliedTags = next
	plan.NeedRetag = !sameStringSet(current.AppliedTags, next)
	if current.ThreadMetadata != nil && current.ThreadMetadata.AutoArchiveDuration != archiveMinutes {
		plan.NeedRetag = true
	}
	return plan
}

// ForumSyncPatch is the patch for the retag step.
func ForumSyncPatch(plan ForumSyncPlan) ForumThreadPatch {
	appliedTags := plan.AppliedTags
	if appliedTags == nil {
		appliedTags = []string{}
	}
	return ForumThreadPatch{
		AutoArchiveDuration: &plan.ArchiveMinutes,
		AppliedTags:         &appliedTags,
	}
}

// ForumUnarchivePatch is the patch for the unarchive step.
func ForumUnarchivePatch() ForumThreadPatch {
	archived := false
	return ForumThreadPatch{Archived: &archived}
}

func dedupeStrings(values []string) []string {
	seen := map[string]struct{}{}
	out := make([]string, 0, len(values))
	for _, value := range values {
		if value == "" {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		out = append(out, value)
	}
	return out
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func sameStringSet(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	set := map[string]struct{}{}
	for _, value := range left {
		set[value] = struct{}{}
	}
	for _, value := range right {
		if _, ok := set[value]; !ok {
			return false
		}
	}
	return true
}
