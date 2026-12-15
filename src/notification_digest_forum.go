package main

import (
	"app/src/api/discord"
	"app/src/model"
	"app/src/setup"
	"app/src/utils/config"
	"context"
	"encoding/json"
	"fmt"
	"gorm.io/gorm"
	"log/slog"
	"sort"
	"strconv"
	"strings"
	"time"
)

// The forum digest reads the forum ledger instead of the lane observation
// table: a forum-mode Production's unresolved work is whatever still sits in a
// trigger role on a task that has a post. Items are grouped per person, so a
// person only hears about their own queue.
const (
	digestCatchupUntilHourJST = 12
	// The forum digest marks its own day: the lane digest runs first for the
	// same person and Production, and a shared marker would suppress this one.
	forumDigestLastSentDateSettingKey = "digest.forum.last_sent_date."
	// digest.forum.done.<project> = today marks the whole day as finished for
	// a Production so a poll after 09:00 neither recomputes the recipients
	// (external reads) nor writes an audit row.
	forumDigestDoneSettingKey = "digest.forum.done."
	// digest.forum.failed.<project>.<discord id> = "<date>:<count>" counts the
	// failed DM attempts of one recipient on one day. A destination that
	// always refuses DMs would otherwise be retried on every poll until the
	// catch-up hour, reopening the DM and recomputing the whole recipient list
	// each time; the recipient is skipped after forumDigestMaxFailures and a
	// new date resets the count.
	forumDigestFailuresSettingKey = "digest.forum.failed."
	forumDigestMaxFailures        = 3
)

// forumDigestFailuresToday returns how often a recipient's DM failed today. A
// counter from an earlier day reads as zero so the morning starts fresh.
func forumDigestFailuresToday(db *gorm.DB, key, today string) int {
	date, count, ok := strings.Cut(model.GetSetting(db, key), ":")
	if !ok || date != today {
		return 0
	}
	failures, err := strconv.Atoi(count)
	if err != nil || failures < 0 {
		return 0
	}
	return failures
}

func setForumDigestFailures(db *gorm.DB, key, today string, failures int) {
	model.SetSetting(db, key, fmt.Sprintf("%s:%d", today, failures))
}

// forumDigestItem is one unresolved item for one person.
type forumDigestItem struct {
	TaskID string
	Title  string
	// EntityKind routes the Kitsu task link ("shot", "asset"); unknown
	// kinds get no link (KitsuTaskURL fails closed).
	EntityKind string
	Role       string
	Since      time.Time
}

// forumDigestRecipient is one person's digest for one Production.
type forumDigestRecipient struct {
	DiscordID string
	Waiting   []forumDigestItem
	Retakes   []forumDigestItem
	// Handoffs carry the product and its version, which no forum thread
	// title holds, and one reply row each.
	Handoffs []model.HandoffEvent
	// HandoffsMore is how many unanswered handoffs the card's cap left out.
	HandoffsMore int
}

// sendForumMorningDigests sends the per-person forum digest for forum-mode
// Productions and returns the number of DMs sent. A failed destination keeps
// its marker unset and retries on the next poll; a recipient whose DM failed
// forumDigestMaxFailures times that day is skipped, and after the catch-up
// deadline the day is marked done so a stuck DM never repeats forever.
func sendForumMorningDigests(conf config.Config, db *gorm.DB, now time.Time, today string) (int, error) {
	if db == nil {
		return 0, nil
	}
	botToken := setup.RuntimeDiscordBotToken(db)
	var digestErrs []string
	sent := 0
	projectsConsidered := 0
	totalItems := 0
	for _, project := range model.ListProjects(db) {
		if project.KitsuProjectID == "" || project.ValidationOnly || strings.TrimSpace(project.DiscordGuildID) == "" {
			continue
		}
		doneKey := forumDigestDoneSettingKey + project.KitsuProjectID
		if model.GetSetting(db, doneKey) == today {
			continue
		}
		settings, ok, err := model.LoadProductionForumSettings(db, project.KitsuProjectID)
		if err != nil || !ok {
			if now.Hour() >= digestCatchupUntilHourJST {
				model.SetSetting(db, doneKey, today)
			}
			continue
		}
		projectsConsidered++
		recipients, err := forumDigestRecipients(db, project, settings, now)
		if err != nil {
			digestErrs = append(digestErrs, fmt.Sprintf("%s: %v", project.KitsuProjectID, err))
			if now.Hour() >= digestCatchupUntilHourJST {
				model.SetSetting(db, doneKey, today)
			}
			continue
		}
		// Unanswered handoffs from previous days are listed every morning until
		// they are answered, so they are merged into the per-person queue.
		recipients = mergeHandoffDigestItems(db, project, recipients, now)
		// Past the catch-up hour the day is done without sending: the digest
		// is only useful in the morning (stage E spec). Record any unsent
		// recipients so the missed delivery is visible on the health page.
		if now.Hour() >= digestCatchupUntilHourJST {
			unsentCount := 0
			for _, recipient := range recipients {
				marker := forumDigestLastSentDateSettingKey + project.KitsuProjectID + "." + recipient.DiscordID
				if model.GetSetting(db, marker) != today {
					unsentCount++
				}
			}
			if unsentCount > 0 {
				recordForumDigestUndelivered(db, project, today, unsentCount)
				slog.Error("Forum morning digest discarded past catch-up deadline with unsent recipients",
					"error_class", "digest_discarded_unsent",
					"production_id", project.KitsuProjectID,
					"production_name", project.Name,
					"date", today,
					"unsent_count", unsentCount)
			}
			model.SetSetting(db, doneKey, today)
			continue
		}
		for _, recipient := range recipients {
			totalItems += len(recipient.Waiting) + len(recipient.Retakes) + len(recipient.Handoffs) + recipient.HandoffsMore
		}
		language := discord.NotificationLanguage(project.Language)
		projectErrs := 0
		projectSent := 0
		publicURL := setup.PublicKitsuURL(db)
		for _, recipient := range recipients {
			marker := forumDigestLastSentDateSettingKey + project.KitsuProjectID + "." + recipient.DiscordID
			if model.GetSetting(db, marker) == today {
				continue
			}
			// A destination that keeps refusing DMs stops here for the day, so
			// later polls neither reopen the DM nor count as failures.
			failureKey := forumDigestFailuresSettingKey + project.KitsuProjectID + "." + recipient.DiscordID
			failures := forumDigestFailuresToday(db, failureKey, today)
			if failures >= forumDigestMaxFailures {
				continue
			}
			card := renderForumDigestCard(project.Name, project.KitsuProjectID, recipient, publicURL, language)
			if err := sendDigestDirectMessage(botToken, recipient.DiscordID, discord.Payload{Embeds: []discord.Embed{card}, Components: handoffReplyRows(db, recipient.Handoffs, language)}); err != nil {
				projectErrs++
				digestErrs = append(digestErrs, fmt.Sprintf("%s/%s: %v", project.KitsuProjectID, recipient.DiscordID, err))
				failures++
				setForumDigestFailures(db, failureKey, today, failures)
				if failures == forumDigestMaxFailures {
					slog.Warn("Forum digest recipient skipped for the day after repeated DM failures",
						"error_class", "digest_dm_failures_exhausted",
						"production_id", project.KitsuProjectID,
						"production_name", project.Name,
						"date", today,
						"failures", failures)
				}
				continue
			}
			model.SetSetting(db, marker, today)
			projectSent++
		}
		// The day is done when every recipient was served; a failed
		// destination retries on the next poll until the catch-up deadline.
		if projectErrs == 0 {
			model.SetSetting(db, doneKey, today)
		}
		// A quiet poll (nothing sent, nothing failed) writes no audit row.
		if projectSent > 0 || projectErrs > 0 {
			model.WriteAuditLog(db, model.AuditLog{
				TaskID:      "morning-digest",
				ProjectID:   project.KitsuProjectID,
				ProjectName: project.Name,
				GuildID:     project.DiscordGuildID,
				NewStatus:   fmt.Sprintf("mode=forum recipients=%d sent=%d", len(recipients), projectSent),
				Success:     projectErrs == 0,
				ActorKind:   "system",
				ActorName:   "morning-digest",
			})
		}
		sent += projectSent
	}
	if len(digestErrs) > 0 {
		return sent, fmt.Errorf("%s", strings.Join(digestErrs, "; "))
	}
	if projectsConsidered > 0 && totalItems == 0 {
		slog.Info("Morning digest completed with zero items",
			"date_jst", today,
			"projects_considered", projectsConsidered,
			"items", totalItems)
	}
	return sent, nil
}

func recordForumDigestUndelivered(db *gorm.DB, project model.Project, today string, unsentCount int) {
	if db == nil || strings.TrimSpace(project.KitsuProjectID) == "" || unsentCount <= 0 {
		return
	}
	rec := setup.DigestUndeliveredRecord{
		ProductionID:   project.KitsuProjectID,
		ProductionName: project.Name,
		Date:           today,
		UnsentCount:    unsentCount,
	}
	if encoded, err := json.Marshal(rec); err == nil {
		model.SetSetting(db, setup.DigestUndeliveredSettingPrefix+project.KitsuProjectID, string(encoded))
	}
}

// forumDigestReviewerResolver returns the WFA reviewers of one Task Type. It is
// a variable so tests can answer without Kitsu and Discord.
var forumDigestReviewerResolver = resolveForumDigestReviewers

// forumDigestAdminResolver returns the Guild administrators the third tier
// falls back to. It is a variable so tests can answer without Discord.
var forumDigestAdminResolver = forumAdminDiscordIDs

// resolveForumDigestReviewers resolves the forum WFA reviewers of a Task Type
// with the same rules as the runtime signal path: explicit targets plus the
// automatic supervisors, with role targets proven against the Bot's forum
// permissions.
func resolveForumDigestReviewers(db *gorm.DB, kitsuBaseURL, kitsuToken, discordToken, kitsuProjectID, taskTypeID string) ([]model.ProjectReviewerTarget, error) {
	return setup.ResolveForumWFAReviewerTargets(db, kitsuBaseURL, kitsuToken, discordToken, kitsuProjectID, taskTypeID)
}

// forumDigestRecipients builds each person's unresolved queue. A WFA item goes
// to the reviewers of the item's Task Type, a RETAKE item to the task's
// assignees. Only items that opened before today and are still open count.
func forumDigestRecipients(db *gorm.DB, project model.Project, settings model.ProductionForumSettings, now time.Time) ([]forumDigestRecipient, error) {
	tasks, err := model.ForumTasksWithPosts(db, project.KitsuProjectID)
	if err != nil {
		return nil, err
	}
	startOfToday := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, jst)
	// The unresolved-turn roles come solely from the studio-wide status policies.
	roleByStatus := map[string]string{}
	if policies, err := model.LoadStudioStatusPolicies(db); err == nil {
		roleByStatus = model.StatusPolicyRoles(policies)
	}
	// Reviewers are resolved per Task Type: a person only reviews the Task
	// Types they are a reviewer for, and the automatic supervisors of a Task
	// Type must be included. The resolver is memoised because it costs a few
	// Discord and Kitsu reads per Task Type.
	reviewersByTaskType := map[string][]string{}
	reviewersFor := func(taskTypeID string) []string {
		if ids, ok := reviewersByTaskType[taskTypeID]; ok {
			return ids
		}
		ids := forumDigestReviewerIDs(db, project.ID)
		hostname, _, _ := getKitsuCreds(db, config.Config{})
		baseURL := ""
		if connection, connectionErr := setup.ResolveKitsuConnection(context.Background(), hostname, model.GetSetting(db, setup.KitsuAPIBaseURLSettingKey)); connectionErr == nil {
			baseURL = connection.ResolvedAPIBaseURL
		}
		botToken := setup.RuntimeDiscordBotToken(db)
		resolved, err := forumDigestReviewerResolver(db, baseURL, setup.StoredRuntimeKitsuToken(db), botToken, project.KitsuProjectID, taskTypeID)
		if err == nil {
			// Same three tiers as the WFA post: resolved user reviewers, else the
			// Guild administrators. The project-wide explicit list above is only
			// the fallback for a failed lookup. A Task Type reviewed only by roles
			// leaves no user to DM, so it takes the same fallback instead of a
			// digest that reaches nobody.
			ids = nil
			for _, target := range resolved {
				if target.TargetKind == model.ReviewerTargetUser && target.DiscordID != "" {
					ids = append(ids, target.DiscordID)
				}
			}
			if len(ids) == 0 {
				admins, adminErr := forumDigestAdminResolver(db, botToken, project.KitsuProjectID)
				if adminErr != nil {
					slog.Warn("Forum digest could not read the Guild administrators; the reviewers of this Task Type get no digest",
						"error_class", "forum_digest_admin_lookup_failed",
						"productionID", project.KitsuProjectID,
						"taskTypeID", taskTypeID,
						"err", adminErr)
				} else {
					ids = admins
				}
			}
		}
		reviewersByTaskType[taskTypeID] = ids
		return ids
	}
	byPerson := map[string]*forumDigestRecipient{}
	ensure := func(id string) *forumDigestRecipient {
		if recipient, ok := byPerson[id]; ok {
			return recipient
		}
		recipient := &forumDigestRecipient{DiscordID: id}
		byPerson[id] = recipient
		return recipient
	}
	for _, task := range tasks {
		role := roleByStatus[task.StatusID]
		if role != model.ForumRoleWFA && role != model.ForumRoleRetake {
			continue
		}
		if !task.StatusSince.Before(startOfToday) {
			continue
		}
		item := forumDigestItem{TaskID: task.TaskID, Title: task.Title, EntityKind: task.EntityKind, Role: role, Since: task.StatusSince}
		if role == model.ForumRoleWFA {
			self := map[string]bool{}
			for _, id := range discord.ResolveAssigneeDiscordIDsWithIdentity(project.KitsuProjectID, model.ForumAssigneeIDs(task), forumAssigneeIdentity) {
				self[id] = true
			}
			for _, id := range reviewersFor(task.TaskTypeID) {
				if self[id] {
					continue
				}
				ensure(id).Waiting = append(ensure(id).Waiting, item)
			}
			continue
		}
		for _, id := range discord.ResolveAssigneeDiscordIDsWithIdentity(project.KitsuProjectID, model.ForumAssigneeIDs(task), forumAssigneeIdentity) {
			ensure(id).Retakes = append(ensure(id).Retakes, item)
		}
	}
	// Notification-only recipients (a handoff fallback, say) have no forum
	// queue of their own; they are appended after the sorted ones.
	ordered := make([]forumDigestRecipient, 0, len(byPerson))
	for _, recipient := range byPerson {
		ordered = append(ordered, *recipient)
	}
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].DiscordID < ordered[j].DiscordID })
	return ordered, nil
}

// mergeHandoffDigestItems adds each person's unanswered handoffs to their digest
// and creates the recipient when only a handoff concerns them.
func mergeHandoffDigestItems(db *gorm.DB, project model.Project, recipients []forumDigestRecipient, now time.Time) []forumDigestRecipient {
	items, moreHandoffs := handoffDigestItems(db, project, now)
	if recipients == nil {
		recipients = []forumDigestRecipient{}
	}
	index := make(map[string]int, len(recipients))
	for i, recipient := range recipients {
		index[recipient.DiscordID] = i
	}
	for recipient, events := range items {
		position, known := index[recipient]
		if !known {
			recipients = append(recipients, forumDigestRecipient{DiscordID: recipient})
			position = len(recipients) - 1
			index[recipient] = position
		}
		recipients[position].Handoffs = events
		recipients[position].HandoffsMore = moreHandoffs[recipient]
	}
	return recipients
}

// handoffDigestItems returns each person's unanswered handoffs per Production.
// A pending handoff that the poller will send right away is not a reminder;
// notified handoffs, and pending ones the send failed on, stay listed until
// they are answered. The cap is what keeps a digest card's reply rows inside
// Discord's five-rows-per-message limit; it also returns, per person, how many
// unanswered handoffs the cap left out.
func handoffDigestItems(db *gorm.DB, project model.Project, now time.Time) (map[string][]model.HandoffEvent, map[string]int) {
	unanswered, err := model.UnansweredHandoffEvents(db)
	if err != nil {
		return nil, nil
	}
	startOfToday := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, jst)
	byPerson := map[string][]model.HandoffEvent{}
	moreHandoffs := map[string]int{}
	for _, event := range unanswered {
		if event.ProductionID != project.KitsuProjectID {
			continue
		}
		// N4: an immediate handoff already notified today should not reappear
		// in that same morning's digest; pending (fallback) events have not
		// been delivered yet because the digest IS their delivery channel.
		if event.State == model.HandoffEventNotified && !event.DetectedAt.Before(startOfToday) {
			continue
		}
		recipients := handoffRecipients(db, event)
		if event.State == model.HandoffEventPending && handoffImmediate(event.FallbackUsed, recipients) {
			continue
		}
		for _, recipient := range recipients {
			byPerson[recipient] = append(byPerson[recipient], event)
		}
	}
	for recipient, events := range byPerson {
		if len(events) > handoffDigestMaxItems {
			// A shortened card holds a forgotten row; the count keeps the
			// person aware of it when no button can reach it.
			moreHandoffs[recipient] = len(events) - handoffDigestMaxItems
			byPerson[recipient] = events[:handoffDigestMaxItems]
		}
	}
	return byPerson, moreHandoffs
}

// forumDigestReviewerIDs returns the Production's user-kind reviewer targets.
func forumDigestReviewerIDs(db *gorm.DB, projectID uint) []string {
	var targets []model.ProjectReviewerTarget
	if err := db.Where("project_id = ? AND target_kind = ?", projectID, model.ReviewerTargetUser).Order("id asc").Find(&targets).Error; err != nil {
		return nil
	}
	seen := map[string]bool{}
	var ids []string
	for _, target := range targets {
		id := strings.TrimSpace(target.DiscordID)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
	}
	return ids
}

// renderForumDigestCard lists the person's own queue. Titles are the forum
// renderForumDigestCard lists the person's own queue. Titles are the forum
// thread titles, so the DM reads the same as the post, and every item links
// its task in Kitsu. The sections ride in one embed: with per-item task
// routes, full queues exceed the 2000-character message limit but fit the
// 4096-character embed description. lang is the Production's notification
// language.
func renderForumDigestCard(productionName, productionID string, recipient forumDigestRecipient, publicURL, lang string) discord.Embed {
	digestTitle := discord.NotificationText(lang, "notifications.digest_title", "📋 Morning digest — %s", "📋 朝のダイジェスト — %s")
	waitingLabel := discord.NotificationText(lang, "notifications.digest_waiting", "- Awaiting review (WFA): %d", "・チェック待ち (WFA): %d件")
	retakeLabel := discord.NotificationText(lang, "notifications.digest_retakes", "- Retakes (RETAKE): %d", "・差し戻し (RETAKE): %d件")
	handoffLabel := discord.NotificationText(lang, "notifications.digest_handoffs", "- Asset handoffs: %d", "・素材の受け渡し: %d件")
	moreLabel := discord.NotificationText(lang, "notifications.digest_more", "%d more awaiting a reply", "他に未返事が %d 件あります")
	waitingSection := formatDigestSection(
		fmt.Sprintf(waitingLabel, len(recipient.Waiting)),
		forumDigestLines(recipient.Waiting, productionID, publicURL),
	)
	retakeSection := formatDigestSection(
		fmt.Sprintf(retakeLabel, len(recipient.Retakes)),
		forumDigestLines(recipient.Retakes, productionID, publicURL),
	)
	// Both lists are always rendered, so the person sees a real 0件 rather
	// than a missing section.
	var handoffLines []string
	if len(recipient.Handoffs) > 0 {
		handoffLines = make([]string, 0, len(recipient.Handoffs)+1)
		for _, event := range recipient.Handoffs {
			handoffLines = append(handoffLines, handoffCardLine(event, publicURL, lang))
		}
		if recipient.HandoffsMore > 0 {
			handoffLines = append(handoffLines, fmt.Sprintf(moreLabel, recipient.HandoffsMore))
		}
	}
	handoffSection := formatDigestSection(fmt.Sprintf(handoffLabel, len(recipient.Handoffs)), handoffLines)
	description := strings.Join([]string{waitingSection, retakeSection, handoffSection}, "\n\n")
	card := discord.Embed{Title: fmt.Sprintf(digestTitle, productionName), Description: description}
	discord.FitEmbedTextLimits(&card)
	return card
}

func formatDigestSection(header string, items []string) string {
	if len(items) == 0 {
		return header
	}
	return header + "\n  " + strings.Join(items, "\n  ")
}

func forumDigestLines(items []forumDigestItem, productionID, publicURL string) []string {
	// prefixItems caps the count and trims every title by runes.
	titles := make([]string, 0, len(items))
	for _, item := range items {
		titles = append(titles, item.Title)
	}
	titles = prefixItems(titles, digestMaxTasksPerSection)
	for i := range titles {
		// Task titles come from Kitsu: neutralize any link syntax of their own
		// (also in the unlinked case, where neighbouring items could otherwise
		// join into one) and escape brackets before wrapping.
		titles[i] = discord.EscapeLinkText(titles[i])
		if url := discord.KitsuTaskURL(publicURL, productionID, items[i].EntityKind, items[i].TaskID); url != "" {
			// A markdown link keeps the raw length near plain text while the
			// task name itself becomes the path to Kitsu.
			titles[i] = "[" + titles[i] + "](" + url + ")"
		}
	}
	return titles
}
