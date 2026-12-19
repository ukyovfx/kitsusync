package forum

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"gorm.io/gorm"

	"app/src/api/discord"
	"app/src/model"
)

// Executor drains the forum outbox. It is single-threaded: one row at a time,
// oldest first, never two rows of the same task concurrently.

// Executor holds the dependencies of one drain pass.
type Executor struct {
	DB       *gorm.DB
	BotToken func() string
	GuildID  func() string
	// TaskURL resolves the Kitsu link for a task.
	TaskURL func(taskID string) string
	// Recipients resolves the mention targets for a signal.
	Recipients func(taskID string, payload model.ForumPostMessagePayload) (userIDs, roleIDs []string, err error)
	// RecipientsWithSuppress optionally resolves mention targets and reports
	// whether mentions were suppressed (e.g. WFA self-notification exclusion).
	RecipientsWithSuppress func(taskID string, payload model.ForumPostMessagePayload) (userIDs, roleIDs []string, suppressMentions bool, err error)
	// AssigneeNames maps the task's Kitsu assignee IDs to display names for
	// the embed footer.
	AssigneeNames func(projectID string, personIDs []string) []string
	// RenderCard renders a fresh thread starter card for a task when
	// recreating a deleted thread instead of reusing a pruned outbox row.
	RenderCard func(taskID string) (json.RawMessage, error)
	// RecordSend observes one send reaching its final outcome (delivered or
	// definitively undeliverable) so runtime stats reflect real counts.
	// Intermediate retries and by-design cancels never reach it.
	RecordSend func(sentCount, failedCount int, webhookURL, errSummary string)
	Now        func() time.Time
	// Sleep is injectable so tests do not wait for real backoff.
	Sleep func(time.Duration)
	// recipientCache reuses reviewer resolution within one drain pass, keyed
	// by production and task type, so several signals do not re-resolve.
	recipientCache map[string]resolvedRecipients
}

// forumRecipientResolutionMaxAttempts bounds the recipient-resolution retries:
// after this many claims a signal is posted without mentions so the thread at
// least documents the state change. 4 retries spend about 3.5 minutes of
// backoff before the unmentioned send.
const forumRecipientResolutionMaxAttempts = 5

// resolvedRecipients is one cached recipient resolution.
type resolvedRecipients struct {
	users    []string
	roles    []string
	suppress bool
	err      error
}

// ErrForumRateLimited ends a drain pass: Discord reported a rate limit, so the
// rest of the outbox must wait instead of being claimed and retried now.
var ErrForumRateLimited = errors.New("forum outbox drain paused by a discord rate limit")

// HealthKeyPrefix keys forum send outcomes in runtime stats per Production.
// Forum delivery has no webhook URL, so this synthetic key stands in for one.
const HealthKeyPrefix = "forum:"

// recordSend reports one definitive send outcome. Sync rows maintain thread
// metadata, not message delivery, so they never count.
func (e Executor) recordSend(row model.ForumOutbox, sent, failed int, summary string) {
	if e.RecordSend == nil || row.Kind == model.ForumOutboxSyncThread {
		return
	}
	e.RecordSend(sent, failed, e.healthKey(row.TaskID), summary)
}

// healthKey names the Production a task's send belongs to. If the task cannot
// be resolved the send still counts toward totals, just without a per-
// Production key.
func (e Executor) healthKey(taskID string) string {
	task, err := model.FindForumTaskWithError(e.DB, taskID)
	if err != nil {
		slog.Warn("Forum send stats missing production key", "error_class", "forum_task_lookup_failed", "task_id", taskID, "err", err)
		return ""
	}
	return HealthKeyPrefix + task.ProjectID
}

// Drain processes due rows until none remain runnable or the budget is spent.
func (e Executor) Drain(maxRows int) (int, error) {
	if e.DB == nil {
		return 0, nil
	}
	if e.Now == nil {
		e.Now = func() time.Time { return time.Now().UTC() }
	}
	if e.Sleep == nil {
		e.Sleep = time.Sleep
	}
	processed := 0
	e.recipientCache = map[string]resolvedRecipients{}
	for processed < maxRows {
		row, err := model.ClaimNextForumOutboxRow(e.DB, e.Now())
		if err != nil {
			return processed, err
		}
		if row == nil {
			return processed, nil
		}
		if err := e.execute(*row); err != nil {
			return processed, err
		}
		e.recordAudit(*row)
		processed++
	}
	return processed, nil
}

func (e Executor) execute(row model.ForumOutbox) error {
	token := ""
	if e.BotToken != nil {
		token = e.BotToken()
	}
	if strings.TrimSpace(token) == "" {
		return e.retryLater(row, "missing_bot_token", 10*time.Minute)
	}
	switch row.Kind {
	case model.ForumOutboxCreateThread:
		return e.executeCreateThread(row, token)
	case model.ForumOutboxSyncThread:
		return e.executeSyncThread(row, token)
	case model.ForumOutboxPostMessage:
		return e.executePostMessage(row, token)
	case model.ForumOutboxWarnMessage:
		// The flap warning message was abolished (owner ruling,
		// 2026-11-24); rows queued before the change are finished
		// without posting anything.
		return model.FinishForumOutboxRow(e.DB, row.ID, "flap_warning_abolished")
	default:
		return model.FailForumOutboxRow(e.DB, row.ID, "unsupported_kind", row.Kind)
	}
}

func (e Executor) executeCreateThread(row model.ForumOutbox, token string) error {
	var payload model.ForumCreateThreadPayload
	if err := json.Unmarshal([]byte(row.Payload), &payload); err != nil {
		return model.FailForumOutboxRow(e.DB, row.ID, "invalid_payload", err.Error())
	}
	if payload.ForumID == "" {
		return model.FailForumOutboxRow(e.DB, row.ID, "invalid_payload", "missing forum id")
	}
	var card discord.Payload
	if len(payload.Card) > 0 {
		if err := json.Unmarshal(payload.Card, &card); err != nil {
			return model.FailForumOutboxRow(e.DB, row.ID, "invalid_payload", err.Error())
		}
	}
	if CardEmbedEmpty(card) {
		// A row queued with an empty embed (rendered while the template
		// files were unreadable) can never be posted: Discord rejects it.
		// Open the thread with a minimal valid card carrying the task's
		// title instead of failing the creation for good.
		card = discord.Payload{Embeds: []discord.Embed{{Title: payload.Name}}}
	}
	// The first message carries its task's hidden marker, so a retried create
	// can tell this task's thread from another task's thread with the same
	// (truncated) title.
	taskMarker := discord.ForumTaskMarker(row.TaskID)
	card.Embeds = discord.StampForumMarker(card.Embeds, taskMarker)
	// The card of a thread opened by a trigger transition pings the people the
	// status signal of that transition would ping: the reviewer chain for WFA,
	// the assignees for RETAKE/DONE (D-04 used to leave it mention-free, which
	// lost the reviewer ping whenever the status moved again inside the
	// aggregation window).
	mentionUsers, mentionRoles := e.threadCreationMentions(row, payload.Role)
	body := discord.ForumThreadCreate{
		Name:                payload.Name,
		AutoArchiveDuration: payload.ArchiveMinutes,
		Message:             discord.ForumFirstMessageMentions(card, mentionUsers, mentionRoles),
	}
	if tag := e.roleTag(payload.ForumID, payload.Role); tag != "" {
		body.AppliedTags = []string{tag}
	}
	// A retried create may already have succeeded before the crash: adopt the
	// existing thread instead of opening a duplicate.
	if row.Attempts > 1 {
		if existingID, found := e.findExistingThread(token, payload.ForumID, payload.Name, taskMarker); found {
			e.recordCreationMentions(row, mentionUsers, mentionRoles)
			e.recordSend(row, 1, 0, "")
			return model.SetForumTaskThread(e.DB, row.TaskID, payload.ForumID, existingID, row.ID)
		}
	}
	thread, err := discord.CreateForumThread(token, payload.ForumID, body)
	if err != nil && len(body.AppliedTags) > 0 {
		var apiErr *discord.ForumAPIError
		if errors.As(err, &apiErr) && apiErr.ErrorClass() == "invalid_request" {
			slog.Warn("Forum thread creation returned 400 with tags; retrying once without tags",
				"error_class", "forum_create_tag_fallback",
				"task_id", row.TaskID,
				"forum_id", payload.ForumID,
				"tags", body.AppliedTags,
				"err", apiErr)
			body.AppliedTags = nil
			thread, err = discord.CreateForumThread(token, payload.ForumID, body)
		}
	}
	if err != nil {
		return e.handleFailure(row, err)
	}
	e.recordCreationMentions(row, mentionUsers, mentionRoles)
	e.recordSend(row, 1, 0, "")
	return model.SetForumTaskThread(e.DB, row.TaskID, payload.ForumID, thread.ID, row.ID)
}

// threadCreationMentions resolves the recipients the first message of a new
// thread should name: the same set the status signal of the opening transition
// mentions for that role (WFA reviewer chain, RETAKE/DONE assignees, both with
// the same assignee exclusion). A resolution failure returns no mentions at
// all — the card is still posted, and the queued status signal retries the
// resolution on its own schedule — so a transient lookup never blocks the
// thread.
func (e Executor) threadCreationMentions(row model.ForumOutbox, role string) ([]string, []string) {
	intent := intentForRole(role)
	if intent == "" || (e.Recipients == nil && e.RecipientsWithSuppress == nil) {
		return nil, nil
	}
	task, err := model.FindForumTaskWithError(e.DB, row.TaskID)
	if err != nil {
		slog.Warn("Forum creation card recipients unresolved: task lookup failed",
			"error_class", "forum_creation_mention_resolve_failed",
			"task_id", row.TaskID,
			"err", err)
		return nil, nil
	}
	users, roles, suppress, err := e.resolveRecipients(row, task, model.ForumPostMessagePayload{Intent: intent})
	if err != nil {
		slog.Warn("Forum creation card recipients unresolved; posting the card without mentions",
			"error_class", "forum_creation_mention_resolve_failed",
			"task_id", row.TaskID,
			"err", err)
		return nil, nil
	}
	if suppress {
		return nil, nil
	}
	return users, roles
}

// recordCreationMentions keeps the IDs the first message named on the creation
// row, so the status signal of the same transition can tell its ping already
// happened. An empty set is not recorded: the row then carries no mentions and
// the signal pings as usual.
func (e Executor) recordCreationMentions(row model.ForumOutbox, users, roles []string) {
	if len(users)+len(roles) == 0 {
		return
	}
	if err := model.RecordForumThreadCreationMentions(e.DB, row.ID, users, roles); err != nil {
		slog.Warn("Forum creation card mentions could not be recorded",
			"error_class", "forum_creation_mention_record_failed",
			"task_id", row.TaskID,
			"err", err)
	}
}

// findExistingThread looks for a thread this Bot already opened for the task,
// so a create retried after a crash does not post the card twice. A matching
// name is only a candidate: titles are truncated, so another task's thread can
// share one. The thread is adopted only when its first message also carries
// this task's marker.
func (e Executor) findExistingThread(token, forumID, name, taskMarker string) (string, bool) {
	guildID := e.guildForForum(forumID)
	if guildID == "" {
		// Without a resolvable guild the duplicate search cannot run: skip it
		// so the retry falls through to a normal create attempt instead of
		// panicking on a missing lookup.
		return "", false
	}
	threads, err := discord.ListActiveGuildThreads(token, guildID)
	if err == nil {
		for _, thread := range threads {
			if thread.ParentID == forumID && thread.Name == name && e.threadStartsWithMarker(token, thread.ID, taskMarker) {
				return thread.ID, true
			}
		}
	}
	archived, err := discord.ListArchivedForumThreads(token, forumID)
	if err != nil {
		return "", false
	}
	for _, thread := range archived {
		if thread.Name == name && e.threadStartsWithMarker(token, thread.ID, taskMarker) {
			return thread.ID, true
		}
	}
	return "", false
}

// threadStartsWithMarker reports whether the thread's first message carries the
// marker. A first message that cannot be read does not prove the thread is
// ours, so it is not adopted.
func (e Executor) threadStartsWithMarker(token, threadID, marker string) bool {
	starter, err := discord.GetForumThreadStarterMessage(token, threadID)
	if err != nil {
		slog.Warn("forum thread starter message unreadable", "thread_id", threadID, "error_class", fmt.Sprintf("%T", err))
		return false
	}
	return discord.ForumMessageHasMarker(starter, marker)
}

// alreadyPostedMessage looks through the thread's recent messages for this
// row's send marker. Discord's nonce dedupe lasts only a few minutes, so a
// resend scheduled later (backoff up to 10 minutes, or a restart) must check
// the thread itself. A listing that fails is logged and the send goes ahead:
// the nonce still covers the short window.
func (e Executor) alreadyPostedMessage(token, threadID string, row model.ForumOutbox) (string, bool) {
	messages, err := discord.ListForumThreadMessages(token, threadID, 50)
	if err != nil {
		slog.Warn("forum thread messages unreadable before resend", "task_id", row.TaskID, "row_id", row.ID, "error_class", fmt.Sprintf("%T", err))
		return "", false
	}
	marker := discord.ForumSendMarker(row.ID)
	for _, message := range messages {
		if discord.ForumMessageHasMarker(message, marker) {
			return message.ID, true
		}
	}
	return "", false
}

// guildForForum resolves the guild a forum channel belongs to: the
// production's forum settings first, then the project's guild, then the
// Executor-wide GuildID. Empty means the search above is skipped safely.
func (e Executor) guildForForum(forumID string) string {
	settings, ok, err := model.LoadProductionForumSettings(e.DB, e.productionForForum(forumID))
	if err == nil && ok {
		if guild := strings.TrimSpace(settings.Config.GuildID); guild != "" {
			return guild
		}
		if p := model.FindProjectByKitsuID(e.DB, settings.Config.ProductionID); p != nil && strings.TrimSpace(p.DiscordGuildID) != "" {
			return strings.TrimSpace(p.DiscordGuildID)
		}
	}
	if e.GuildID != nil {
		return strings.TrimSpace(e.GuildID())
	}
	return ""
}

func (e Executor) executeSyncThread(row model.ForumOutbox, token string) error {
	task, err := model.FindForumTaskWithError(e.DB, row.TaskID)
	if err != nil {
		// Only a task that is really gone is missing_task: a transient error
		// (SQLITE_BUSY and friends) must be retried, not failed forever.
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return model.FailForumOutboxRow(e.DB, row.ID, "missing_task", row.TaskID)
		}
		return model.RetryForumOutboxRow(e.DB, row.ID, "transient", e.Now().Add(backoffFor(row.Attempts)))
	}
	if task.ThreadID == nil || *task.ThreadID == "" {
		return model.FinishForumOutboxRow(e.DB, row.ID, "no_thread")
	}
	threadID := *task.ThreadID
	// Re-read the ledger so a status change that arrived while the row waited is
	// applied in one pass.
	role, forumID, err := e.currentRoleAndForum(task)
	if err != nil {
		return model.FailForumOutboxRow(e.DB, row.ID, "missing_settings", err.Error())
	}
	thread, err := discord.GetForumThread(token, threadID)
	if err != nil {
		return e.handleFailure(row, err)
	}
	plan := discord.PlanForumSync(thread, e.managedTags(forumID), e.roleTag(forumID, role), role, nil)
	if plan.NeedUnarchive {
		if err := discord.PatchForumThread(token, threadID, discord.ForumUnarchivePatch()); err != nil {
			return e.handleFailure(row, err)
		}
	}
	if plan.NeedRetag {
		if err := discord.PatchForumThread(token, threadID, discord.ForumSyncPatch(plan)); err != nil {
			return e.handleFailure(row, err)
		}
	}
	return model.FinishForumOutboxRow(e.DB, row.ID, "synced")
}

func (e Executor) executePostMessage(row model.ForumOutbox, token string) error {
	var payload model.ForumPostMessagePayload
	if err := json.Unmarshal([]byte(row.Payload), &payload); err != nil {
		return model.FailForumOutboxRow(e.DB, row.ID, "invalid_payload", err.Error())
	}
	task, err := model.FindForumTaskWithError(e.DB, row.TaskID)
	if err != nil {
		// Only a task that is really gone is missing_task: a transient error
		// (SQLITE_BUSY and friends) must be retried, not failed forever.
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return model.FailForumOutboxRow(e.DB, row.ID, "missing_task", row.TaskID)
		}
		return model.RetryForumOutboxRow(e.DB, row.ID, "transient", e.Now().Add(backoffFor(row.Attempts)))
	}
	if task.ThreadID == nil || *task.ThreadID == "" {
		return model.CancelForumOutboxRow(e.DB, row.ID, "no_thread")
	}
	// The mention window coalesces every status change of a task into one
	// row, so the payload's intent is stale by the time the row runs. The
	// ledger's current status decides what is said: a status that is no
	// longer a trigger, or a return to the status the window opened from,
	// cancels the mention instead of repeating it.
	switch payload.Intent {
	case model.ForumIntentStatusWFA, model.ForumIntentStatusRetake, model.ForumIntentStatusDone:
		role, _, err := e.currentRoleAndForum(task)
		if err != nil {
			return model.FailForumOutboxRow(e.DB, row.ID, "missing_settings", err.Error())
		}
		if !IsTriggerRole(role) {
			return model.CancelForumOutboxRow(e.DB, row.ID, "not_trigger")
		}
		if payload.BaseStatusID != "" && task.StatusID == payload.BaseStatusID {
			return model.CancelForumOutboxRow(e.DB, row.ID, "round_trip")
		}
		payload.Intent = intentForRole(role)
	case model.ForumIntentHandoff:
		if payload.HandoffSourceTaskID != "" {
			sourceTask, err := model.FindForumTaskWithError(e.DB, payload.HandoffSourceTaskID)
			if err == nil {
				role, _, roleErr := e.currentRoleAndForum(sourceTask)
				if roleErr == nil && role != model.ForumRoleDone {
					q := e.DB.Model(&model.HandoffEvent{}).
						Where("source_task_id = ? AND notify_task_id = ? AND state IN ?",
							payload.HandoffSourceTaskID, row.TaskID, []string{model.HandoffEventPending, model.HandoffEventNotified})
					switch {
					case payload.HandoffEpisodeKey != "":
						q = q.Where("episode_key = ?", payload.HandoffEpisodeKey)
					case payload.HandoffCommentID != "":
						q = q.Where("comment_id = ?", payload.HandoffCommentID)
					}
					_ = q.Update("state", model.HandoffEventCancelled).Error
					return model.CancelForumOutboxRow(e.DB, row.ID, "source_reverted")
				}
			}
		}
	}
	var userIDs, roleIDs []string
	// A row with SuppressMentions posts without pinging anyone (fixes C-8 /
	// C-9): the timeline entry matters, the ping does not. The publish trace
	// is abolished; legacy queued publish rows still post silently.
	if payload.Intent != model.ForumIntentPublish && !payload.SuppressMentions && (e.RecipientsWithSuppress != nil || e.Recipients != nil) {
		users, roles, suppress, err := e.resolveRecipients(row, task, payload)
		dedupedByWFA := false
		if err == nil && payload.Intent == model.ForumIntentComment && len(users) > 0 {
			before := len(users)
			users = excludeIDs(users, e.wfaMentionsInWindow(row, task, payload))
			dedupedByWFA = before > 0 && len(users)+len(roles) == 0
		}
		// A status signal that announces the same transition the thread
		// creation card already announced keeps its timeline entry but not the
		// ping: the card named these people when the thread opened.
		if err == nil && isStatusIntent(payload.Intent) && len(users)+len(roles) > 0 {
			if createUsers, createRoles := e.creationCardMentions(row, payload); len(createUsers)+len(createRoles) > 0 {
				users = excludeIDs(users, createUsers)
				roles = excludeIDs(roles, createRoles)
				if len(users)+len(roles) == 0 {
					slog.Info("Forum status signal repeats the thread creation card's mentions; posting without a ping",
						"error_class", "forum_creation_mention_dedupe",
						"task_id", row.TaskID,
						"intent", payload.Intent)
					suppress = true
				}
			}
		}
		switch {
		case err != nil:
			if row.Attempts >= forumRecipientResolutionMaxAttempts {
				slog.Warn("Forum recipients still unresolved; sending the signal without mentions",
					"error_class", "forum_recipient_resolution_failed",
					"task_id", row.TaskID,
					"attempts", row.Attempts,
					"err", err)
			} else {
				slog.Warn("Forum recipients unresolved; retrying later",
					"error_class", "forum_recipient_resolution_failed",
					"task_id", row.TaskID,
					"attempts", row.Attempts,
					"err", err)
				return e.retryLater(row, "forum_recipient_resolution_failed", backoffFor(row.Attempts))
			}
		case len(users)+len(roles) == 0 && !suppress:
			// D-06: with nobody to mention the message would only add noise.
			slog.Info("Forum signal dropped: no recipients",
				"error_class", "forum_no_recipient",
				"task_id", row.TaskID,
				"intent", payload.Intent)
			signalKind := "status"
			switch payload.Intent {
			case model.ForumIntentHandoff:
				signalKind = "handoff"
			case model.ForumIntentComment:
				signalKind = "comment_mention"
			}
			reason := "no_recipient"
			if dedupedByWFA {
				reason = "duplicate_wfa_signal"
			}
			_ = model.RecordNotificationDecision(e.DB, model.NotificationDecision{
				ProductionID:   task.ProjectID,
				TaskID:         row.TaskID,
				TaskTypeName:   payload.TaskType,
				EntityName:     payload.EntityName,
				SignalKind:     signalKind,
				RuleID:         "executor." + payload.Intent,
				Facts:          model.DecisionFactsJSON(map[string]interface{}{"intent": payload.Intent, "outbox_id": row.ID}),
				Outcome:        model.DecisionOutcomeSuppressed,
				SuppressReason: reason,
				RefID:          task.StatusID,
			})
			return model.CancelForumOutboxRow(e.DB, row.ID, reason)
		default:
			userIDs, roleIDs = users, roles
		}
	}
	url := ""
	if e.TaskURL != nil {
		url = e.TaskURL(row.TaskID)
	}
	// The card's language is the Production's notification language; tasks
	// of unknown Productions fall back to Japanese.
	language := productionLanguage(e.DB, task.ProjectID)
	// The footer's ステータス value is the send-time status for status
	// signals (the intent was re-derived above); comment and publish rows
	// keep the plan-time name.
	statusValue := payload.StatusName
	switch payload.Intent {
	case model.ForumIntentStatusWFA, model.ForumIntentStatusRetake, model.ForumIntentStatusDone:
		statusValue = payload.Intent
	}
	var assignees []string
	if e.AssigneeNames != nil {
		assignees = e.AssigneeNames(task.ProjectID, model.ForumAssigneeIDs(task))
	}
	signal := discord.RenderForumSignalCard(discord.ForumCardInput{
		Intent:                payload.Intent,
		TaskType:              payload.TaskType,
		EntityType:            payload.EntityType,
		ParentName:            payload.ParentName,
		EntityName:            payload.EntityName,
		LegacyTitle:           task.Title,
		Quote:                 payload.Quote,
		Submitter:             payload.Submitter,
		PublishLine:           payload.PublishLine,
		TaskURL:               url,
		StatusName:            statusValue,
		Assignees:             assignees,
		UserIDs:               userIDs,
		RoleIDs:               roleIDs,
		Language:              language,
		HandoffProductName:    payload.HandoffProductName,
		HandoffProductVersion: payload.HandoffProductVersion,
		HandoffSourceTaskType: payload.HandoffSourceTaskType,
		HandoffSourceAuthor:   payload.HandoffSourceAuthor,
		HandoffEpisodeLabel:   payload.HandoffEpisodeLabel,
		Components:            handoffComponents(payload),
	})
	// The bare card is what the starter mirrors below; the signal adds its
	// send marker on top of a copy (StampForumMarker does not modify input).
	cardEmbeds := signal.Embeds
	signal.Embeds = discord.StampForumMarker(cardEmbeds, discord.ForumSendMarker(row.ID))
	body := discord.ForumSignalMessage(signal, discord.ForumNonce(row.TaskID, row.ID))
	if err := model.StoreForumOutboxRendered(e.DB, row.ID, signal.Content); err != nil {
		return err
	}
	if row.Attempts > 1 {
		if postedID, posted := e.alreadyPostedMessage(token, *task.ThreadID, row); posted {
			e.recordSend(row, 1, 0, "")
			e.syncStarterCard(token, row, task, payload, cardEmbeds)
			return model.FinishForumOutboxRow(e.DB, row.ID, "message="+postedID)
		}
	}
	msg, err := discord.PostForumMessage(token, *task.ThreadID, body)
	if err != nil {
		return e.handleFailure(row, err)
	}
	e.recordSend(row, 1, 0, "")
	e.syncStarterCard(token, row, task, payload, cardEmbeds)
	return model.FinishForumOutboxRow(e.DB, row.ID, "message="+msg.ID)
}

// syncStarterCard mirrors a just-posted status signal onto its thread's starter
// message. Discord's forum list preview shows the starter, not the latest
// message, so without the edit the list keeps announcing the transition that
// opened the thread while the thread itself carries newer signals. The signal
// message stays: it carries the mention ping, and an edit never pings. A failed
// edit is logged and never blocks, retries or duplicates the signal.
func (e Executor) syncStarterCard(token string, row model.ForumOutbox, task model.ForumTask, payload model.ForumPostMessagePayload, cardEmbeds []discord.Embed) {
	if !isStatusIntent(payload.Intent) || task.ThreadID == nil || *task.ThreadID == "" || len(cardEmbeds) == 0 {
		return
	}
	// A forum thread's starter message shares its id with the thread
	// (discord.GetForumThreadStarterMessage), and the ledger stores no
	// separate starter id.
	threadID := *task.ThreadID
	// The starter keeps the task marker the creation stamped on it, so a
	// retried create still recognises its thread. The send marker stays on the
	// signal alone: an edited starter must never read back as this row's send.
	err := discord.EditForumMessage(token, threadID, threadID, discord.ForumMessageEdit{
		Content:         "",
		Embeds:          discord.StampForumMarker(cardEmbeds, discord.ForumTaskMarker(row.TaskID)),
		AllowedMentions: &discord.AllowedMentions{Parse: []string{}},
	})
	if err != nil {
		slog.Warn("Forum thread starter card not updated to the latest signal",
			"error_class", "forum_starter_edit_failed",
			"task_id", row.TaskID,
			"thread_id", threadID,
			"intent", payload.Intent,
			"err", err)
	}
}

// resolveRecipients calls the configured resolver, reusing the result within
// the same drain pass for WFA signals of one (production, task type): the
// reviewer lookup is external, so several signals must not re-resolve it.
func (e Executor) resolveRecipients(row model.ForumOutbox, task model.ForumTask, payload model.ForumPostMessagePayload) ([]string, []string, bool, error) {
	call := func() ([]string, []string, bool, error) {
		if e.RecipientsWithSuppress != nil {
			return e.RecipientsWithSuppress(row.TaskID, payload)
		}
		users, roles, err := e.Recipients(row.TaskID, payload)
		return users, roles, false, err
	}
	if payload.Intent != model.ForumIntentStatusWFA {
		return call()
	}
	key := task.ProjectID + "\x00" + task.TaskTypeID + "\x00" + strings.Join(model.ForumAssigneeIDs(task), ",")
	if cached, ok := e.recipientCache[key]; ok {
		return cached.users, cached.roles, cached.suppress, cached.err
	}
	users, roles, suppress, err := call()
	e.recipientCache[key] = resolvedRecipients{users: users, roles: roles, suppress: suppress, err: err}
	return users, roles, suppress, err
}

// isStatusIntent reports whether an intent announces a status transition, the
// rows a thread creation card may already have announced.
func isStatusIntent(intent string) bool {
	switch intent {
	case model.ForumIntentStatusWFA, model.ForumIntentStatusRetake, model.ForumIntentStatusDone:
		return true
	}
	return false
}

// creationCardMentions returns the user and role IDs the thread creation card
// named inside this aggregation window. Only a card that announced the same
// role counts: when the status moved again inside the window (WFA then RETAKE),
// the later signal announces a new state and keeps its own mentions.
func (e Executor) creationCardMentions(row model.ForumOutbox, payload model.ForumPostMessagePayload) ([]string, []string) {
	ref := payload.WindowOpenedAt
	if ref.IsZero() {
		ref = row.CreatedAt
	}
	var createRow model.ForumOutbox
	err := e.DB.Where(
		"task_id = ? AND kind = ? AND state = ? AND created_at >= ?",
		row.TaskID,
		model.ForumOutboxCreateThread,
		model.ForumOutboxDone,
		ref.Add(-model.ForumMentionWindow),
	).Order("id desc").First(&createRow).Error
	if err != nil {
		return nil, nil
	}
	var createPayload model.ForumCreateThreadPayload
	if err := json.Unmarshal([]byte(createRow.Payload), &createPayload); err != nil {
		return nil, nil
	}
	if intentForRole(createPayload.Role) != payload.Intent {
		return nil, nil
	}
	return createPayload.MentionUsers, createPayload.MentionRoles
}

// wfaMentionsInWindow returns the Discord user IDs a WFA status signal in the
// same aggregation window will mention, so a paired comment signal does not
// ping the same reviewers twice (C-7 extended to WFA).
func (e Executor) wfaMentionsInWindow(row model.ForumOutbox, task model.ForumTask, payload model.ForumPostMessagePayload) []string {
	ref := payload.WindowOpenedAt
	if ref.IsZero() {
		ref = row.CreatedAt
	}
	var statusRow model.ForumOutbox
	err := e.DB.Where(
		"task_id = ? AND coalesce_key = ? AND state IN ? AND created_at >= ?",
		row.TaskID,
		model.ForumStatusCoalesceKey(row.TaskID),
		[]string{model.ForumOutboxPending, model.ForumOutboxSending, model.ForumOutboxDone},
		ref.Add(-model.ForumMentionWindow),
	).Order("id desc").First(&statusRow).Error
	if err != nil {
		return nil
	}
	var statusPayload model.ForumPostMessagePayload
	if err := json.Unmarshal([]byte(statusRow.Payload), &statusPayload); err != nil {
		return nil
	}
	if statusPayload.Intent != model.ForumIntentStatusWFA {
		return nil
	}
	wfaUsers, _, _, wfaErr := e.resolveRecipients(row, task, model.ForumPostMessagePayload{Intent: model.ForumIntentStatusWFA})
	if wfaErr != nil {
		return nil
	}
	return wfaUsers
}

// handleFailure classifies an API error and schedules the row accordingly.
func (e Executor) handleFailure(row model.ForumOutbox, err error) error {
	var apiErr *discord.ForumAPIError
	if errors.As(err, &apiErr) {
		switch apiErr.ErrorClass() {
		case "rate_limited":
			wait := apiErr.RetryAfterDuration()
			if wait <= 0 {
				wait = 5 * time.Second
			}
			if wait > 10*time.Minute {
				wait = 10 * time.Minute
			}
			if err := model.ReleaseForumOutboxRow(e.DB, row.ID, e.Now().Add(wait)); err != nil {
				return err
			}
			return ErrForumRateLimited
		case "missing_destination":
			if row.Kind == model.ForumOutboxCreateThread {
				e.recordSend(row, 0, 1, "missing_destination")
				return model.FailForumOutboxRow(e.DB, row.ID, "missing_destination", apiErr.Error())
			}
			return e.recreateThread(row, apiErr)
		case "missing_permission":
			if row.Kind == model.ForumOutboxSyncThread {
				slog.Error("Forum thread sync lacks Discord permission",
					"error_class", "forum_missing_permission",
					"task_id", row.TaskID,
					"err", apiErr,
				)
				return model.FailForumOutboxRow(e.DB, row.ID, "missing_permission", "Manage Threads required")
			}
			return e.retryLater(row, "missing_permission", 10*time.Minute)
		case "invalid_request":
			e.recordSend(row, 0, 1, "invalid_request")
			return model.FailForumOutboxRow(e.DB, row.ID, "invalid_request", apiErr.Error())
		default:
			return e.retryLater(row, apiErr.ErrorClass(), backoffFor(row.Attempts))
		}
	}
	if errors.Is(err, context.Canceled) {
		return model.RetryForumOutboxRow(e.DB, row.ID, "transient", e.Now().Add(backoffFor(row.Attempts)))
	}
	return e.retryLater(row, "transient", backoffFor(row.Attempts))
}

// recreateThread drops a thread that no longer exists and queues a new one.
func (e Executor) recreateThread(row model.ForumOutbox, apiErr *discord.ForumAPIError) error {
	generation, err := model.ClearForumTaskThread(e.DB, row.TaskID)
	if err != nil {
		e.recordSend(row, 0, 1, "missing_destination")
		return model.FailForumOutboxRow(e.DB, row.ID, "missing_destination", apiErr.Error())
	}
	if generation > 3 {
		e.recordSend(row, 0, 1, "missing_destination")
		return model.FailForumOutboxRow(e.DB, row.ID, "missing_destination", "thread lost repeatedly")
	}
	// A sync row whose thread is gone needs a replacement too: without it the
	// task keeps a cleared thread and never posts again.
	task, err := model.FindForumTaskWithError(e.DB, row.TaskID)
	if err != nil {
		return model.FailForumOutboxRow(e.DB, row.ID, "missing_settings", err.Error())
	}
	role, forumID, err := e.currentRoleAndForum(task)
	if err != nil {
		return model.FailForumOutboxRow(e.DB, row.ID, "missing_settings", err.Error())
	}
	if err := e.queueReplacementThread(row, task, forumID, role, generation); err != nil {
		return model.RetryForumOutboxRow(e.DB, row.ID, "transient", e.Now().Add(backoffFor(row.Attempts)))
	}
	e.recordSend(row, 0, 1, "thread_lost")
	return model.CancelForumOutboxRow(e.DB, row.ID, "thread_lost")
}

// queueReplacementThread builds a fresh create payload from the ledger's
// ForumTask.Title and current card renderer instead of borrowing a prior
// outbox row that may have been pruned after 30 days.
func (e Executor) queueReplacementThread(row model.ForumOutbox, task model.ForumTask, forumID, role string, generation int) error {
	name := strings.TrimSpace(task.Title)
	if name == "" {
		name = row.TaskID
	}
	var card json.RawMessage
	if e.RenderCard != nil {
		if rendered, err := e.RenderCard(row.TaskID); err == nil && len(rendered) > 0 {
			card = rendered
		}
	}
	if len(card) == 0 {
		if encodedCard, err := json.Marshal(discord.Payload{
			Embeds:          []discord.Embed{{Title: name}},
			AllowedMentions: &discord.AllowedMentions{Parse: []string{}, Users: []string{}, Roles: []string{}},
		}); err == nil {
			card = encodedCard
		}
	}
	payload := model.ForumCreateThreadPayload{
		ForumID:        forumID,
		Name:           name,
		Role:           role,
		ArchiveMinutes: model.ForumArchiveMinutesForRole(role),
		Card:           card,
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	now := e.Now()
	_, err = model.EnqueueForumOutbox(e.DB, model.ForumOutbox{
		TaskID:    row.TaskID,
		Kind:      model.ForumOutboxCreateThread,
		DedupeKey: model.ForumCreateThreadDedupeKey(row.TaskID, generation),
		Payload:   string(encoded),
		State:     model.ForumOutboxPending,
		NotBefore: now,
		CreatedAt: now,
	})
	if errors.Is(err, model.ErrForumOutboxDuplicate) {
		return nil
	}
	return err
}

func (e Executor) retryLater(row model.ForumOutbox, class string, wait time.Duration) error {
	if row.Attempts >= model.ForumMaxAttempts {
		slog.Error("Forum outbox delivery failed: retry budget exhausted",
			"error_class", class,
			"task_id", row.TaskID,
			"kind", row.Kind,
			"attempts", row.Attempts,
		)
		e.recordSend(row, 0, 1, class)
		return model.FailForumOutboxRow(e.DB, row.ID, class, "retry budget exhausted")
	}
	slog.Error("Forum outbox delivery retrying later",
		"error_class", class,
		"task_id", row.TaskID,
		"kind", row.Kind,
		"attempts", row.Attempts,
		"wait", wait,
	)
	return model.RetryForumOutboxRow(e.DB, row.ID, class, e.Now().Add(wait))
}

func backoffFor(attempts int) time.Duration {
	wait := 5 * time.Second
	for i := 1; i < attempts && wait < 10*time.Minute; i++ {
		wait *= 3
	}
	if wait > 10*time.Minute {
		wait = 10 * time.Minute
	}
	return wait
}

// roleTag and managedTags read the Production settings for a forum.
func (e Executor) roleTag(forumID, role string) string {
	if forumID == "" || role == "" {
		return ""
	}
	settings, ok, err := model.LoadProductionForumSettings(e.DB, e.productionForForum(forumID))
	if err != nil || !ok {
		return ""
	}
	for _, tag := range settings.Tags {
		if tag.ForumChannelID == forumID && tag.Role == role {
			return tag.TagID
		}
	}
	return ""
}

func (e Executor) managedTags(forumID string) []string {
	settings, ok, err := model.LoadProductionForumSettings(e.DB, e.productionForForum(forumID))
	if err != nil || !ok {
		return nil
	}
	var tags []string
	for _, tag := range settings.Tags {
		if tag.ForumChannelID == forumID && tag.TagID != "" {
			tags = append(tags, tag.TagID)
		}
	}
	return tags
}

// productionForForum finds the Production that routes to a forum channel.
func (e Executor) productionForForum(forumID string) string {
	var route model.ProductionForumRoute
	if err := e.DB.Where("forum_channel_id = ?", forumID).First(&route).Error; err != nil {
		return ""
	}
	return route.ProductionID
}

// currentRoleAndForum resolves the role and forum for a task's current status.
func (e Executor) currentRoleAndForum(task model.ForumTask) (string, string, error) {
	settings, ok, err := model.LoadProductionForumSettings(e.DB, task.ProjectID)
	if err != nil {
		return "", "", err
	}
	if !ok {
		return "", "", fmt.Errorf("forum settings missing for %s", task.ProjectID)
	}
	policies, err := model.LoadStudioStatusPolicies(e.DB)
	if err != nil {
		return "", "", err
	}
	role := ""
	if policy, ok := policies[task.StatusID]; ok {
		role = model.StatusNatureRole(policy.Nature)
	}
	forumID := task.ForumID
	if forumID == "" {
		for _, route := range settings.Routes {
			if route.TaskTypeID == task.TaskTypeID {
				forumID = route.ForumChannelID
				break
			}
		}
	}
	return role, forumID, nil
}

// ReconcileSendingRows re-queues rows left in flight by a crash. Idempotent
// operations (sync) are simply retried; create/post rows are retried too, but
// the nonce and the title check keep the duplicate risk bounded.
func ReconcileSendingRows(db *gorm.DB) error {
	rows, err := model.ListForumOutboxSending(db)
	if err != nil {
		return err
	}
	for _, row := range rows {
		if err := model.ResetForumOutboxToPending(db, row.ID, "reconciled_after_restart"); err != nil {
			return err
		}
	}
	return nil
}

// StatusIsRetryable reports whether an HTTP status is worth retrying.
func StatusIsRetryable(status int) bool {
	return status == http.StatusTooManyRequests || status >= 500
}

// handoffComponents decodes the pre-built action rows of a handoff payload;
// other intents carry none, and a broken payload degrades to no buttons
// instead of failing the signal itself.
func handoffComponents(payload model.ForumPostMessagePayload) []discord.ActionRow {
	if payload.Intent != model.ForumIntentHandoff || len(payload.Components) == 0 {
		return nil
	}
	var rows []discord.ActionRow
	if err := json.Unmarshal(payload.Components, &rows); err != nil {
		return nil
	}
	return rows
}
