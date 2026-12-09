package forum

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"gorm.io/gorm"

	"app/src/api/kitsu"
	"app/src/model"
)

// HandoffWatcher is the status-transition handoff (redesign core v2,
// 2026-11-23). It replaces the publish-comment detector: a handoff fires when
// a source task ENTERS a done-nature status, and the wired downstream tasks
// on the same entity are told "揃った、進めていい". It runs after the planner
// wrote this poll's transitions and reads exactly those rows, so a handoff
// can never fire twice for the same entry and never fires for state that
// predates the poll (the cutover baseline stays silent).
type HandoffWatcher struct {
	DB       *gorm.DB
	Policies map[string]model.StudioStatusPolicy
	Now      time.Time
}

// HandoffWatchResult counts one watcher pass.
type HandoffWatchResult struct {
	Fired            int  // episode events recorded
	Suppressed       int  // firings the rules held back (see the decision log)
	LastTransitionID uint // highest transition ID seen when the pass succeeded
}

// WatchHandoffs processes the transitions with ID > sinceTransitionID (the
// watermark from before this poll's planning).
func (w HandoffWatcher) WatchHandoffs(payloads []kitsu.MessagePayload, sinceTransitionID uint) (HandoffWatchResult, error) {
	var result HandoffWatchResult
	if w.DB == nil {
		return result, nil
	}
	if w.Now.IsZero() {
		w.Now = time.Now().UTC()
	}
	if w.Policies == nil {
		policies, err := model.LoadStudioStatusPolicies(w.DB)
		if err != nil {
			return result, err
		}
		w.Policies = policies
	}
	result.LastTransitionID = sinceTransitionID
	var transitions []model.ForumTransition
	if err := w.DB.Where("id > ?", sinceTransitionID).Order("id asc").Find(&transitions).Error; err != nil {
		return result, err
	}
	if len(transitions) == 0 {
		return result, nil
	}
	byTask := map[string]kitsu.MessagePayload{}
	byEntity := map[string][]kitsu.MessagePayload{}
	for _, payload := range payloads {
		if payload.Task.Task.ID == "" {
			continue
		}
		byTask[payload.Task.Task.ID] = payload
		entityID := strings.TrimSpace(payload.Entity.Entity.ID)
		if entityID != "" {
			byEntity[entityID] = append(byEntity[entityID], payload)
		}
	}
	planners := map[string]*Planner{}
	plannerFor := func(productionID string) (*Planner, error) {
		if cached, ok := planners[productionID]; ok {
			return cached, nil
		}
		settings, found, err := model.LoadProductionForumSettings(w.DB, productionID)
		if err != nil {
			return nil, err
		}
		if !found || len(model.ForumSettingsProblems(settings)) > 0 {
			planners[productionID] = nil
			return nil, nil
		}
		pl := Planner{DB: w.DB, Production: productionID, Settings: settings, Policies: w.Policies, Now: w.Now}
		planners[productionID] = &pl
		return &pl, nil
	}
	var firstErr error
	for _, transition := range transitions {
		source, ok := byTask[transition.TaskID]
		if !ok {
			if firstErr == nil {
				result.LastTransitionID = transition.ID
			}
			continue
		}
		productionID := source.Project.Project.ID
		planner, err := plannerFor(productionID)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if planner == nil {
			if firstErr == nil {
				result.LastTransitionID = transition.ID
			}
			continue
		}
		if planner.NatureForStatus(transition.ToStatusID) != model.StatusNatureDone {
			if firstErr == nil {
				result.LastTransitionID = transition.ID
			}
			continue
		}
		if transition.FromStatusID != "" && planner.NatureForStatus(transition.FromStatusID) == model.StatusNatureDone {
			// Movement inside the done nature (Approved -> Done) is the same
			// episode: no second voice.
			if firstErr == nil {
				result.LastTransitionID = transition.ID
			}
			continue
		}
		fired, suppressed, err := w.fireEpisode(source, transition, planner, byEntity[strings.TrimSpace(source.Entity.Entity.ID)])
		result.Fired += fired
		result.Suppressed += suppressed
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if firstErr == nil {
			result.LastTransitionID = transition.ID
		}
	}
	return result, firstErr
}

// fireEpisode records the handoff events of one done-nature entry and writes
// the decision rows for every outcome (fired, digest, suppressed).
func (w HandoffWatcher) fireEpisode(source kitsu.MessagePayload, transition model.ForumTransition, planner *Planner, entityPayloads []kitsu.MessagePayload) (fired, suppressed int, err error) {
	productionID := source.Project.Project.ID
	sourceTaskID := source.Task.Task.ID
	sourceTypeID := source.TaskType.TaskType.ID
	sourceTypeName := source.TaskType.TaskType.Name
	episodeKey := fmt.Sprintf("t%d", transition.ID)

	notifyIDs, origin, found, err := model.EffectiveTaskRoute(w.DB, productionID, sourceTypeID)
	if err != nil {
		slog.Warn("handoff watcher: route lookup failed", "error_class", "handoff_route_lookup_failed", "task_id", sourceTaskID, "err", err)
		return 0, 0, err
	}
	base := model.NotificationDecision{
		ProductionID: productionID,
		TaskID:       sourceTaskID,
		TaskTypeName: sourceTypeName,
		EntityName:   source.Entity.Entity.Name,
		SignalKind:   "handoff",
		RefID:        episodeKey,
	}
	if !found || len(notifyIDs) == 0 {
		reason := "no_route"
		if found {
			reason = "route_none"
		}
		decision := base
		decision.RuleID = "handoff.no_route"
		decision.Outcome = model.DecisionOutcomeSuppressed
		decision.SuppressReason = reason
		decision.Facts = model.DecisionFactsJSON(map[string]interface{}{"origin": origin})
		_ = model.RecordNotificationDecision(w.DB, decision)
		return 0, 1, nil
	}

	var receivers []kitsu.MessagePayload
	for _, candidate := range entityPayloads {
		if candidate.Task.Task.ID == sourceTaskID {
			continue
		}
		if containsID(notifyIDs, candidate.TaskType.TaskType.ID) {
			receivers = append(receivers, candidate)
		}
	}
	if len(receivers) == 0 {
		decision := base
		decision.RuleID = "handoff.no_receiving_task"
		decision.Outcome = model.DecisionOutcomeSuppressed
		decision.SuppressReason = "no_receiving_task"
		decision.Facts = model.DecisionFactsJSON(map[string]interface{}{"origin": origin, "notify_task_type_ids": notifyIDs})
		_ = model.RecordNotificationDecision(w.DB, decision)
		return 0, 1, nil
	}

	// The episode number counts this firing: a refire after a retake is the
	// second (or later) time the same source completed. The label itself is
	// recomputed at dispatch time (the event row does not store it).
	episodeNo := 1
	if count, err := model.CountHandoffEpisodes(w.DB, sourceTaskID); err == nil {
		episodeNo = count + 1
	}

	// The no-assignee handling comes from the Production's handoff config;
	// an unconfigured Production does not notify when nobody is assigned.
	noAssignee := model.HandoffFallbackDisabled
	fallbackUserID := ""
	if handoffSettings, found, err := model.LoadProductionHandoffSettings(w.DB, productionID); err == nil && found {
		noAssignee = handoffSettings.Config.NoAssignee
		fallbackUserID = handoffSettings.Config.FallbackUserID
		if noAssignee == "" {
			noAssignee = model.HandoffFallbackDisabled
		}
	}
	sourceAssignees := assigneeIDs(source)
	var firstRecordErr error
	for _, receiver := range receivers {
		receiverTaskID := receiver.Task.Task.ID
		// A receiver that already finished does not need the word (fix C-4).
		if planner.NatureForStatus(receiver.TaskStatus.TaskStatus.ID) == model.StatusNatureDone {
			decision := base
			decision.RuleID = "handoff.status_route"
			decision.Outcome = model.DecisionOutcomeSuppressed
			decision.SuppressReason = "receiver_closed"
			decision.Facts = model.DecisionFactsJSON(map[string]interface{}{"origin": origin, "receiver_task_id": receiverTaskID})
			_ = model.RecordNotificationDecision(w.DB, decision)
			suppressed++
			continue
		}
		event := model.HandoffEvent{
			EpisodeKey:         episodeKey,
			ProductionID:       productionID,
			SourceTaskID:       sourceTaskID,
			SourceTaskTypeID:   sourceTypeID,
			SourceTaskTypeName: sourceTypeName,
			SourceAuthorID:     source.LatestComment.Author.Person.ID,
			SourceAuthorName:   source.LatestComment.Author.Person.FullName,
			EntityID:           source.Entity.Entity.ID,
			EntityKind:         EntityKindFor(source.EntityType.EntityType.Name),
			EntityName:         source.Entity.Entity.Name,
			NotifyTaskID:       receiverTaskID,
			NotifyTaskTypeID:   receiver.TaskType.TaskType.ID,
			NotifyTaskTypeName: receiver.TaskType.TaskType.Name,
		}
		rawIDs := assigneeIDs(receiver)
		ids := filterOutSourceAssignees(rawIDs, sourceAssignees)
		fullOverlap := len(rawIDs) > 0 && len(ids) == 0
		if fullOverlap {
			event.FallbackUsed = model.HandoffFallbackNone
			event.State = model.HandoffEventSuppressed
		} else {
			if !anyAssigneeLinkedForIDs(w.DB, productionID, receiver, ids) {
				// Assignees with no Discord link cannot be pinged, so the event
				// is handled like a task with nobody assigned.
				ids = nil
			}
			switch {
			case len(ids) > 0:
				event.FallbackUsed = model.HandoffFallbackNone
			default:
				event.FallbackUsed = noAssignee
				switch noAssignee {
				case model.HandoffFallbackUsers:
					rawFallback := model.SplitHandoffPersonIDs(fallbackUserID)
					ids = filterOutSourceAssignees(rawFallback, sourceAssignees)
					if len(rawFallback) > 0 && len(ids) == 0 {
						event.FallbackUsed = model.HandoffFallbackNone
						event.State = model.HandoffEventSuppressed
					}
				case model.HandoffFallbackDisabled:
					event.State = model.HandoffEventNoTarget
				}
			}
		}
		event.NotifyPersonIDs = model.JoinHandoffNotifyIDs(ids)
		existing, recErr := model.RecordHandoffEventForEpisode(w.DB, event)
		if recErr != nil {
			slog.Warn("handoff watcher: event record failed", "error_class", "handoff_event_record_failed", "task_id", sourceTaskID, "err", recErr)
			if firstRecordErr == nil {
				firstRecordErr = recErr
			}
			continue
		}
		if existing {
			continue
		}
		if event.State == model.HandoffEventSuppressed {
			suppressed++
		} else {
			fired++
		}
		decision := base
		decision.RuleID = "handoff.status_route"
		decision.Recipients = model.DecisionRecipientsJSON(ids)
		decision.Facts = model.DecisionFactsJSON(map[string]interface{}{
			"origin":           origin,
			"receiver_task_id": receiverTaskID,
			"episode":          episodeNo,
			"fallback_used":    event.FallbackUsed,
		})
		switch {
		case event.State == model.HandoffEventSuppressed:
			decision.Outcome = model.DecisionOutcomeSuppressed
			decision.SuppressReason = "assignee_overlap"
		case event.State == model.HandoffEventNoTarget:
			decision.Outcome = model.DecisionOutcomeSuppressed
			decision.SuppressReason = "no_recipient"
		case event.FallbackUsed != "" && event.FallbackUsed != model.HandoffFallbackNone:
			decision.RuleID = "handoff.fallback_digest"
			decision.Outcome = model.DecisionOutcomeDigest
		default:
			decision.Outcome = model.DecisionOutcomeQueued
		}
		_ = model.RecordNotificationDecision(w.DB, decision)
		// Fix C-8: shared persons are now filtered from the handoff notify
		// list at creation, so this DONE-mention drop normally only matters
		// for fallback-filled lists; DONE behavior itself is unchanged.
		w.dropDoneMentionForSharedPerson(source, ids)
	}
	return fired, suppressed, firstRecordErr
}

// filterOutSourceAssignees removes any person ID that also owns the source task.
func filterOutSourceAssignees(candidates, sourceAssignees []string) []string {
	var out []string
	for _, id := range candidates {
		if !containsID(sourceAssignees, id) {
			out = append(out, id)
		}
	}
	return out
}

// anyAssigneeLinkedForIDs reports whether at least one remaining recipient ID
// of the receiving task resolves to a Discord user. It uses the same user-map
// lookup that the forum recipients use for assignee mentions.
func anyAssigneeLinkedForIDs(db *gorm.DB, productionID string, receiver kitsu.MessagePayload, ids []string) bool {
	for _, person := range receiver.Assignees {
		if person.IsBot || strings.TrimSpace(person.ID) == "" {
			continue
		}
		if !containsID(ids, person.ID) {
			continue
		}
		if model.GetUserMapForProjectWithIdentity(db, productionID, person.ID, person.FullName, person.Email) != "" {
			return true
		}
	}
	return false
}

// dropDoneMentionForSharedPerson rewrites the source task's still-pending
// DONE signal so it no longer pings a person the handoff signal names.
func (w HandoffWatcher) dropDoneMentionForSharedPerson(source kitsu.MessagePayload, receiverRecipients []string) {
	if len(receiverRecipients) == 0 {
		return
	}
	sourceAssignees := assigneeIDs(source)
	shared := false
	for _, id := range receiverRecipients {
		if containsID(sourceAssignees, id) {
			shared = true
			break
		}
	}
	if !shared {
		return
	}
	var row model.ForumOutbox
	err := w.DB.Where("task_id = ? AND coalesce_key = ? AND state = ?", source.Task.Task.ID, model.ForumStatusCoalesceKey(source.Task.Task.ID), model.ForumOutboxPending).
		Order("id desc").First(&row).Error
	if err != nil {
		return
	}
	var payload model.ForumPostMessagePayload
	if err := json.Unmarshal([]byte(row.Payload), &payload); err != nil {
		return
	}
	if payload.Intent != model.ForumIntentStatusDone || payload.SuppressMentions {
		return
	}
	payload.SuppressMentions = true
	encoded, err := json.Marshal(payload)
	if err != nil {
		return
	}
	_ = w.DB.Model(&model.ForumOutbox{}).Where("id = ?", row.ID).Update("payload", string(encoded)).Error
}
