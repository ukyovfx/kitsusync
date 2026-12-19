package main

import (
	"app/src/api/discord"
	"app/src/api/kitsu"
	"app/src/forum"
	"app/src/model"
	"app/src/setup"
	"app/src/utils/config"
	logutil "app/src/utils/log"
	"app/src/utils/request"
	"app/src/utils/safego"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	stdslog "log/slog"
	"net/http"
	"path/filepath"

	"log"
	"os"
	"os/signal"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/gookit/slog"
	"github.com/gookit/slog/handler"
	"github.com/gookit/slog/rotatefile"

	"github.com/pieterclaerhout/go-waitgroup"
	"github.com/robfig/cron/v3"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// MakeKitsuResponse returns the payloads to notify on, and separately the
// payloads to baseline on. The baseline set skips the ignoreMessagesDaysOld
// filter: a task older than the notification window still has to be recorded
// as existing, or forum mode would later treat it as new and post it.
func MakeKitsuResponse(conf config.Config) (notifiable []kitsu.MessagePayload, baseline []kitsu.MessagePayload, err error) {
	return MakeKitsuResponseContext(context.Background(), conf)
}

// MakeKitsuResponseContext is MakeKitsuResponse with a cancellation root: when
// ctx is cancelled every Kitsu read in flight is aborted so a shutdown does not
// wait on the request timeouts.
func MakeKitsuResponseContext(ctx context.Context, conf config.Config) (notifiable []kitsu.MessagePayload, baseline []kitsu.MessagePayload, err error) {
	pollFetchStart := time.Now()
	taskCommentReads.Store(0)

	projects, err := kitsu.GetOpenProjectsWithContext(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("fetch projects: %w", err)
	}
	openIDs := make(map[string]struct{}, len(projects.Each))
	missingProjects := make(map[string]struct{})
	if allowed := registeredProjectIDsFromContext(ctx); allowed != nil {
		filtered := make([]kitsu.Project, 0, len(projects.Each))
		for _, p := range projects.Each {
			if _, ok := allowed[p.ID]; ok {
				filtered = append(filtered, p)
				openIDs[p.ID] = struct{}{}
			}
		}
		projects.Each = filtered

		var absentFromOpen []string
		for id := range allowed {
			if _, ok := openIDs[id]; !ok {
				absentFromOpen = append(absentFromOpen, id)
			}
		}
		if len(absentFromOpen) > 0 {
			allProjects, allErr := kitsu.GetProjectsWithContext(ctx)
			if allErr != nil {
				slog.Warn("Failed to fetch full Kitsu project list while checking missing productions",
					"error_class", "kitsu_all_projects_fetch_failed",
					"error", allErr)
			} else {
				allIDs := make(map[string]struct{}, len(allProjects.Each))
				for _, p := range allProjects.Each {
					allIDs[p.ID] = struct{}{}
				}
				for _, id := range absentFromOpen {
					if _, ok := allIDs[id]; !ok {
						missingProjects[id] = struct{}{}
					}
				}
			}
		}
	} else {
		for _, p := range projects.Each {
			openIDs[p.ID] = struct{}{}
		}
	}
	lastPollOpenProjects = openIDs
	lastPollMissingProjects = missingProjects
	if conf.Log {
		slog.Info("Got projects: " + strconv.Itoa(len(projects.Each)))
	}

	// Tasks are read per project (they carry assignees there). A project whose
	// read fails is skipped for this poll only: its tasks are simply absent, so
	// nothing is diffed or notified for it. Only when every project fails is the
	// poll itself an error.
	var tasks kitsu.Tasks
	failedProjects := make(map[string]struct{})
	tasksFetchStart := time.Now()
	fetched := fetchProjectTasks(ctx, projects.Each, conf.Threads)
	var slowestProject time.Duration
	for i, result := range fetched {
		if result.elapsed > slowestProject {
			slowestProject = result.elapsed
		}
		if result.err != nil {
			failedProjects[projects.Each[i].ID] = struct{}{}
			slog.Warn("Project tasks fetch failed; skipping this project for this poll", "error_class", "kitsu_project_tasks_fetch_failed", "projectID", projects.Each[i].ID, "error", result.err)
			continue
		}
		tasks.Each = append(tasks.Each, result.tasks...)
	}
	if len(projects.Each) > 0 && len(failedProjects) == len(projects.Each) {
		lastPollFailedProjects = failedProjects
		return nil, nil, fmt.Errorf("fetch tasks: all %d projects failed", len(projects.Each))
	}
	lastPollFailedProjects = failedProjects
	tasksFetchElapsed := time.Since(tasksFetchStart)
	if conf.Log {
		slog.Info("Got tasks: " + strconv.Itoa(len(tasks.Each)))
	}

	taskStatuses, err := kitsu.GetTaskStatusesWithContext(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("fetch task statuses: %w", err)
	}
	if taskStatuses.Each == nil {
		lastPollTaskStatuses = []kitsu.TaskStatus{}
	} else {
		lastPollTaskStatuses = taskStatuses.Each
	}
	if conf.Log {
		slog.Info("Got taskStatuses: " + strconv.Itoa(len(taskStatuses.Each)))
	}

	var entities kitsu.Entities
	entityProjects := make([]kitsu.Project, 0, len(projects.Each))
	for _, p := range projects.Each {
		if _, failed := failedProjects[p.ID]; !failed {
			entityProjects = append(entityProjects, p)
		}
	}
	fetchedEntities := fetchProjectEntities(ctx, entityProjects, conf.Threads)
	entityFailCount := 0
	for i, res := range fetchedEntities {
		if res.err != nil {
			entityFailCount++
			failedProjects[entityProjects[i].ID] = struct{}{}
			slog.Warn("Project entities fetch failed; skipping this project for this poll", "error_class", "kitsu_project_entities_fetch_failed", "projectID", entityProjects[i].ID, "error", res.err)
			continue
		}
		entities.Each = append(entities.Each, res.entities...)
	}
	if len(entityProjects) > 0 && entityFailCount == len(entityProjects) {
		lastPollFailedProjects = failedProjects
		return nil, nil, fmt.Errorf("fetch entities: all %d projects failed", len(entityProjects))
	}
	succeededProjects := make(map[string]struct{}, len(projects.Each))
	for _, p := range projects.Each {
		if _, failed := failedProjects[p.ID]; !failed {
			succeededProjects[p.ID] = struct{}{}
		}
	}
	lastPollSucceededProjects = succeededProjects
	if conf.Log {
		slog.Info("Got entities: " + strconv.Itoa(len(entities.Each)))
	}

	enitityTypes, err := kitsu.GetEntityTypesWithContext(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("fetch entity types: %w", err)
	}
	if conf.Log {
		slog.Info("Got enitityTypes: " + strconv.Itoa(len(enitityTypes.Each)))
	}

	taskTypes, err := kitsu.GetTaskTypesWithContext(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("fetch task types: %w", err)
	}
	if conf.Log {
		slog.Info("Got taskTypes: " + strconv.Itoa(len(taskTypes.Each)))
	}

	// Raw per-production task counts, before any age filtering. This is the
	// bot-visibility signal for the per-production health view and the
	// open-production liveness monitor.
	lastPollProductionTaskCounts = make(map[string]int, len(taskTypes.Each))
	for _, task := range tasks.Each {
		if id := strings.TrimSpace(task.ProjectID); id != "" {
			lastPollProductionTaskCounts[id]++
		}
	}

	persons, err := kitsu.GetPersonsWithContext(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("fetch persons: %w", err)
	}
	if conf.Log {
		slog.Info("Got persons: " + strconv.Itoa(len(persons.Each)))
	}

	setPollPersonIdentities(personIdentities(persons))

	// Comments are read per task, and only for tasks whose last_comment_date
	// moved since the previous poll (the comments LIST endpoint is admin only on
	// Zou 1.1x). The cache is rebuilt each poll so it only holds tasks still seen.
	connectionKey := kitsu.ConnectionKey()
	previousComments := snapshotTaskCommentCache(connectionKey)
	nextComments := make(map[string]cachedTaskComments, len(tasks.Each))
	var nextCommentsMu sync.Mutex

	taskStatusByID := make(map[string]kitsu.TaskStatus, len(taskStatuses.Each))
	for _, elem := range taskStatuses.Each {
		if _, exists := taskStatusByID[elem.ID]; !exists {
			taskStatusByID[elem.ID] = elem
		}
	}
	entityByID := make(map[string]kitsu.Entity, len(entities.Each))
	for _, elem := range entities.Each {
		if _, exists := entityByID[elem.ID]; !exists {
			entityByID[elem.ID] = elem
		}
	}
	entityTypeByID := make(map[string]kitsu.EntityType, len(enitityTypes.Each))
	for _, elem := range enitityTypes.Each {
		if _, exists := entityTypeByID[elem.ID]; !exists {
			entityTypeByID[elem.ID] = elem
		}
	}
	projectByID := make(map[string]kitsu.Project, len(projects.Each))
	for _, elem := range projects.Each {
		if _, exists := projectByID[elem.ID]; !exists {
			projectByID[elem.ID] = elem
		}
	}
	taskTypeByID := make(map[string]kitsu.TaskType, len(taskTypes.Each))
	for _, elem := range taskTypes.Each {
		if _, exists := taskTypeByID[elem.ID]; !exists {
			taskTypeByID[elem.ID] = elem
		}
	}
	personByID := make(map[string]kitsu.Person, len(persons.Each))
	for _, elem := range persons.Each {
		if _, exists := personByID[elem.ID]; !exists {
			personByID[elem.ID] = elem
		}
	}

	start := time.Now()

	response := make([]kitsu.MessagePayload, len(tasks.Each))
	// baselineIndex marks the slots that were only filled for the baseline
	// set (too old to notify on).
	baselineIndex := make([]bool, len(tasks.Each))

	wg := waitgroup.NewWaitGroup(conf.Threads)

	for i := 0; i < len(response); i++ {
		wg.BlockAdd()
		go func(i int) {
			defer wg.Done()

			tooOld, parseErr := taskTooOldToNotify(start, tasks.Each[i].UpdatedAt, conf.IgnoreMessagesDaysOld)
			if parseErr != nil {
				// An unreadable timestamp must not silently turn into "very old":
				// the task stays eligible for notification.
				slog.Warn("Task updated_at could not be parsed; the task stays eligible for notification", "error_class", "task_updated_at_unparseable", "taskID", tasks.Each[i].ID)
			}

			// The ledger still gets this task (see baselineOut below); only the
			// notification path drops it. An old task keeps the full enrichment
			// below (the forum and handoff paths key on it); only the comment
			// reads are skipped.
			if tooOld {
				baselineIndex[i] = true
			}

			response[i].Task.Task = tasks.Each[i]

			if elem, ok := taskStatusByID[tasks.Each[i].TaskStatusID]; ok {
				response[i].TaskStatus.TaskStatus = elem
			}

			if elem, ok := entityByID[tasks.Each[i].EntityID]; ok {
				response[i].Entity.Entity = elem
			}

			if elem, ok := entityTypeByID[response[i].Entity.Entity.EntityTypeID]; ok {
				response[i].EntityType.EntityType = elem
			}

			if elem, ok := entityByID[response[i].Entity.Entity.ParentID]; ok {
				response[i].Parent.Entity = elem
			}

			if elem, ok := projectByID[response[i].Entity.Entity.ProjectID]; ok {
				response[i].Project.Project = elem
			}

			if elem, ok := taskTypeByID[tasks.Each[i].TaskTypeID]; ok {
				response[i].TaskType.TaskType = elem
			}

			if conf.Kitsu.SkipComments == false && !tooOld {
				taskComments, commentsOK := loadTaskComments(ctx, tasks.Each[i], previousComments, nextComments, &nextCommentsMu)
				if !commentsOK {
					// Keep the stored comment checkpoint; the next poll retries.
					response[i].CommentsUnavailable = true
				}

				if len(taskComments.Each) > 0 {
					sort.Slice(taskComments.Each, func(i, j int) bool {
						a, err := parseKitsuTimestamp(taskComments.Each[i].UpdatedAt)
						if err != nil {
							slog.Info(err)
						}
						b, err := parseKitsuTimestamp(taskComments.Each[j].UpdatedAt)
						if err != nil {
							slog.Info(err)
						}
						return a.Unix() > b.Unix()
					})

					response[i].LatestComment.Comment.Comment = taskComments.Each[0]
				}

				if statusComment, ok := statusChangeComment(tasks.Each[i], taskComments.Each); ok {
					if elem, ok := personByID[statusComment.PersonID]; ok {
						response[i].StatusChangeAuthor.Person = elem
					}
				}

				if len(taskComments.Each) > 0 {
					if elem, ok := personByID[taskComments.Each[0].PersonID]; ok {
						response[i].LatestComment.Author.Person = elem
					}
				}
			}

			if len(tasks.Each[i].Assignees) > 0 {
				for _, assigneeID := range tasks.Each[i].Assignees {
					if person, ok := personByID[assigneeID]; ok {
						response[i].Assignees = append(response[i].Assignees, person)
					}
				}
			}

		}(i)
	}
	wg.Wait()

	if conf.Log {
		log.Printf("Done primary loop in %s", time.Since(start))
	}

	var out []kitsu.MessagePayload
	var baselineOut []kitsu.MessagePayload
	for i, elem := range response {
		if len(elem.Task.Task.ID) == 0 {
			continue
		}
		if baselineIndex[i] {
			baselineOut = append(baselineOut, elem)
			continue
		}
		out = append(out, elem)
		baselineOut = append(baselineOut, elem)
	}
	replaceTaskCommentCache(connectionKey, nextComments)
	// One line per poll: the data for choosing the polling interval. Counts and
	// durations only; no Kitsu content.
	slog.Info("Kitsu fetch timing",
		"event", "kitsu_fetch_timing",
		"projects", len(projects.Each),
		"failedProjects", len(failedProjects),
		"tasks", len(tasks.Each),
		"tasksFetchMs", tasksFetchElapsed.Milliseconds(),
		"slowestProjectMs", slowestProject.Milliseconds(),
		"commentReads", taskCommentReads.Load(),
		"totalMs", time.Since(pollFetchStart).Milliseconds())

	if conf.Log {
		log.Printf("Done secondary loop in %s", time.Since(start))
	}

	return out, baselineOut, nil
}

// statusChangeComment returns only a comment that Zou deterministically ties
// to the task's current status transition. A merely recent comment is not
// sufficient evidence of who changed the status.
func statusChangeComment(task kitsu.Task, comments []kitsu.Comment) (kitsu.Comment, bool) {
	if strings.TrimSpace(task.ID) == "" || strings.TrimSpace(task.TaskStatusID) == "" || strings.TrimSpace(task.LastCommentDate) == "" {
		return kitsu.Comment{}, false
	}
	for _, comment := range comments {
		if strings.TrimSpace(comment.ObjectID) != strings.TrimSpace(task.ID) || strings.TrimSpace(comment.TaskStatusID) != strings.TrimSpace(task.TaskStatusID) || strings.TrimSpace(comment.PersonID) == "" {
			continue
		}
		if timestampsEqual(comment.CreatedAt, task.LastCommentDate) || timestampsEqual(comment.UpdatedAt, task.LastCommentDate) {
			return comment, true
		}
	}
	return kitsu.Comment{}, false
}

// kitsuTimestampLayouts are the shapes Zou writes timestamps in: with or
// without a zone, with or without fractional seconds.
var kitsuTimestampLayouts = []string{time.RFC3339Nano, "2006-01-02T15:04:05.999999999", "2006-01-02T15:04:05"}

// parseKitsuTimestamp reads a Kitsu timestamp, accepting fractional seconds
// (RFC3339Nano) as well as the plain "2006-01-02T15:04:05" layout.
func parseKitsuTimestamp(raw string) (time.Time, error) {
	raw = strings.TrimSpace(raw)
	var firstErr error
	for _, layout := range kitsuTimestampLayouts {
		parsed, err := time.Parse(layout, raw)
		if err == nil {
			return parsed, nil
		}
		if firstErr == nil {
			firstErr = err
		}
	}
	return time.Time{}, firstErr
}

// taskTooOldToNotify reports whether a task's UpdatedAt is more than limit days
// before start (limit 0 disables the check). A timestamp that cannot be parsed
// never makes a task too old: it is returned as an error and the task stays
// eligible for notification instead of falling into the baseline.
func taskTooOldToNotify(start time.Time, updatedAt string, limit int) (bool, error) {
	taskDate, err := parseKitsuTimestamp(updatedAt)
	if err != nil {
		return false, err
	}
	return limit != 0 && int(start.Sub(taskDate).Hours()/24) > limit, nil
}

func timestampsEqual(left, right string) bool {
	left = strings.TrimSpace(left)
	right = strings.TrimSpace(right)
	if left == "" || right == "" {
		return false
	}
	if left == right {
		return true
	}
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05"} {
		a, aErr := time.Parse(layout, left)
		b, bErr := time.Parse(layout, right)
		if aErr == nil && bErr == nil && a.Equal(b) {
			return true
		}
	}
	return false
}

// forumCardRenderer renders the first message of a forum post with the same
// card the lane path posts. The card itself names nobody: the executor adds the
// mention line of the transition that opened the thread (D-04).
func forumCardRenderer(conf config.Config, db *gorm.DB) func(kitsu.MessagePayload) (json.RawMessage, error) {
	return func(payload kitsu.MessagePayload) (json.RawMessage, error) {
		return forum.RenderCard(payload, func(item kitsu.MessagePayload) (discord.Payload, error) {
			return renderForumCard(item, conf, db)
		})
	}
}

// renderForumCard builds the card for one task. It reuses the lane renderer with
// the same saved settings (template preset and the Production's notification
// language) so the post looks exactly like the existing notification.
func renderForumCard(payload kitsu.MessagePayload, conf config.Config, db *gorm.DB) (discord.Payload, error) {
	language := "ja"
	if db != nil {
		if project := model.FindProjectByKitsuID(db, payload.Project.ID); project != nil {
			language = discord.NotificationLanguage(project.Language)
		}
	}
	template, err := discord.NotificationCardTemplate(conf, payload, "", language, nil)
	if err != nil {
		return discord.Payload{}, err
	}
	// The card itself names nobody (D-04): the executor adds the mention line
	// of the transition that opened the thread. The template carries no mention
	// fields anymore for the forum card path, so nothing must be cleared here;
	// the empty AllowedMentions parse still guarantees silence.
	card := discord.RenderNotificationPayload(template, conf.TplPreset)
	card.AllowedMentions = &discord.AllowedMentions{Parse: []string{}, Users: []string{}, Roles: []string{}}
	return card, nil
}

// runForumPoll feeds forum-mode Productions into the forum ledger and drains
// the outbox. Lane-mode Productions are untouched: the forum ledger only ever
// sees Productions whose settings say "forum".
func runForumPoll(data []kitsu.MessagePayload, taskStatuses []kitsu.TaskStatus, conf config.Config, db *gorm.DB) {
	if db == nil || conf.SilentUpdateDB {
		return
	}
	poller := forum.Poller{
		DB:                 db,
		RenderCard:         forumCardRenderer(conf, db),
		FetchedProductions: lastPollSucceededProjects,
	}
	// The determination model (redesign core v2): the studio status policies
	// are reconciled against the live Kitsu status list first, so this poll
	// classifies with fresh names. Reuse the statuses already fetched by
	// MakeKitsuResponseContext for this cycle when available.
	statusesToReconcile := taskStatuses
	var statusErr error
	if statusesToReconcile == nil {
		var fetched kitsu.TaskStatuses
		fetched, statusErr = kitsu.GetTaskStatusesWithError()
		if statusErr == nil {
			statusesToReconcile = fetched.Each
		}
	}
	if statusErr != nil {
		slog.Warn("Status policy reconcile skipped", "error_class", "status_policy_reconcile_failed", "err", statusErr)
	} else {
		infos := make([]model.StatusInfo, 0, len(statusesToReconcile))
		for _, status := range statusesToReconcile {
			name := status.Name
			if name == "" {
				name = status.ShortName
			}
			infos = append(infos, model.StatusInfo{
				ID:                status.ID,
				Name:              name,
				IsDone:            status.IsDone,
				IsRetake:          status.IsRetake,
				IsFeedbackRequest: status.IsFeedbackRequest,
			})
		}
		if err := model.ReconcileStudioStatusPolicies(db, infos); err != nil {
			slog.Warn("Status policy reconcile failed", "error_class", "status_policy_reconcile_failed", "err", err)
		}
	}
	// Persist the handoff watcher's transition watermark so a transient
	// failure in PollProjects or WatchHandoffs does not permanently lose
	// transitions. On first run, anchor at the current MAX(id) before polling.
	transitionWatermark, wmErr := model.InitHandoffTransitionWatermark(db)
	if wmErr != nil {
		slog.Warn("Handoff watermark init failed; falling back to current max transition id", "error_class", "handoff_watermark_init_failed", "err", wmErr)
		var maxID *uint
		if err := db.Model(&model.ForumTransition{}).Select("MAX(id)").Scan(&maxID).Error; err == nil && maxID != nil {
			transitionWatermark = *maxID
		}
	}
	result, err := poller.PollProjects(data)
	if err != nil {
		slog.Error("Forum poll failed", "error_class", "forum_poll_failed", "err", err)
		return
	}
	// A Task Type with tasks but no forum route is dropped in silence. Tell the
	// owner once per Task Type that it is not added as a forum.
	notifyUnroutedTaskTypes(conf, db, result.UnroutedTaskTypes, forumPollObservedEveryProduction(db))
	// Handoffs fire from the status transitions the planner just wrote
	// (ruling H): entering a done-nature status tells the wired downstream
	// tasks. Publishes themselves no longer notify anyone.
	watcher := forum.HandoffWatcher{DB: db}
	if wr, err := watcher.WatchHandoffs(data, transitionWatermark); err != nil {
		slog.Error("Handoff watch failed", "error_class", "handoff_watch_failed", "err", err)
	} else {
		if wr.LastTransitionID > transitionWatermark {
			if saveErr := model.SaveHandoffTransitionWatermark(db, wr.LastTransitionID); saveErr != nil {
				slog.Warn("Handoff watermark advance failed", "error_class", "handoff_watermark_save_failed", "err", saveErr)
			}
		}
		if wr.Fired > 0 || wr.Suppressed > 0 {
			slog.Info("Handoff watch summary", "event", "handoff_watch_summary", "fired", wr.Fired, "suppressed", wr.Suppressed)
		}
	}
	// A handoff addressed to a concrete assignee is reported now; the rest
	// wait for the morning digest, which lists them until they are answered.
	if sent, err := sendImmediateHandoffs(db, poller, data); err != nil {
		slog.Error("Handoff notification failed", "error_class", "handoff_notify_failed", "err", err)
	} else if sent > 0 {
		slog.Info("Handoff notification summary", "event", "handoff_notify_summary", "sent", sent)
	}
	if result.Productions > 0 {
		logSummary := slog.Info
		if result.Failed > 0 {
			logSummary = slog.Error
		}
		logSummary("Forum poll summary",
			"event", "forum_poll_summary",
			"productions", result.Productions,
			"baselined", result.Baselined,
			"created", result.Created,
			"synced", result.Synced,
			"signalled", result.Signalled,
			"skipped", result.Skipped,
			"failed", result.Failed)
	}
	botToken, _, _ := getDiscordSettings(db, conf)
	recipients := forumRecipients(db, conf, botToken)
	payloadByTask := make(map[string]kitsu.MessagePayload, len(data))
	for _, item := range data {
		if item.Task.Task.ID != "" {
			payloadByTask[item.Task.Task.ID] = item
		}
	}
	executor := forum.Executor{
		DB:       db,
		BotToken: func() string { return botToken },
		TaskURL: func(taskID string) string {
			return forum.TaskURLFor(db, func() string { return setup.PublicKitsuURL(db) }, taskID)
		},
		Recipients: func(taskID string, payload model.ForumPostMessagePayload) ([]string, []string, error) {
			return recipients.ForTask(taskID, payload)
		},
		RecipientsWithSuppress: func(taskID string, payload model.ForumPostMessagePayload) ([]string, []string, bool, error) {
			return recipients.ForTaskSignal(taskID, payload)
		},
		AssigneeNames: forumAssigneeNames,
		RenderCard: func(taskID string) (json.RawMessage, error) {
			item, ok := payloadByTask[taskID]
			if !ok {
				return nil, nil
			}
			return poller.RenderCard(item)
		},
		RecordSend: setup.Stats.RecordSend,
	}
	if _, err := executor.Drain(forumOutboxDrainLimit); err != nil {
		// A rate-limited drain is a pause, not a failure: the rows stay due and
		// the next poll resumes them.
		if errors.Is(err, forum.ErrForumRateLimited) {
			slog.Warn("Forum outbox drain paused by a discord rate limit", "error_class", "forum_outbox_rate_limited")
			return
		}
		slog.Error("Forum outbox drain failed", "error_class", "forum_outbox_drain_failed", "err", err)
	}
}

// forumReviewerTargets resolves WFA reviewers for a forum post: the Bot posts
// into the forum channel, so there is no lane sender webhook to validate with.
func forumReviewerTargets(db *gorm.DB, conf config.Config, botToken, projectID, taskTypeID string) ([]discord.ReviewerTarget, error) {
	hostname, _, _ := getKitsuCreds(db, conf)
	baseURL := ""
	if connection, connectionErr := setup.ResolveKitsuConnection(context.Background(), hostname, model.GetSetting(db, setup.KitsuAPIBaseURLSettingKey)); connectionErr == nil {
		baseURL = connection.ResolvedAPIBaseURL
	}
	targets, err := setup.ResolveForumWFAReviewerTargets(db, baseURL, setup.StoredRuntimeKitsuToken(db), botToken, projectID, taskTypeID)
	resolved := make([]discord.ReviewerTarget, 0, len(targets))
	for _, target := range targets {
		resolved = append(resolved, discord.ReviewerTarget{Kind: target.TargetKind, ID: target.DiscordID})
	}
	return resolved, err
}

func forumRecipients(db *gorm.DB, conf config.Config, botToken string) forum.Recipients {
	return forum.Recipients{
		DB: db,
		ResolveAssignees: func(projectID string, kitsuPersonIDs []string) []string {
			return discord.ResolveAssigneeDiscordIDsWithIdentity(projectID, kitsuPersonIDs, forumAssigneeIdentity)
		},
		ResolveReviewers: func(projectID, taskTypeID, taskTypeName string) ([]discord.ReviewerTarget, error) {
			return forumReviewerTargets(db, conf, botToken, projectID, taskTypeID)
		},
		ResolveAdmins: func(projectID string) ([]string, error) {
			return forumAdminDiscordIDs(db, botToken, projectID)
		},
		TaskTypeName: func(taskTypeID string) string {
			return forumTaskTypeName(db, taskTypeID)
		},
	}
}

func forumAdminDiscordIDs(db *gorm.DB, botToken, projectID string) ([]string, error) {
	if db == nil || strings.TrimSpace(projectID) == "" {
		return nil, nil
	}
	settings, ok, err := model.LoadProductionForumSettings(db, projectID)
	if err != nil {
		return nil, err
	}
	guildID := strings.TrimSpace(settings.Config.GuildID)
	if !ok || guildID == "" {
		return nil, nil
	}
	return setup.ProductionTeamGuildAdministrators(db, projectID, guildID, botToken), nil
}

func forumTaskTypeName(db *gorm.DB, taskTypeID string) string {
	taskTypeID = strings.TrimSpace(taskTypeID)
	if db == nil || taskTypeID == "" {
		return ""
	}
	var route model.ProductionForumRoute
	err := db.Where("task_type_id = ? AND task_type_name <> ''", taskTypeID).
		Order("id asc").
		First(&route).Error
	if err != nil {
		return ""
	}
	return strings.TrimSpace(route.TaskTypeName)
}

// forumOutboxDrainLimit bounds one poll's Discord calls.
const forumOutboxDrainLimit = 50

// Kitsu credentials/settings helpers.
// Prefer DB settings, then environment variables, then conf.toml.
func getKitsuCreds(db *gorm.DB, conf config.Config) (hostname, email, password string) {
	if strings.TrimSpace(os.Getenv("KITSU_HOSTNAME")) == "" && strings.TrimSpace(conf.Kitsu.Hostname) != "" {
		setup.SetAppManagedKitsuHostname(conf.Kitsu.Hostname)
	}
	if apiBase := strings.TrimSpace(model.GetSetting(db, setup.KitsuAPIBaseURLSettingKey)); apiBase != "" {
		if normalized, err := setup.NormalizeKitsuURL(apiBase, setup.APISourceExplicit); err == nil {
			os.Setenv("KITSU_API_BASE_URL", normalized.ResolvedAPIBaseURL)
		}
	}
	hostname = setup.DiscoverKitsuHost(db).RuntimeHost
	email = model.GetSetting(db, setup.RuntimeKitsuEmailSettingKey)
	if email == "" {
		email = os.Getenv(setup.RuntimeKitsuEmailEnv)
	}
	if email == "" {
		email = conf.Kitsu.Email
	}
	password = setup.StoredRuntimeKitsuPassword(db)
	if password == "" {
		password = conf.Kitsu.Password
	}
	if hostname != "" && !strings.HasSuffix(hostname, "/") {
		hostname += "/"
	}
	return
}

// getAdminKitsuHost resolves the Kitsu host for admin GET route wrappers using
// the short-TTL admin readiness cache so warm page renders perform zero live
// Kitsu discovery probes.
func getAdminKitsuHost(db *gorm.DB, conf config.Config) string {
	if strings.TrimSpace(os.Getenv("KITSU_HOSTNAME")) == "" && strings.TrimSpace(conf.Kitsu.Hostname) != "" {
		setup.SetAppManagedKitsuHostname(conf.Kitsu.Hostname)
	}
	if apiBase := strings.TrimSpace(model.GetSetting(db, setup.KitsuAPIBaseURLSettingKey)); apiBase != "" {
		if normalized, err := setup.NormalizeKitsuURL(apiBase, setup.APISourceExplicit); err == nil {
			os.Setenv("KITSU_API_BASE_URL", normalized.ResolvedAPIBaseURL)
		}
	}
	hostname := setup.AdminKitsuHostForUI(db)
	if hostname != "" && !strings.HasSuffix(hostname, "/") {
		hostname += "/"
	}
	return hostname
}

func getDiscordSettings(db *gorm.DB, conf config.Config) (botToken, guildID, webhookURL string) {
	botToken = setup.RuntimeDiscordBotToken(db)
	if botToken == "" && strings.TrimSpace(model.GetSetting(db, setup.RuntimeDiscordBotTokenSettingKey)) == "" {
		botToken = conf.Discord.BotToken
	}
	guildID = os.Getenv("DISCORD_GUILD_ID")
	if guildID == "" {
		guildID = conf.Discord.GuildID
	}
	webhookURL = os.Getenv("DISCORD_WEBHOOK_URL")
	if webhookURL == "" {
		webhookURL = conf.Discord.WebhookURL
	}
	return
}

// Polling concurrency guard.
// pollMu prevents overlapping polling cycles in the same process.
var pollMu sync.Mutex

// pollWork tracks the poll goroutines that may still touch the database, so
// shutdown waits for them before closing SQLite.
var pollWork sync.WaitGroup

// pollCtx is the cancellation root for polling. Shutdown cancels it first so
// in-flight Kitsu reads return instead of outliving SQLite.
var pollCtx, stopPolling = context.WithCancel(context.Background())

// trackPoll runs fn as poll work that shutdown waits for.
func trackPoll(fn func()) {
	pollWork.Add(1)
	go func() {
		defer pollWork.Done()
		fn()
	}()
}

var makeKitsuResponse = MakeKitsuResponseContext

var activeRuntime *runtimeManager

func isKitsuAuthError(err error) bool {
	if err == nil {
		return false
	}
	return strings.Contains(err.Error(), "HTTP status 401")
}

func redactExpiredNotificationPayloads(conf config.Config, db *gorm.DB, now time.Time) {
	days := conf.Notification.DeliveryPayloadRetentionDays
	if db == nil || days <= 0 {
		return
	}
	redacted, err := model.RedactDeliveredNotificationPayloads(db, now.UTC().AddDate(0, 0, -days), now.UTC(), model.NotificationPayloadRedactionBatchSize)
	if err != nil {
		slog.Error("Notification delivery payload retention failed", "error_class", "delivery_payload_retention_failed")
	} else if redacted > 0 {
		slog.Info("Notification delivery payload retention completed", "redacted_payloads", redacted)
	}
}

// lastPollProductionTaskCounts holds the raw per-production task counts from
// the most recent successful Kitsu poll, before any age filtering. It is the
// bot-visibility signal for the health view and the open-production liveness
// monitor. Written by MakeKitsuResponse, read by runOnePoll; the poll loop is
// single-flight (pollMu), so no additional synchronization is required.
var lastPollProductionTaskCounts map[string]int

// lastPollFailedProjects lists the projects whose task or entity read failed in
// the last poll. Their absence is a fetch failure, not a zero-task stall, so
// runOnePollContext tracks their consecutive failure streak separately.
var lastPollFailedProjects map[string]struct{}

// lastPollSucceededProjects lists the projects whose tasks and entities were
// both read successfully in the last poll. Only these productions advance their
// last-successful-poll timestamp for vanished-task detection.
var lastPollSucceededProjects map[string]struct{}

// lastPollOpenProjects lists the registered project IDs seen in the open
// projects list in the last poll.
var lastPollOpenProjects map[string]struct{}

// lastPollMissingProjects lists registered (non-ValidationOnly) project IDs
// that were absent from both the open projects list and the full projects list
// in the last poll.
var lastPollMissingProjects map[string]struct{}

// kitsuPersonIdentity is the name/email fallback identity of one Kitsu person.
type kitsuPersonIdentity struct {
	name  string
	email string
}

// lastPollPersonIdentities holds the identity of every person seen in the last
// successful Kitsu read, so forum assignee resolution can retry the user map
// with a name/email instead of only the Person ID. Written by
// MakeKitsuResponseContext (the poll loop) and read by the poll cycle and by
// the /interactions handler concurrently, so every access goes through
// personIdentitiesMu. The map itself is replaced wholesale, never mutated.
var (
	personIdentitiesMu       sync.RWMutex
	lastPollPersonIdentities map[string]kitsuPersonIdentity
)

func personIdentities(persons kitsu.Persons) map[string]kitsuPersonIdentity {
	identities := make(map[string]kitsuPersonIdentity, len(persons.Each))
	for _, person := range persons.Each {
		if id := strings.TrimSpace(person.ID); id != "" {
			identities[id] = kitsuPersonIdentity{name: person.FullName, email: person.Email}
		}
	}
	return identities
}

func setPollPersonIdentities(identities map[string]kitsuPersonIdentity) {
	personIdentitiesMu.Lock()
	lastPollPersonIdentities = identities
	personIdentitiesMu.Unlock()
}

// pollPersonIdentitiesLoaded is false until the first poll has read persons.
func pollPersonIdentitiesLoaded() bool {
	personIdentitiesMu.RLock()
	defer personIdentitiesMu.RUnlock()
	return len(lastPollPersonIdentities) > 0
}

// lastPollTaskStatuses holds the task statuses fetched by
// MakeKitsuResponseContext for the current poll cycle so runForumPoll does not
// repeat GET /api/data/task-status.
var lastPollTaskStatuses []kitsu.TaskStatus

// forumAssigneeIdentity returns the name/email of an assignee, if the person
// was fetched in this poll.
func forumAssigneeIdentity(kitsuPersonID string) (string, string) {
	personIdentitiesMu.RLock()
	identity, ok := lastPollPersonIdentities[kitsuPersonID]
	personIdentitiesMu.RUnlock()
	if !ok {
		return "", ""
	}
	return identity.name, identity.email
}

// forumAssigneeNames resolves the footer 担当 names of a task's assignees from
// the last poll's Kitsu identities. Unresolved IDs are skipped: an ID appearing
// in the footer as raw text helps nobody.
func forumAssigneeNames(projectID string, personIDs []string) []string {
	names := make([]string, 0, len(personIDs))
	for _, id := range personIDs {
		name, _ := forumAssigneeIdentity(id)
		if strings.TrimSpace(name) == "" {
			continue
		}
		names = append(names, name)
	}
	return names
}

// projectTasksResult is one project's task read.
type projectTasksResult struct {
	tasks   []kitsu.Task
	err     error
	elapsed time.Duration
}

// fetchProjectTasks reads every project's tasks with at most `limit` reads in
// flight (conf.Threads, minimum 1). Results keep the projects' order so the
// poll stays deterministic.
func fetchProjectTasks(ctx context.Context, projects []kitsu.Project, limit int) []projectTasksResult {
	if limit < 1 {
		limit = 1
	}
	results := make([]projectTasksResult, len(projects))
	slots := make(chan struct{}, limit)
	var wg sync.WaitGroup
	for i := range projects {
		slots <- struct{}{}
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			defer func() { <-slots }()
			started := time.Now()
			read, err := kitsu.GetProjectTasksWithContext(ctx, projects[i].ID)
			results[i] = projectTasksResult{tasks: read.Each, err: err, elapsed: time.Since(started)}
		}(i)
	}
	wg.Wait()
	return results
}

type registeredProjectIDsKey struct{}

func withRegisteredProjectIDs(ctx context.Context, ids map[string]struct{}) context.Context {
	return context.WithValue(ctx, registeredProjectIDsKey{}, ids)
}

func registeredProjectIDsFromContext(ctx context.Context) map[string]struct{} {
	if ctx == nil {
		return nil
	}
	ids, _ := ctx.Value(registeredProjectIDsKey{}).(map[string]struct{})
	return ids
}

type projectEntitiesResult struct {
	entities []kitsu.Entity
	err      error
}

// fetchProjectEntities reads each open, registered project's entities with at
// most `limit` reads in flight, keeping project order deterministic.
func fetchProjectEntities(ctx context.Context, projects []kitsu.Project, limit int) []projectEntitiesResult {
	if limit < 1 {
		limit = 1
	}
	results := make([]projectEntitiesResult, len(projects))
	slots := make(chan struct{}, limit)
	var wg sync.WaitGroup
	for i := range projects {
		slots <- struct{}{}
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			defer func() { <-slots }()
			read, err := kitsu.GetProjectEntitiesWithContext(ctx, projects[i].ID)
			results[i] = projectEntitiesResult{entities: read.Each, err: err}
		}(i)
	}
	wg.Wait()
	return results
}

// cachedTaskComments is a task's comments as of the last_comment_date they were
// read at, so an unchanged task costs no comment request.
type cachedTaskComments struct {
	lastCommentDate string
	comments        []kitsu.Comment
}

// taskCommentReads counts the per-task comment requests of the current poll.
var taskCommentReads atomic.Int64

var (
	taskCommentCacheMu sync.Mutex
	taskCommentCache   = map[string]cachedTaskComments{}
	// taskCommentCacheKey is the Kitsu connection the cache was filled from.
	taskCommentCacheKey string
)

// snapshotTaskCommentCache returns the cache only when it belongs to the given
// connection. After a switch of Kitsu host or token the previous connection's
// entries are dropped, so one connection's last_comment_date can never make
// another connection skip a comment read.
func snapshotTaskCommentCache(connectionKey string) map[string]cachedTaskComments {
	taskCommentCacheMu.Lock()
	defer taskCommentCacheMu.Unlock()
	if taskCommentCacheKey != connectionKey {
		return map[string]cachedTaskComments{}
	}
	snapshot := make(map[string]cachedTaskComments, len(taskCommentCache))
	for id, entry := range taskCommentCache {
		snapshot[id] = entry
	}
	return snapshot
}

func replaceTaskCommentCache(connectionKey string, next map[string]cachedTaskComments) {
	taskCommentCacheMu.Lock()
	taskCommentCache = next
	taskCommentCacheKey = connectionKey
	taskCommentCacheMu.Unlock()
}

// loadTaskComments returns the task's comments, reading them only when
// last_comment_date differs from the cached read. A task without a
// last_comment_date has no comments. On a failed read the previous cache entry
// is kept (so the next poll retries) and ok is false.
func loadTaskComments(ctx context.Context, task kitsu.Task, previous, next map[string]cachedTaskComments, nextMu *sync.Mutex) (comments kitsu.Comments, ok bool) {
	date := strings.TrimSpace(task.LastCommentDate)
	if date == "" {
		return kitsu.Comments{}, true
	}
	cached, hit := previous[task.ID]
	if hit && cached.lastCommentDate == date {
		nextMu.Lock()
		next[task.ID] = cached
		nextMu.Unlock()
		return kitsu.Comments{Each: append([]kitsu.Comment(nil), cached.comments...)}, true
	}
	taskCommentReads.Add(1)
	fetched, err := kitsu.GetTaskCommentsWithContext(ctx, task.ID)
	if err != nil {
		slog.Warn("Task comments fetch failed; comment diff skipped for this task", "error_class", "kitsu_comments_fetch_failed", "taskID", task.ID, "error", err)
		if hit {
			nextMu.Lock()
			next[task.ID] = cached
			nextMu.Unlock()
		}
		return kitsu.Comments{}, false
	}
	nextMu.Lock()
	next[task.ID] = cachedTaskComments{lastCommentDate: date, comments: fetched.Each}
	nextMu.Unlock()
	return kitsu.Comments{Each: append([]kitsu.Comment(nil), fetched.Each...)}, true
}

// pollStallThreshold is the number of consecutive zero-task polls before an
// open production is reported as stalled to the operations channel.
const pollStallThreshold = 3

// sendOpsWebhookMessage sends an operations-channel webhook message. It is a
// variable so tests can observe deliveries without hitting Discord.
var sendOpsWebhookMessage = discord.SendMessage

// sendOpsChannelMessage sends an operations-channel message via the bot token.
// It is a variable so tests can observe deliveries without hitting Discord.
var sendOpsChannelMessage = discord.SendChannelMessage

// openOpsDMChannel opens (or reuses) the DM channel for an operations-alert
// recipient. It is a variable so tests can observe deliveries without hitting
// Discord.
var openOpsDMChannel = discord.OpenDMChannel

// sendOpsDMMessage sends an operations-alert message to an open DM channel via
// the bot token. It is a variable so tests can observe deliveries without
// hitting Discord.
var sendOpsDMMessage = discord.SendDirectMessage

type opsAlertSpec struct {
	noDestErrClass string
	noDestMsg      string
	failErrClass   string
	failMsg        string
	okErrClass     string
	okMsg          string
	extraKey       string
	extraVal       any
}

// opsAlertDestinationConfigured reports whether any ops alert destination is
// set. Callers use it to tell "nowhere to send" (never retry) apart from a
// send that failed (re-arm, bounded by setup.MaxOpsAlertRetries).
func opsAlertDestinationConfigured(conf config.Config, db *gorm.DB) bool {
	_, _, opsWebhookURL := getDiscordSettings(db, conf)
	return setup.AppOpsAlertChannelID(db) != "" || setup.AppOpsAlertDMUserID(db) != "" || opsWebhookURL != ""
}

// sendOpsAlert delivers an operations alert to the configured destinations
// and reports whether at least one destination accepted it. Callers that do
// not need the delivery result may ignore the return value.
func sendOpsAlert(conf config.Config, db *gorm.DB, project model.Project, buildPayload func(lang string) discord.Payload, spec opsAlertSpec) bool {
	botToken, _, opsWebhookURL := getDiscordSettings(db, conf)
	opsChannelID := setup.AppOpsAlertChannelID(db)
	opsDMUserID := setup.AppOpsAlertDMUserID(db)
	if opsChannelID == "" && opsDMUserID == "" && opsWebhookURL == "" {
		slog.Warn(spec.noDestMsg,
			"error_class", spec.noDestErrClass,
			"productionID", project.KitsuProjectID,
			"productionName", project.Name,
			spec.extraKey, spec.extraVal)
		return false
	}
	lang := discord.NotificationLanguage(project.Language)
	payload := buildPayload(lang)
	// The alert text carries Kitsu names, and a Task Type or Production name
	// can contain @everyone, @here or role syntax. Every operations alert goes
	// out with mention parsing disabled, whatever the caller built.
	payload.AllowedMentions = discord.NoMentions()
	delivered := false
	if opsChannelID != "" {
		if res := sendOpsChannelMessage(botToken, opsChannelID, payload); res.MessageID == "" {
			slog.Warn(spec.failMsg,
				"error_class", spec.failErrClass,
				"destination", "channel",
				"productionID", project.KitsuProjectID,
				"category", res.FailureCategory)
		} else {
			delivered = true
		}
	}
	if opsDMUserID != "" {
		dmChannelID, err := openOpsDMChannel(botToken, opsDMUserID)
		if err != nil {
			slog.Warn(spec.failMsg,
				"error_class", spec.failErrClass,
				"destination", "dm",
				"productionID", project.KitsuProjectID,
				"category", "dm_channel_unavailable",
				"err", err)
		} else if res := sendOpsDMMessage(botToken, dmChannelID, payload); res.MessageID == "" {
			slog.Warn(spec.failMsg,
				"error_class", spec.failErrClass,
				"destination", "dm",
				"productionID", project.KitsuProjectID,
				"category", res.FailureCategory)
		} else {
			delivered = true
		}
	}
	if opsWebhookURL != "" {
		if res := sendOpsWebhookMessage(payload, opsWebhookURL, "", ""); res.MessageID == "" {
			slog.Warn(spec.failMsg,
				"error_class", spec.failErrClass,
				"destination", "webhook",
				"productionID", project.KitsuProjectID,
				"category", res.FailureCategory)
		} else {
			delivered = true
		}
	}
	if delivered {
		slog.Warn(spec.okMsg,
			"error_class", spec.okErrClass,
			"productionID", project.KitsuProjectID,
			"productionName", project.Name,
			spec.extraKey, spec.extraVal)
	}
	return delivered
}

// notifyProductionStall sends the one-shot stall notice for a production to
// the operations channel. It returns true only when the notice was delivered
// to at least one configured destination, so the caller can re-arm its
// one-shot flag when delivery fails.
func notifyProductionStall(conf config.Config, db *gorm.DB, project model.Project, zeroPolls int) bool {
	return sendOpsAlert(conf, db, project, func(lang string) discord.Payload {
		title := "KitsuSync 死活監視: タスクが見えません"
		body := fmt.Sprintf("Production「%s」(%s) が open のまま、%d 回連続でポーリング結果が 0 件です。Kitsu 側の疎通・権限を確認してください。",
			project.Name, project.KitsuProjectID, zeroPolls)
		if lang == "en" {
			title = "KitsuSync liveness: no tasks visible"
			body = fmt.Sprintf("Production %q (%s) is open but %d consecutive polls returned 0 tasks. Check Kitsu connectivity and permissions.",
				project.Name, project.KitsuProjectID, zeroPolls)
		}
		return discord.Payload{Content: "**" + title + "**\n" + body}
	}, opsAlertSpec{
		noDestErrClass: "production_stall_no_ops_channel",
		noDestMsg:      "Open production reports zero visible tasks but no operations channel is configured",
		failErrClass:   "production_stall_notify_failed",
		failMsg:        "Production stall notice could not be delivered to the operations channel",
		okErrClass:     "production_stall_detected",
		okMsg:          "Open production reports zero visible tasks",
		extraKey:       "consecutiveZeroPolls",
		extraVal:       zeroPolls,
	})
}

// notifyProductionFetchFailure sends the one-shot fetch-failure notice for a
// production to the operations channel using the same threshold and delivery
// path as notifyProductionStall. Like it, the return value reports whether the
// notice was delivered.
func notifyProductionFetchFailure(conf config.Config, db *gorm.DB, project model.Project, consecutiveFailures int) bool {
	return sendOpsAlert(conf, db, project, func(lang string) discord.Payload {
		title := "KitsuSync 死活監視: タスクの取得に失敗しています"
		body := fmt.Sprintf("Production「%s」(%s) のタスク取得が %d 回連続で失敗しています。Kitsu 側の権限・疎通を確認してください。",
			project.Name, project.KitsuProjectID, consecutiveFailures)
		if lang == "en" {
			title = "KitsuSync liveness: production fetch failing"
			body = fmt.Sprintf("Production %q (%s) failed to fetch tasks %d consecutive times. Check Kitsu permissions and connectivity.",
				project.Name, project.KitsuProjectID, consecutiveFailures)
		}
		return discord.Payload{Content: "**" + title + "**\n" + body}
	}, opsAlertSpec{
		noDestErrClass: "production_fetch_failure_no_ops_channel",
		noDestMsg:      "Open production task fetch keeps failing but no operations channel is configured",
		failErrClass:   "production_fetch_failure_notify_failed",
		failMsg:        "Production fetch-failure notice could not be delivered to the operations channel",
		okErrClass:     "production_fetch_failure_detected",
		okMsg:          "Open production task fetch failed repeatedly",
		extraKey:       "consecutiveFetchFailures",
		extraVal:       consecutiveFailures,
	})
}

// notifyProductionMissing sends the one-shot notice for a production that is
// no longer present in Kitsu to the operations channel. It returns true only
// when the notice was delivered to at least one configured destination, so
// the caller can defer its notified marker until delivery actually happens.
func notifyProductionMissing(conf config.Config, db *gorm.DB, project model.Project) bool {
	return sendOpsAlert(conf, db, project, func(lang string) discord.Payload {
		title := "KitsuSync 監視: Production が Kitsu に存在しません"
		body := fmt.Sprintf("Production「%s」(%s) は Kitsu で削除されたため見つかりません。不要なら設定から接続を解除してください。",
			project.Name, project.KitsuProjectID)
		if lang == "en" {
			title = "KitsuSync monitor: production not found in Kitsu"
			body = fmt.Sprintf("Production %q (%s) was not found in Kitsu (it may have been deleted). If it is no longer needed, disconnect it from Settings.",
				project.Name, project.KitsuProjectID)
		}
		return discord.Payload{Content: "**" + title + "**\n" + body}
	}, opsAlertSpec{
		noDestErrClass: "production_missing_in_kitsu",
		noDestMsg:      "Registered production is missing in Kitsu but no operations channel is configured",
		failErrClass:   "production_missing_in_kitsu_notify_failed",
		failMsg:        "Production missing-in-Kitsu notice could not be delivered to the operations channel",
		okErrClass:     "production_missing_in_kitsu",
		okMsg:          "Registered production is missing in Kitsu",
		extraKey:       "source",
		extraVal:       "kitsu_poll",
	})
}

// forumUnroutedAlertsPerPoll bounds the unrouted Task Type notices one poll
// sends. An environment that has several Task Types in use hears about them
// over a few polls instead of in one burst.
const forumUnroutedAlertsPerPoll = 3

// forumPollObservedEveryProduction reports whether this poll saw every
// Production that runs the forum path. A Production whose task or entity fetch
// failed is missing from the poll, so the Task Types it already uses are
// invisible in this cycle: baselining now would leave them unmarked, and they
// would all be reported as new — and notified at once — on the first poll that
// does see them.
func forumPollObservedEveryProduction(db *gorm.DB) bool {
	if db == nil {
		return true
	}
	if !db.Migrator().HasTable(&model.ProductionForumConfig{}) {
		return true
	}
	var productionIDs []string
	if err := db.Model(&model.ProductionForumConfig{}).Pluck("production_id", &productionIDs).Error; err != nil {
		slog.Warn("Forum configurations could not be read; the unrouted Task Type baseline waits for a poll that can",
			"error_class", "forum_unrouted_baseline_configs_unreadable",
			"err", err)
		return false
	}
	for _, productionID := range productionIDs {
		if _, failed := lastPollFailedProjects[productionID]; failed {
			return false
		}
	}
	return true
}

// notifyUnroutedTaskTypes reports the unrouted Task Types one poll found and
// returns how many notices were sent. The first poll after this notice shipped
// only records a baseline: the Task Types already in use are existing state, not
// news, so the owner is not told about all of them at once on upgrade. A poll
// that could not see every Production records no baseline, because the Task
// Types it could not see would then arrive as a burst later. Later polls tell
// the owner about the types they see — a type that appeared, or started
// carrying real tasks, after the baseline included — at most
// forumUnroutedAlertsPerPoll per poll; the rest stay unmarked for the next poll.
func notifyUnroutedTaskTypes(conf config.Config, db *gorm.DB, sightings []forum.UnroutedTaskType, observedEveryProduction bool) int {
	if db == nil {
		return 0
	}
	if !model.UnroutedTaskTypeBaselineRecorded(db) {
		if !observedEveryProduction {
			// Nothing is baselined from a partial poll: the Task Types of the
			// Production it could not see would be missing from the baseline
			// and would be announced as new, all at once, once it recovers.
			slog.Warn("Unrouted Task Type baseline deferred: this poll did not see every Production",
				"error_class", "forum_unrouted_baseline_deferred")
			return 0
		}
		if err := recordUnroutedTaskTypeBaseline(db, sightings); err != nil {
			// Nothing is sent until the baseline is durable: a notice now could
			// be the first of the burst this baseline exists to prevent.
			slog.Warn("Unrouted Task Type baseline could not be recorded; the notices stay silent until it is",
				"error_class", "forum_unrouted_baseline_failed",
				"err", err)
		}
		return 0
	}
	sent := 0
	for _, sighting := range sightings {
		if sent >= forumUnroutedAlertsPerPoll {
			break
		}
		if notifyUnroutedTaskType(conf, db, sighting) {
			sent++
		}
	}
	return sent
}

// recordUnroutedTaskTypeBaseline writes the "already reported" marker for every
// sighting the baseline poll found, then records that the baseline ran — also
// when the poll found none, so a later first sighting is news. A failed write
// returns the error and leaves the baseline unrecorded.
func recordUnroutedTaskTypeBaseline(db *gorm.DB, sightings []forum.UnroutedTaskType) error {
	at := time.Now().UTC().Format(time.RFC3339)
	for _, sighting := range sightings {
		key := model.UnroutedTaskTypeAlertKey(sighting.ProductionID, sighting.TaskTypeID)
		if err := model.SetSettingWithError(db, key, at); err != nil {
			return err
		}
	}
	return model.SetSettingWithError(db, model.SettingUnroutedTaskTypeBaseline, at)
}

// notifyUnroutedTaskType tells the operations destination — once per Task Type
// — that a Task Type with real tasks has no forum route, asks the owner what to
// do, and points at the admin forum settings where the forum can be created.
// The persistent marker is written only after a destination accepted the
// message, so a failed delivery is retried on the next poll, while
// SaveProductionForumSettings clears the marker once the Task Type is routed.
func notifyUnroutedTaskType(conf config.Config, db *gorm.DB, sighting forum.UnroutedTaskType) bool {
	key := model.UnroutedTaskTypeAlertKey(sighting.ProductionID, sighting.TaskTypeID)
	if strings.TrimSpace(model.GetSetting(db, key)) != "" {
		return false
	}
	project := model.Project{KitsuProjectID: sighting.ProductionID, Name: sighting.ProductionName}
	if registered := model.FindProjectByKitsuID(db, sighting.ProductionID); registered != nil {
		project = *registered
	}
	destinationSet := opsAlertDestinationConfigured(conf, db)
	if destinationSet {
		// A destination that kept refusing is given up, like a dead one for the
		// other one-shot ops alerts.
		if !setup.Stats.AllowUnroutedTaskTypeAttempt(key) {
			return false
		}
	} else if !setup.Stats.TakeUnroutedTaskTypeNoDestinationWarning(key) {
		// Nothing to send to and nothing to retry: warn once per Task Type
		// instead of once per poll, exactly like the stall alert.
		return false
	}
	delivered := sendOpsAlert(conf, db, project, func(lang string) discord.Payload {
		title := setup.OpsAlertText(lang, "ops_alert.unrouted_task_type_title")
		body := fmt.Sprintf(setup.OpsAlertText(lang, "ops_alert.unrouted_task_type_body"), project.Name, sighting.TaskTypeName)
		return discord.Payload{Content: "**" + title + "**\n" + body}
	}, opsAlertSpec{
		noDestErrClass: "forum_unrouted_task_type_no_ops_channel",
		noDestMsg:      "A Task Type has tasks but no forum route, and no operations destination is configured",
		failErrClass:   "forum_unrouted_task_type_notify_failed",
		failMsg:        "Unrouted Task Type notice could not be delivered to the operations destination",
		okErrClass:     "forum_unrouted_task_type_detected",
		okMsg:          "A Task Type has tasks but no forum route",
		extraKey:       "taskTypeName",
		extraVal:       sighting.TaskTypeName,
	})
	if delivered {
		if err := model.SetSettingWithError(db, key, time.Now().UTC().Format(time.RFC3339)); err != nil {
			// The notice went out but could not be recorded. The failure count
			// is deliberately not cleared and counts this attempt, so a write
			// that keeps failing cannot re-send the notice on every poll for
			// ever; the retry stays bounded like a failed delivery.
			slog.Warn("Unrouted Task Type notice was delivered but its marker could not be stored; it may be sent again",
				"error_class", "forum_unrouted_task_type_marker_failed",
				"productionID", sighting.ProductionID,
				"taskTypeID", sighting.TaskTypeID,
				"err", err)
			if destinationSet {
				setup.Stats.RecordUnroutedTaskTypeDeliveryFailure(key)
			}
			return true
		}
		setup.Stats.ClearUnroutedTaskTypeDeliveryFailures(key)
		return true
	}
	// The send failed: no marker is written, so the next poll retries it while
	// the failure count keeps the retries bounded.
	if destinationSet {
		setup.Stats.RecordUnroutedTaskTypeDeliveryFailure(key)
	}
	return false
}

// productionMissingRetryInterval bounds how often a failed missing-production
// notice is retried: the poll loop calls handleProductionMissing every cycle,
// so without a bound a dead ops webhook would be POSTed to (and warned about)
// on every poll until it recovers.
const productionMissingRetryInterval = 30 * time.Minute

func handleProductionMissing(conf config.Config, db *gorm.DB, project model.Project) {
	if db == nil {
		return
	}
	key := model.ProductionMissingSettingKey(project.KitsuProjectID)
	if strings.TrimSpace(model.GetSetting(db, key)) != "" {
		return
	}
	attemptKey := key + ".last_attempt"
	if raw := strings.TrimSpace(model.GetSetting(db, attemptKey)); raw != "" {
		if last, err := time.Parse(time.RFC3339, raw); err == nil && time.Since(last) < productionMissingRetryInterval {
			return
		}
	}
	model.SetSetting(db, attemptKey, time.Now().UTC().Format(time.RFC3339))
	if !notifyProductionMissing(conf, db, project) {
		return
	}
	model.SetSetting(db, key, time.Now().UTC().Format(time.RFC3339))
	model.DeleteSetting(db, attemptKey)
}

func persistForumTargetProblems(db *gorm.DB, productionID string, problems []string) {
	pid := strings.TrimSpace(productionID)
	if db == nil || pid == "" {
		return
	}
	key := setup.ForumTargetProblemsSettingPrefix + pid
	if len(problems) == 0 {
		model.DeleteSetting(db, key)
		return
	}
	payload := setup.ForumTargetProblemRecord{
		Problems:  problems,
		CheckedAt: time.Now().UTC().Format(time.RFC3339),
	}
	if encoded, err := json.Marshal(payload); err == nil {
		model.SetSetting(db, key, string(encoded))
	}
}

func runOnePoll(conf config.Config, db *gorm.DB) {
	runOnePollContext(context.Background(), conf, db)
}

// runOnePollContext runs one poll with a cancellation root. Cancelling ctx
// aborts the Kitsu reads in flight and leaves the remaining work undone.
func runOnePollContext(ctx context.Context, conf config.Config, db *gorm.DB) {
	if strings.EqualFold(strings.TrimSpace(os.Getenv("KITSUSYNC_DISABLE_POLL")), "1") {
		slog.Info("Poll skipped by local audit guard")
		return
	}
	if !pollMu.TryLock() {
		slog.Warn("Previous poll still running; skipping this cycle to prevent duplicate Discord messages")
		return
	}
	defer pollMu.Unlock()
	started := time.Now()

	// Poll Kitsu with runtime credentials from DB/env/conf priority.
	lastPollTaskStatuses = nil
	lastPollFailedProjects = nil
	lastPollOpenProjects = nil
	lastPollMissingProjects = nil
	pollCtx := ctx
	if db != nil {
		registered := make(map[string]struct{})
		for _, project := range model.ListProjects(db) {
			if id := strings.TrimSpace(project.KitsuProjectID); id != "" && !project.ValidationOnly {
				registered[id] = struct{}{}
			}
		}
		pollCtx = withRegisteredProjectIDs(ctx, registered)
	}
	kitsuResponse, baselineResponse, err := makeKitsuResponse(pollCtx, conf)
	if err != nil {
		if isKitsuAuthError(err) && activeRuntime.noteKitsuAuthFailure() {
			slog.Warn("Kitsu authentication failed during poll; runtime degraded", "error_class", "kitsu_auth_failed", "err", err)
		}
		setup.Stats.RecordPollError(err.Error())
		slog.Error("Kitsu poll failed", "error_class", "kitsu_fetch_failed", "err", err)
		if db != nil {
			for _, project := range model.ListProjects(db) {
				if project.KitsuProjectID == "" || project.ValidationOnly {
					continue
				}
				recordProductionFetchFailureIfFailed(conf, db, project)
			}
		}
		return
	}
	if activeRuntime.noteKitsuPollSuccess() {
		slog.Info("Kitsu poll authentication recovered; runtime configured", "error_class", "kitsu_auth_recovered")
	}
	if conf.Log {
		slog.Info("Done MakeKitsuResponse")
	}
	taskCount := len(kitsuResponse)
	runForumPoll(baselineResponse, lastPollTaskStatuses, conf, db)
	// Daily 09:00 JST digest DMs to configured reviewers.
	runMorningDigestIfDue(conf, db)
	// Hourly sync of Kitsu display names from live Discord guild members.
	runDisplayNameSyncIfDue(pollCtx, conf, db)
	// Per-production visibility and liveness: raw task counts (before age
	// filtering) tell whether the bot still sees each open production.
	// Validation-only profile projects are read-only fixtures and must never
	// raise liveness alerts.
	if db != nil {
		for _, project := range model.ListProjects(db) {
			if project.KitsuProjectID == "" || project.ValidationOnly {
				continue
			}
			if _, missing := lastPollMissingProjects[project.KitsuProjectID]; missing {
				handleProductionMissing(conf, db, project)
				continue
			}
			if _, seen := lastPollOpenProjects[project.KitsuProjectID]; seen || lastPollProductionTaskCounts[project.KitsuProjectID] > 0 {
				if model.ProductionMissingInKitsu(db, project.KitsuProjectID) {
					model.DeleteSetting(db, model.ProductionMissingSettingKey(project.KitsuProjectID))
					model.DeleteSetting(db, model.ProductionMissingSettingKey(project.KitsuProjectID)+".last_attempt")
				}
			}
			if recordProductionFetchFailureIfFailed(conf, db, project) {
				continue
			}
			visible := lastPollProductionTaskCounts[project.KitsuProjectID]
			setup.Stats.RecordProductionPoll(project.KitsuProjectID, visible)
			if setup.Stats.TakeStallNotification(project.KitsuProjectID) {
				if !notifyProductionStall(conf, db, project, pollStallThreshold) && opsAlertDestinationConfigured(conf, db) {
					// The flag is taken before the send, so a failed delivery
					// must re-arm it: otherwise the alert of this stall
					// episode is lost until the production reports tasks.
					// With no destination configured there is nothing to
					// retry, so the flag stays taken (one warning per episode).
					setup.Stats.ReleaseStallNotification(project.KitsuProjectID)
				}
			}
		}
	}
	setup.Stats.RecordPollWithDuration(taskCount, time.Since(started))
}

// recordProductionFetchFailureIfFailed records a fetch failure and sends the
// one-shot ops alert if project failed in the current poll. It returns true
// when project was in lastPollFailedProjects.
func recordProductionFetchFailureIfFailed(conf config.Config, db *gorm.DB, project model.Project) bool {
	if _, failed := lastPollFailedProjects[project.KitsuProjectID]; !failed {
		return false
	}
	setup.Stats.RecordProductionFetchFailure(project.KitsuProjectID)
	if setup.Stats.TakeFetchFailureNotification(project.KitsuProjectID) {
		if !notifyProductionFetchFailure(conf, db, project, pollStallThreshold) && opsAlertDestinationConfigured(conf, db) {
			// Re-arm the flag after a failed delivery so the next poll retries
			// (same reason as the stall notice above).
			setup.Stats.ReleaseFetchFailureNotification(project.KitsuProjectID)
		}
	}
	return true
}

func configureSQLite(db *gorm.DB) (*sql.DB, error) {
	sqlDB, err := db.DB()
	if err != nil {
		return nil, err
	}

	sqlDB.SetMaxOpenConns(1)
	sqlDB.SetMaxIdleConns(1)
	sqlDB.SetConnMaxLifetime(0)
	sqlDB.SetConnMaxIdleTime(0)

	pragmas := []string{
		"PRAGMA journal_mode=WAL;",
		"PRAGMA synchronous=NORMAL;",
		"PRAGMA busy_timeout=5000;",
		"PRAGMA foreign_keys=ON;",
	}
	for _, pragma := range pragmas {
		if err := db.Exec(pragma).Error; err != nil {
			return nil, err
		}
	}

	var journalMode string
	var synchronous int
	var busyTimeout int
	var foreignKeys int
	if err := sqlDB.QueryRow("PRAGMA journal_mode;").Scan(&journalMode); err != nil {
		return nil, err
	}
	if err := sqlDB.QueryRow("PRAGMA synchronous;").Scan(&synchronous); err != nil {
		return nil, err
	}
	if err := sqlDB.QueryRow("PRAGMA busy_timeout;").Scan(&busyTimeout); err != nil {
		return nil, err
	}
	if err := sqlDB.QueryRow("PRAGMA foreign_keys;").Scan(&foreignKeys); err != nil {
		return nil, err
	}
	if foreignKeys != 1 {
		return nil, fmt.Errorf("sqlite foreign key enforcement is disabled")
	}

	slog.Info("SQLite pragmas configured",
		"journalMode", journalMode,
		"synchronous", synchronous,
		"busyTimeoutMs", busyTimeout,
		"foreignKeys", foreignKeys,
		"maxOpenConns", 1)

	return sqlDB, nil
}

// openHealthCheckSQLite opens a dedicated single-connection SQLite handle for
// /health so liveness pings do not block behind the main MaxOpenConns(1) pool
// during long notification polls.
func openHealthCheckSQLite(dbPath string) (*sql.DB, error) {
	healthDB, err := sql.Open("sqlite3", dbPath)
	if err != nil {
		return nil, err
	}
	healthDB.SetMaxOpenConns(1)
	healthDB.SetMaxIdleConns(1)
	healthDB.SetConnMaxLifetime(0)
	healthDB.SetConnMaxIdleTime(0)
	if _, err := healthDB.Exec("PRAGMA busy_timeout=2000;"); err != nil {
		_ = healthDB.Close()
		return nil, err
	}
	return healthDB, nil
}

// migrateApplicationSchema applies the complete persistent schema before any
// handler can accept an authenticated request. In particular, AdminSession was
// added after earlier installations already had SQLite data, so migration
// failures must stop startup instead of surfacing later as a generic login
// persistence error.
func migrateApplicationSchema(db *gorm.DB) error {
	if db == nil {
		return fmt.Errorf("database is unavailable")
	}
	if err := db.Exec("DROP INDEX IF EXISTS idx_checker_maps_task_type").Error; err != nil {
		return fmt.Errorf("remove legacy checker map index: %w", err)
	}
	// The outbox claim query filters on next_attempt_at (not not_before) and
	// orders rows within a task. Drop the old indexes so AutoMigrate rebuilds
	// them as (state, next_attempt_at, id) and (task_id, state, id).
	for _, idx := range []string{"idx_forum_outbox_due", "idx_forum_outbox_task"} {
		if err := db.Exec("DROP INDEX IF EXISTS " + idx).Error; err != nil {
			return fmt.Errorf("remove legacy forum outbox index: %w", err)
		}
	}
	// Earlier versions created idx_forum_outbox_task_claim on (task_id, id)
	// without state. Drop it when state is missing so AutoMigrate rebuilds it
	// with (task_id, state, id).
	var taskClaimCols []struct {
		Name string `gorm:"column:name"`
	}
	if err := db.Raw("PRAGMA index_info('idx_forum_outbox_task_claim')").Scan(&taskClaimCols).Error; err == nil && len(taskClaimCols) > 0 {
		hasState := false
		for _, col := range taskClaimCols {
			if col.Name == "state" {
				hasState = true
				break
			}
		}
		if !hasState {
			if err := db.Exec("DROP INDEX IF EXISTS idx_forum_outbox_task_claim").Error; err != nil {
				return fmt.Errorf("remove outdated forum outbox task claim index: %w", err)
			}
		}
	}
	if err := db.AutoMigrate(
		&model.Task{},
		&model.Project{},
		&model.ProjectWebhook{},
		&model.ProductionChannelMapping{},
		&model.ProductionNotificationConfig{},
		&model.ProductionNotificationRoute{},
		&model.NotificationRoutingDiagnosis{},
		&model.UserMap{},
		&model.CheckerMap{},
		&model.Setting{},
		&model.AdminSession{},
		&model.AuditLog{},
		&model.ProjectUserMap{},
		&model.ProjectCheckerMap{},
		&model.ProjectReviewerTarget{},
		&model.ProjectSetting{},
		&model.ProductionNotificationWriteLock{},
		&model.NotificationDeliveryEvent{},
		&model.ManagedChannelDeletion{},
		&model.ProductionForumConfig{},
		&model.ProductionForumRoute{},
		&model.ProductionForumStatusRole{},
		&model.ProductionForumTag{},
		&model.ProductionHandoffConfig{},
		&model.ProductionHandoffProductType{},
		&model.ProductionHandoffRoute{},
		&model.HandoffEvent{},
		&model.ForumBaseline{},
		&model.ForumTask{},
		&model.ForumTransition{},
		&model.ForumOutbox{},
		&model.ForumFlapState{},
		&model.ForumDMChannel{},
		&model.StudioStatusPolicy{},
		&model.StudioTaskRoute{},
		&model.ProductionTaskRoute{},
		&model.NotificationDecision{},
	); err != nil {
		return fmt.Errorf("migrate application schema: %w", err)
	}
	// Forum outbox rows claimed by a previous process are re-queued rather than
	// resolved by lookup: a duplicate post is worse than a late one.
	if err := forum.ReconcileSendingRows(db); err != nil {
		return fmt.Errorf("reconcile forum outbox: %w", err)
	}
	// Legacy rows written with "" instead of NULL collide on the thread unique
	// index; move them once at startup.
	if err := model.MigrateLegacyEmptyForumThreadIDs(db); err != nil {
		return fmt.Errorf("migrate forum thread ids: %w", err)
	}
	// Episode handoffs are unique per (episode, receiving task); a partial
	// index keeps the empty legacy keys out of the constraint.
	if err := db.Exec("CREATE UNIQUE INDEX IF NOT EXISTS idx_handoff_events_episode_receiver ON handoff_events (episode_key, notify_task_id) WHERE episode_key <> ''").Error; err != nil {
		return fmt.Errorf("migrate handoff episode index: %w", err)
	}
	return nil
}

func newApplicationHTTPServer(handler http.Handler) *http.Server {
	return &http.Server{
		Addr:              ":8090",
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      90 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    32 << 10,
	}
}

// logLevelForEnv maps APP_ENV to the log level: development opts into DEBUG,
// everything else (production, staging, unset) stays at INFO.
func logLevelForEnv(appEnv string) slog.Level {
	if appEnv == "development" {
		return slog.DebugLevel
	}
	return slog.InfoLevel
}

func main() {
	// The standard library logger writes to stderr and is used by the CLI
	// paths. Keep it on the same redacting boundary as the application logger.
	log.SetOutput(logutil.NewRedactingWriter(os.Stderr))
	stdslog.SetDefault(stdslog.New(stdslog.NewTextHandler(logutil.NewRedactingWriter(os.Stderr), nil)))
	slog.Configure(func(logger *slog.SugaredLogger) {
		f := logger.Formatter.(*slog.TextFormatter)
		f.EnableColor = true
		f.SetTemplate("[{{datetime}}] [{{level}}] [{{caller}}]\t{{message}} {{data}} {{extra}}\n")
		f.ColorTheme = slog.ColorTheme
		// Wrap stdout so docker compose logs output is also redacted
		logger.Output = logutil.NewRedactingWriter(os.Stdout)
	})

	// Log level: default INFO, APP_ENV=development opts into DEBUG. The file
	// handler needs the level explicitly: gookit/slog applies SetLogLevel only
	// to the std handler, a handler built with AllLevels ignores it.
	appEnv := os.Getenv("APP_ENV")
	logLevel := logLevelForEnv(appEnv)

	applyProcessUmask()

	rotateW, err := rotatefile.NewWriter(&rotatefile.Config{
		Filepath:   "./logs/all-levels.log",
		MaxSize:    10 * rotatefile.OneMByte,
		BackupNum:  5,
		FilePerm:   0600,
		RenameFunc: rotatefile.DefaultFilenameFn,
	})
	if err != nil {
		log.Fatalf("failed to open log file: %v", err)
	}
	// The rotate writer is intentionally not closed: gookit/slog v0.5.5's
	// rotatefile races Writer.Close against the clean-up goroutine it starts
	// on the first write (both touch the stop-channel fields without
	// synchronization). Writes go straight to the file, so process exit
	// loses nothing.

	redactingWriter := logutil.NewRedactingWriter(rotateW)
	h1 := handler.NewSimpleHandler(redactingWriter, logLevel)
	slog.PushHandler(h1)
	slog.SetLogLevel(logLevel)

	if logLevel == slog.DebugLevel {
		slog.Debug("App started", "env", appEnv, "log_level", "DEBUG")
	} else {
		slog.Info("App started", "env", appEnv, "log_level", "INFO")
	}

	start := time.Now()

	conf := config.Read()
	// Make the configured conf.toml host available to the UI/runtime fallback
	// path without overriding an explicitly saved SQLite endpoint.
	if strings.TrimSpace(os.Getenv("KITSU_HOSTNAME")) == "" && strings.TrimSpace(conf.Kitsu.Hostname) != "" {
		setup.SetAppManagedKitsuHostname(conf.Kitsu.Hostname)
	}

	// Kitsu 応答本文の上限を反映（F1）。未設定（0）なら既定の 64 MiB のまま。
	if conf.Kitsu.MaxResponseMB > 0 {
		if err := request.ConfigureMaxResponseBodyLimit(int64(conf.Kitsu.MaxResponseMB) << 20); err != nil {
			slog.Warn("config validation: kitsu.maxResponseMB ignored", "error_class", "invalid_max_response_mb", "err", err)
		}
	}

	if issues := conf.Validate(); len(issues) > 0 {
		fatalConfig := false
		for _, msg := range issues {
			if strings.HasPrefix(msg, "[FATAL]") {
				fatalConfig = true
				slog.Error("config validation: " + msg)
			} else {
				slog.Warn("config validation: " + msg)
			}
		}
		if fatalConfig {
			log.Fatal("configuration validation failed")
		}
	}

	if conf.Debug {
		os.Setenv("Debug", "true")
	}
	if err := secureRuntimeDataFiles("data"); err != nil {
		slog.Fatal("failed to secure runtime data files", "error_class", "runtime_file_permissions_failed")
		os.Exit(1)
	}

	dbPath := filepath.Join("data", "sqlite.db")
	db, err := gorm.Open(sqlite.Open(dbPath), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		slog.Fatal("failed to connect database")
		os.Exit(1)
	}
	setup.ConfigureSessionStore(db)
	sqlDB, err := configureSQLite(db)
	if err != nil {
		slog.Fatal("failed to configure sqlite", "err", err)
		os.Exit(1)
	}
	healthSQLDB, err := openHealthCheckSQLite(dbPath)
	if err != nil {
		slog.Fatal("failed to open health-check sqlite connection", "err", err)
		os.Exit(1)
	}
	if err := migrateApplicationSchema(db); err != nil {
		slog.Fatal("failed to migrate SQLite schema", "error_class", "schema_migration_failed")
		os.Exit(1)
	}
	model.PurgeLegacySensitiveData(db)

	if err := setup.MigrateRuntimeDiscordBotToken(db); err != nil {
		slog.Warn("Discord runtime token migration deferred", "error_class", "credential_migration_failed")
	}
	if err := setup.MigrateProjectWebhookURLs(db); err != nil {
		slog.Warn("Project webhook URL migration deferred", "error_class", "credential_migration_failed")
	}
	if persistedDiscordToken := setup.StoredRuntimeDiscordBotToken(db); persistedDiscordToken != "" {
		os.Setenv("DISCORD_BOT_TOKEN", persistedDiscordToken)
		slog.Debug("Discord runtime token loaded",
			"token_present", true,
		)
	}
	_, seedGuildID, _ := getDiscordSettings(db, conf)
	model.SeedProjectGuildFallback(db, seedGuildID)

	discord.UserMapResolver = func(projectID, kitsuPersonID, kitsuName, kitsuEmail string) string {
		return model.GetUserMapForProjectWithIdentity(db, projectID, kitsuPersonID, kitsuName, kitsuEmail)
	}
	discord.GoogleDriveURLResolver = func(projectID string) string {
		return model.GetProjectStorageURL(db, projectID)
	}
	discord.DiscordBotTokenResolver = func() string {
		botToken, _, _ := getDiscordSettings(db, conf)
		return botToken
	}
	discord.KitsuPublicURLResolver = func() string {
		return setup.PublicKitsuURL(db)
	}
	_, _, startupOpsWebhookURL := getDiscordSettings(db, conf)
	setup.SetEffectiveRuntimeConfig(setup.EffectiveRuntimeConfig{
		IgnoreMessagesDaysOld: conf.IgnoreMessagesDaysOld,
		TplPreset:             conf.TplPreset,
		OpsWebhookConfigured:  startupOpsWebhookURL != "",
	})

	// Forum-mode Productions are validated once at startup: a wrong forum or tag
	// ID would otherwise only surface as a failed post much later.
	safego.Go("forum target validation", func() {
		botToken, fallbackGuildID, _ := getDiscordSettings(db, conf)
		for _, project := range model.ListProjects(db) {
			if project.ValidationOnly || project.KitsuProjectID == "" {
				continue
			}
			settings, ok, err := model.LoadProductionForumSettings(db, project.KitsuProjectID)
			if err != nil || !ok {
				// No forum settings to validate against: drop any problems
				// recorded by an earlier validation so the health page does
				// not keep showing them for a production that no longer has
				// forum targets.
				persistForumTargetProblems(db, project.KitsuProjectID, nil)
				continue
			}
			guildID := strings.TrimSpace(settings.Config.GuildID)
			if guildID == "" {
				guildID = model.ResolveProjectGuildID(db, project.KitsuProjectID, fallbackGuildID)
			}
			problems := forum.ValidateForumTargets(db, project.KitsuProjectID, guildID, setup.ForumChannelLister(), botToken)
			persistForumTargetProblems(db, project.KitsuProjectID, problems)
			if strings.TrimSpace(settings.Config.GuildID) == "" {
				settings.Config.GuildID = guildID
			}
			problems = append(problems, setup.RefreshForumPermissionProblems(db, project.KitsuProjectID, project.Name, settings, botToken)...)
			for _, problem := range problems {
				slog.Warn("Forum target validation failed: "+problem, "event", "forum_target_validation_failed", "production_id", project.KitsuProjectID)
			}
		}
	})

	if conf.Log {
		slog.Info("Connected to database in %s", time.Since(start))
	}

	c := cron.New(cron.WithChain(
		safego.CronRecover(),
		cron.DelayIfStillRunning(cron.DefaultLogger),
	))

	runtime := newRuntimeManager()
	activeRuntime = runtime
	refreshRuntime := func() bool {
		hostname, _, _ := getKitsuCreds(db, conf)
		slog.Debug("Kitsu runtime credential availability",
			"hostname_present", strings.TrimSpace(hostname) != "",
			"bot_token_present", setup.StoredRuntimeKitsuToken(db) != "",
		)
		if token := setup.StoredRuntimeKitsuToken(db); token != "" {
			connection, connectionErr := setup.ResolveKitsuConnection(context.Background(), hostname, model.GetSetting(db, setup.KitsuAPIBaseURLSettingKey))
			if connectionErr != nil {
				setup.RecordKitsuRuntimeAuthMode(db, "bot_token_failed", "connection_unverified")
				return false
			}
			validation := setup.ValidateKitsuBotToken(db, strings.TrimSuffix(connection.ResolvedAPIBaseURL, "/api"), token, true)
			slog.Debug("Kitsu Bot token runtime validation",
				"classification", validation.Classification,
				"stage", validation.Stage,
				"authenticated", validation.Authenticated,
				"failure_endpoint", validation.Failure.Endpoint,
				"failure_status", validation.Failure.StatusCode,
				"failure_error_class", validation.Failure.ErrorClass,
			)
			if validation.Compatible() {
				setup.RecordKitsuRuntimeAuthMode(db, "bot_token", "")
				setup.RecordKitsuCommentsVerificationState(db, validation)
				return runtime.authenticateToken(connection, token)
			}
			setup.RecordKitsuRuntimeAuthMode(db, "bot_token_failed", validation.Classification)
			return false
		}
		setup.RecordKitsuRuntimeAuthMode(db, "bot_token_missing", "")
		return false
	}

	if len(conf.Discord.Productions) > 0 || len(conf.Discord.TaskTypeWebhooks) > 0 {
		slog.Warn("conf.toml routing (Productions/TaskTypeWebhooks) is deprecated — manage channel assignments via Admin UI (/bot/setup) instead")
	}

	// HTTP server: health checks, project setup APIs, and admin UI routes.
	mux := http.NewServeMux()
	mux.Handle("GET /favicon.ico", setup.FaviconHandler())
	mux.Handle("GET /kitsusync.svg", setup.KitsuSyncIconHandler())
	mux.HandleFunc("/health", healthHandler(runtime, func(ctx context.Context) error {
		return healthSQLDB.PingContext(ctx)
	}))
	mux.HandleFunc("/ready", readinessHandler(runtime))
	// Discord interaction callbacks (the handoff OK button). No admin
	// session: Discord's servers call this, and the Ed25519 signature on
	// each callback is the authentication.
	mux.HandleFunc("POST /interactions", handoffInteractionsHandler(db))
	mux.HandleFunc("POST /bot/interactions", handoffInteractionsHandler(db))

	onRuntimeConfigured := func() {
		slog.Debug("Kitsu reconnect attempted", "attempted", true)
		if !refreshRuntime() {
			slog.Warn("Kitsu reconnect result", "success", false)
			return
		}
		slog.Debug("Kitsu reconnect result", "success", true)
		safego.Go("kitsu reconnect poll", func() { runtime.runWhenReady(func() { runOnePollContext(pollCtx, conf, db) }) })
	}

	setupHandler := func(w http.ResponseWriter, r *http.Request) {
		if setup.ValidationOnlyModeEnabled() && r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "validation-only profile is read-only", http.StatusForbidden)
			return
		}
		kitsuHost, _, _ := getKitsuCreds(db, conf)
		botToken, fallbackGuildID, _ := getDiscordSettings(db, conf)
		setup.Handler(kitsuHost, fallbackGuildID, botToken, db, runtime.ready, onRuntimeConfigured)(w, r)
	}

	setupCredsFunc := func() (string, string, string, string) {
		h, _, _ := getKitsuCreds(db, conf)
		tok, gid, wh := getDiscordSettings(db, conf)
		return h, tok, gid, wh
	}

	loginHandler := setup.LoginRateLimit(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		setup.LoginHandlerWithTrustedAuthority(func() setup.KitsuLoginAuthority {
			result := setup.DiscoverKitsuHost(db)
			apiBaseURL := strings.TrimSpace(model.GetSetting(db, setup.KitsuAPIBaseURLSettingKey))
			if apiBaseURL == "" {
				apiBaseURL = strings.TrimSpace(os.Getenv("KITSU_API_BASE_URL"))
			}
			return setup.KitsuLoginAuthority{RuntimeHost: result.RuntimeHost, APIBaseURL: apiBaseURL, Source: result.Source}
		}, func() string {
			if display := strings.TrimSpace(model.GetSetting(db, setup.KitsuDisplayURLSettingKey)); display != "" {
				return display
			}
			return model.GetSetting(db, "kitsu.hostname")
		}, func(displayHost, runtimeHost, apiOverride string) {
			model.SetSetting(db, setup.KitsuDisplayURLSettingKey, displayHost)
			model.SetSetting(db, "kitsu.hostname", runtimeHost)
			if strings.TrimSpace(apiOverride) == "" {
				model.DeleteSetting(db, setup.KitsuAPIBaseURLSettingKey)
				os.Unsetenv("KITSU_API_BASE_URL")
			} else if normalized, err := setup.NormalizeKitsuURL(apiOverride, setup.APISourceExplicit); err == nil {
				model.SetSetting(db, setup.KitsuAPIBaseURLSettingKey, normalized.ResolvedAPIBaseURL)
				os.Setenv("KITSU_API_BASE_URL", normalized.ResolvedAPIBaseURL)
			}
		})(w, r)
	}))
	mux.Handle("/login", loginHandler)
	mux.Handle("/bot/login", loginHandler)
	mux.HandleFunc("/bot/", setup.BotRootHandler(runtime.ready))

	mux.HandleFunc("/logout", setup.LogoutHandler())
	mux.HandleFunc("/bot/logout", setup.LogoutHandler())

	setupReadOnlyRoute := setup.RequireSession(setup.ReadOnlyAuditRoute(runtime.ready, setupHandler))
	mux.HandleFunc("/setup", setupReadOnlyRoute)
	mux.HandleFunc("/bot/setup", setupReadOnlyRoute)

	// Setup diagnostic JSON API — registered under both root and /bot prefix.
	setupAPIRoutes := func(prefix string) {
		mux.HandleFunc(prefix+"/api/setup/status", setup.RequireSession(setup.SetupStatusHandler(
			db, conf.PollIntervalSeconds(), setupCredsFunc,
		)))
		mux.HandleFunc(prefix+"/api/setup/observability", setup.RequireSession(setup.TelemetrySnapshotHandler()))
		mux.HandleFunc(prefix+"/api/setup/projects", setup.RequireSession(setup.ReadOnlyAuditRoute(runtime.ready, setup.ProjectsHandler(db))))
		mux.HandleFunc(prefix+"/api/setup/test-kitsu", setup.RequireSession(setup.RejectValidationMutation(setup.TestKitsuHandler(db, onRuntimeConfigured))))
		mux.HandleFunc(prefix+"/api/setup/test-discord", setup.RequireSession(setup.RejectValidationMutation(setup.TestDiscordHandler(db))))
		// Test Notification is a synthetic Discord-only verification. It must remain
		// available while Kitsu runtime polling is disconnected; the handler still
		// verifies the selected project destination and uses the configured Discord
		// credentials, without changing normal routing or sending Kitsu data.
		mux.HandleFunc(prefix+"/api/setup/test-notification", setup.RequireSession(setup.RejectValidationMutation(setup.TestNotificationHandler(db, setupCredsFunc))))
		mux.HandleFunc(prefix+"/api/setup/mapping", setup.RequireSession(setup.RuntimeReadyRequired(runtime.ready, setup.MappingStateHandler(db))))
		mux.HandleFunc(prefix+"/api/setup/mapping/users", setup.RequireSession(setup.RuntimeReadyRequired(runtime.ready, setup.RejectValidationMutation(setup.SaveUserMappingHandler(db)))))
	}
	setupAPIRoutes("")
	setupAPIRoutes("/bot")

	registerAdminRoutes := func(prefix string) {
		adminAuth := func(h http.HandlerFunc) http.HandlerFunc {
			return setup.RequireSession(setup.ObservePublicURLMiddleware(db, h))
		}
		mux.HandleFunc(prefix+"/admin", adminAuth(setup.AdminIndexWithRuntime(db, runtime.ready)))
		mux.HandleFunc(prefix+"/admin/users", adminAuth(setup.ReadOnlyAuditRoute(runtime.ready, func(w http.ResponseWriter, r *http.Request) {
			h := getAdminKitsuHost(db, conf)
			setup.UsersHandler(db, h)(w, r)
		})))
		mux.HandleFunc(prefix+"/admin/drive", adminAuth(setup.DriveHandler(db)))
		// BotHandler persists shared runtime credentials and triggers reconnect.
		kitsuReconnect := func() { onRuntimeConfigured() }
		botHandler := setup.BotHandlerWithRuntime(db, kitsuReconnect, runtime.ready)
		botRouteHandler := adminAuth(setup.RejectValidationMutation(func(w http.ResponseWriter, r *http.Request) {
			slog.Debug("Admin bot route dispatched", "method", r.Method, "path", r.URL.Path)
			botHandler(w, r)
		}))
		mux.HandleFunc(prefix+"/admin/bot", botRouteHandler)
		mux.HandleFunc(prefix+"/admin/bot/statuses", botRouteHandler)
		mux.HandleFunc(prefix+"/admin/bot/wiring", botRouteHandler)
		mux.HandleFunc(prefix+"/admin/projects", adminAuth(setup.ReadOnlyAuditRoute(runtime.ready, func(w http.ResponseWriter, r *http.Request) {
			botToken, fallbackGuildID, _ := getDiscordSettings(db, conf)
			setup.AdminProjectsHandler(db, fallbackGuildID, botToken)(w, r)
		})))
		// Forum settings are local configuration: saving needs neither Kitsu nor the
		// runtime to be ready, so this page is not behind the runtime-ready gate.
		// A global validation-only profile still refuses writes.
		mux.HandleFunc(prefix+"/admin/forum", adminAuth(setup.RejectValidationMutation(func(w http.ResponseWriter, r *http.Request) {
			botToken, fallbackGuildID, _ := getDiscordSettings(db, conf)
			setup.ForumSettingsHandler(db, func() (string, string) { return botToken, fallbackGuildID })(w, r)
		})))
		// The handoff mapping is local per-Production configuration as well: it is
		// stored by KitsuSync and needs neither Kitsu nor Discord to save. An
		// unconfigured Production has no rows, so the handoff path stays inactive.
		mux.HandleFunc(prefix+"/admin/handoff", adminAuth(setup.RejectValidationMutation(setup.HandoffSettingsHandler(db))))
		// Manual refetch of a guild's channel list, bypassing the admin pages'
		// cache. A plain GET link (PRG): the operator explicitly asked to wait
		// for Discord's answer, so botDo's retries run synchronously here.
		mux.HandleFunc("GET "+prefix+"/admin/refresh-discord-channels", adminAuth(setup.RefreshDiscordChannelsHandler(func() string {
			botToken, _, _ := getDiscordSettings(db, conf)
			return botToken
		})))
		mux.HandleFunc(prefix+"/admin/audit", adminAuth(setup.AuditLogHandler(db)))
		mux.HandleFunc(prefix+"/admin/health", adminAuth(setup.HealthHandler(db, conf.PollInterval())))
	}
	registerAdminRoutes("")
	registerAdminRoutes("/bot")

	server := newApplicationHTTPServer(setup.SecurityHeaders(setup.RequestBodyLimit(setup.RequestTrace(setup.CSRFProtection(mux)))))
	go func() {
		slog.Info("HTTP server listening on :8090  (/health, /login, /setup, /admin/*)")
		if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			slog.Error("HTTP server failed", "err", err)
		}
	}()

	if refreshRuntime() {
		slog.Info("Kitsu runtime configured")
		if setup.ValidationOnlyModeEnabled() {
			if count, err := setup.SeedValidationOnlyProfile(db); err != nil {
				slog.Warn("validation-only profile import failed", "err", err)
			} else {
				slog.Info("validation-only profile imported", "productions", count)
			}
		}
		trackPoll(func() {
			runtime.runWhenReady(func() {
				runOnePollContext(pollCtx, conf, db)
				if conf.Log {
					slog.Info("Done initial poll", "duration", time.Since(start).String())
				}
			})
		})
	} else {
		slog.Warn("Kitsu runtime setup required; HTTP UI is available and notifications are paused")
	}

	c.AddFunc("@every 1h", func() {
		if !refreshRuntime() {
			slog.Warn("Kitsu token refresh failed; keeping the previous usable token when available")
		}
	})
	c.AddFunc("@every 20s", func() {
		hostname, _, _ := getKitsuCreds(db, conf)
		kitsuToken := setup.StoredRuntimeKitsuToken(db)
		apiOverride := model.GetSetting(db, setup.KitsuAPIBaseURLSettingKey)
		discordToken, _, _ := getDiscordSettings(db, conf)
		setup.ObserveRuntimeAPIMonitoring(hostname, apiOverride, kitsuToken, discordToken)
	})
	c.AddFunc("@every "+conf.PollInterval().String(), func() {
		if !runtime.ready() && !refreshRuntime() {
			return
		}
		runOnePollContext(pollCtx, conf, db)
	})
	c.AddFunc("@every 1h", func() { redactExpiredNotificationPayloads(conf, db, time.Now()) })
	c.AddFunc("@every 1h", func() {
		if deleted := model.PurgeOldForumOutbox(db, model.ForumOutboxRetentionDays); deleted > 0 {
			slog.Info("forum outbox purge", "deleted_rows", deleted)
		}
		if deleted := model.PurgeOldNotificationDecisions(db, model.NotificationDecisionRetentionDays); deleted > 0 {
			slog.Info("notification decision purge", "deleted_rows", deleted)
		}
	})
	c.AddFunc("0 3 * * *", func() {
		deleted := model.PurgeOldAuditLogs(db, 90)
		if deleted > 0 {
			slog.Info("audit log purge", "deleted_rows", deleted)
		}
	})
	redactExpiredNotificationPayloads(conf, db, time.Now())

	c.Start()

	sigCtx, stopSignals := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignals()
	<-sigCtx.Done()
	slog.Info("Shutdown signal received; stopping HTTP server, cron, and SQLite")

	// Abort in-flight Kitsu reads first: an un-cancelled request can otherwise
	// outlive the 10s grace periods and touch SQLite after it is closed.
	stopPolling()

	stopCtx := c.Stop()
	select {
	case <-stopCtx.Done():
		slog.Info("Cron stopped cleanly")
	case <-time.After(10 * time.Second):
		slog.Warn("Cron stop timed out")
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		slog.Warn("HTTP server shutdown had an error", "err", err)
	} else {
		slog.Info("HTTP server shutdown complete")
	}

	pollWork.Wait()

	if err := healthSQLDB.Close(); err != nil {
		slog.Warn("SQLite health-check close failed", "err", err)
	}
	if err := sqlDB.Close(); err != nil {
		slog.Warn("SQLite close failed", "err", err)
	} else {
		slog.Info("SQLite connection closed cleanly")
	}
}
