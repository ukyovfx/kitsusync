package forum

import (
	"encoding/json"
	"errors"
	"log/slog"
	"sort"
	"strings"
	"time"

	"gorm.io/gorm"

	"app/src/api/kitsu"
	"app/src/model"
)

// Poller feeds one Kitsu poll into the forum ledger for every Production that
// is in forum mode. Lane-mode Productions are left to the existing pipeline.

// UnroutedTaskType is a Task Type that has real tasks in a status that would
// have notified (wfa/retake/done) but no forum route, so this poll drops them
// without a word. The poll reports it so the caller can tell the owner once.
type UnroutedTaskType struct {
	ProductionID   string
	ProductionName string
	TaskTypeID     string
	TaskTypeName   string
}

// PollResult summarises one forum poll.
type PollResult struct {
	Productions int
	Baselined   int
	Created     int
	Synced      int
	Signalled   int
	Skipped     int
	// Failed counts the tasks whose planning returned an error. Such a task is
	// logged and skipped; the rest of the poll still runs.
	Failed int
	// UnroutedTaskTypes lists the Task Types that had a notification-worthy
	// task but no route, sorted by Production and Task Type ID.
	UnroutedTaskTypes []UnroutedTaskType
}

// Poller holds the poll dependencies.
type Poller struct {
	DB  *gorm.DB
	Now func() time.Time
	// RenderCard renders the first message for a task.
	RenderCard func(kitsu.MessagePayload) (json.RawMessage, error)
	// Policies is the studio status classification; nil loads it from the DB
	// on first use.
	Policies map[string]model.StudioStatusPolicy
	// FetchedProductions, when non-nil, lists the Kitsu production IDs whose
	// fetch succeeded in this poll cycle (including productions that returned
	// zero tasks). Only productions in this set advance their last-poll
	// timestamp; failed productions keep their previous timestamp so nothing is
	// mistakenly treated as vanished.
	FetchedProductions map[string]struct{}
}

// policies returns the studio status policies, loading them once. A load error
// leaves every status unclassified for this poll, so it is logged instead of
// slipping past as a silent "no policies": without the log the only symptom is
// status changes that never signal.
func (p *Poller) policies() map[string]model.StudioStatusPolicy {
	if p.Policies != nil {
		return p.Policies
	}
	loaded, err := model.LoadStudioStatusPolicies(p.DB)
	if err != nil {
		slog.Warn("forum: could not load studio status policies; status changes stay unclassified",
			"error_class", "forum_status_policies_load_failed", "err", err)
		return nil
	}
	p.Policies = loaded
	return p.Policies
}

// PollProjects processes the payloads of every forum-mode Production.
func (p Poller) PollProjects(payloads []kitsu.MessagePayload) (PollResult, error) {
	result := PollResult{}
	if p.DB == nil {
		return result, nil
	}
	now := time.Now().UTC()
	if p.Now != nil {
		now = p.Now().UTC()
	}
	byProduction := map[string][]kitsu.MessagePayload{}
	for _, payload := range payloads {
		if payload.Project.ID == "" || payload.Task.ID == "" {
			continue
		}
		byProduction[payload.Project.ID] = append(byProduction[payload.Project.ID], payload)
	}
	for productionID := range p.FetchedProductions {
		if _, exists := byProduction[productionID]; !exists {
			byProduction[productionID] = nil
		}
	}
	updateBatch := &TaskUpdateBatch{}
	var polledProductions []string
	for productionID, items := range byProduction {
		settings, ok, err := model.LoadProductionForumSettings(p.DB, productionID)
		if err != nil {
			return result, err
		}
		if !ok {
			continue
		}
		if problems := model.ForumSettingsProblems(settings); len(problems) > 0 {
			// Incomplete draft settings (e.g. leftovers from old Mode=lane data) must
			// not be acted on; the old poller skipped them.
			continue
		}
		polledProductions = append(polledProductions, productionID)
		routed := make(map[string]struct{}, len(settings.Routes))
		result.Productions++
		planner := Planner{DB: p.DB, Production: productionID, Settings: settings, Policies: p.policies(), Now: now, UpdateBatch: updateBatch}
		// Group by task type so a new task type is baselined in one transaction.
		// Only routed Task Types are considered: an unrouted type's tasks do not
		// change here, so baselining them would go stale and replay old work as
		// fresh notifications once the type is routed later.
		byType := map[string][]kitsu.MessagePayload{}
		for _, route := range settings.Routes {
			routed[route.TaskTypeID] = struct{}{}
			byType[route.TaskTypeID] = nil
		}
		reportedUnrouted := map[string]struct{}{}
		for _, item := range items {
			if _, ok := routed[item.TaskType.ID]; !ok {
				// The unrouted Task Type's tasks are dropped here. A task that
				// sits in a status the planner would have notified is the proof
				// that the type is in use, so report the type once per poll
				// instead of leaving the silence unexplained.
				if IsTriggerRole(planner.RoleForStatus(item.TaskStatus.TaskStatus.ID)) {
					if _, reported := reportedUnrouted[item.TaskType.TaskType.ID]; !reported {
						reportedUnrouted[item.TaskType.TaskType.ID] = struct{}{}
						result.UnroutedTaskTypes = append(result.UnroutedTaskTypes, UnroutedTaskType{
							ProductionID:   productionID,
							ProductionName: item.Project.Project.Name,
							TaskTypeID:     item.TaskType.TaskType.ID,
							TaskTypeName:   item.TaskType.TaskType.Name,
						})
					}
				}
				continue
			}
			byType[item.TaskType.ID] = append(byType[item.TaskType.ID], item)
		}
		for taskTypeID, group := range byType {
			seeded, err := model.ForumBaselineExists(p.DB, productionID, taskTypeID)
			if err != nil {
				return result, err
			}
			if !seeded {
				inputs := make([]TaskInput, 0, len(group))
				for _, item := range group {
					inputs = append(inputs, taskInputFromPayload(item))
				}
				if err := planner.PlanBaseline(taskTypeID, inputs); err != nil {
					return result, err
				}
				result.Baselined++
				continue
			}
			for _, item := range group {
				input := taskInputFromPayload(item)
				input.StatusRole = planner.RoleForStatus(input.StatusID)
				card := func() (json.RawMessage, error) {
					if p.RenderCard == nil {
						return nil, errors.New("no card renderer configured")
					}
					return p.RenderCard(item)
				}
				plan, err := planner.PlanTask(input, card)
				if err != nil {
					// One task's failure must not stop the poll: returning
					// here would skip the task row flush and the whole outbox
					// drain, so every other task of every Production goes
					// unnotified for as long as the bad task keeps failing.
					result.Failed++
					slog.Error("forum: task planning failed; the rest of the poll continues",
						"error_class", "forum_plan_task_failed",
						"production_id", productionID,
						"task_id", input.TaskID,
						"task_type_id", taskTypeID,
						"err", err)
					continue
				}
				switch {
				case plan.Skipped:
					result.Skipped++
				case plan.Baselined:
					result.Baselined++
				default:
					if plan.Created {
						result.Created++
					}
					if plan.Synced {
						result.Synced++
					}
					if plan.Signalled != "" {
						result.Signalled++
					}
				}
			}
		}
	}
	sort.Slice(result.UnroutedTaskTypes, func(i, j int) bool {
		left, right := result.UnroutedTaskTypes[i], result.UnroutedTaskTypes[j]
		if left.ProductionID != right.ProductionID {
			return left.ProductionID < right.ProductionID
		}
		return left.TaskTypeID < right.TaskTypeID
	})
	if err := updateBatch.Flush(p.DB); err != nil {
		return result, err
	}
	for _, productionID := range polledProductions {
		if p.FetchedProductions != nil {
			if _, ok := p.FetchedProductions[productionID]; !ok {
				continue
			}
		}
		if err := model.SaveForumProductionLastPollAt(p.DB, productionID, now); err != nil {
			return result, err
		}
	}
	return result, nil
}

// taskInputFromPayload maps a Kitsu payload to a planner input.
func taskInputFromPayload(payload kitsu.MessagePayload) TaskInput {
	assignees := make([]string, 0, len(payload.Assignees))
	for _, person := range payload.Assignees {
		if person.IsBot {
			continue
		}
		assignees = append(assignees, person.ID)
	}
	entityKind := EntityKindFor(payload.EntityType.EntityType.Name)
	// Shots use the sequence name, assets use the asset type name (Q-02).
	middle := payload.Parent.Entity.Name
	if entityKind == model.ForumEntityKindAsset {
		middle = payload.EntityType.EntityType.Name
	}
	title := TaskTitle(payload.TaskType.TaskType.Name, middle, payload.Entity.Entity.Name)
	return TaskInput{
		TaskID:       payload.Task.Task.ID,
		ProjectID:    payload.Project.Project.ID,
		TaskTypeID:   payload.TaskType.TaskType.ID,
		EntityID:     payload.Entity.Entity.ID,
		EntityKind:   entityKind,
		EntityName:   payload.Entity.Entity.Name,
		ParentName:   payload.Parent.Entity.Name,
		EntityType:   payload.EntityType.EntityType.Name,
		Title:        title,
		TaskTypeName: payload.TaskType.TaskType.Name,
		StatusName:   payload.TaskStatus.TaskStatus.Name,
		StatusID:     payload.TaskStatus.TaskStatus.ID,
		Assignees:    assignees,
		CommentDate:  payload.Task.Task.LastCommentDate,
		KitsuUpdated: payload.Task.Task.UpdatedAt,
		Comment: CommentInput{
			ID:          payload.LatestComment.Comment.ID,
			Text:        payload.LatestComment.Comment.Text,
			CreatedAt:   payload.LatestComment.Comment.CreatedAt,
			AuthorID:    payload.LatestComment.Author.Person.ID,
			AuthorName:  payload.LatestComment.Author.Person.FullName,
			Mentions:    commentMentionIDs(payload),
			Unavailable: payload.CommentsUnavailable,
		},
	}
}

// commentMentionIDs returns the Kitsu person IDs named in the newest comment.
// Kitsu exposes the mentions on the comment itself.
func commentMentionIDs(payload kitsu.MessagePayload) []string {
	return model.NormalizeForumAssigneeIDs(payload.LatestComment.Comment.Mentions)
}

// TaskURLFor builds the Kitsu task link for a ledger row.
func TaskURLFor(db *gorm.DB, publicURL func() string, taskID string) string {
	task, err := model.FindForumTaskWithError(db, taskID)
	if err != nil {
		return ""
	}
	kind := task.EntityKind
	if kind != model.ForumEntityKindShot {
		kind = model.ForumEntityKindAsset
	}
	base := ""
	if publicURL != nil {
		base = strings.TrimRight(publicURL(), "/")
	}
	if base == "" {
		return ""
	}
	return base + "/productions/" + task.ProjectID + "/" + kind + "s/tasks/" + task.TaskID
}

// HandoffDispatch is one immediate handoff signal to place: the recorded
// event, the recipient Kitsu person IDs to pin as mentions (empty = the
// receiving task's current assignees), and the pre-built reply-button rows.
type HandoffDispatch struct {
	Event      model.HandoffEvent
	Mentions   []string
	Components json.RawMessage
}

// DispatchHandoffs places the immediate handoff signals of one poll into the
// forum outbox and returns the IDs of the events that were queued. Events
// whose Production is not in forum mode, whose receiving task type is not
// routed, or whose receiving task is not in the ledger yet are skipped, so
// the caller can leave them pending for a later poll or the morning digest.
func (p Poller) DispatchHandoffs(payloads []kitsu.MessagePayload, items []HandoffDispatch) (map[uint]bool, error) {
	queued := map[uint]bool{}
	if p.DB == nil || len(items) == 0 {
		return queued, nil
	}
	now := time.Now().UTC()
	if p.Now != nil {
		now = p.Now()
	}
	byTask := map[string]kitsu.MessagePayload{}
	for _, payload := range payloads {
		if payload.Task.ID != "" {
			byTask[payload.Task.ID] = payload
		}
	}
	planners := map[string]*Planner{}
	for _, item := range items {
		payload, ok := byTask[item.Event.NotifyTaskID]
		if !ok {
			continue
		}
		planner, cached := planners[item.Event.ProductionID]
		if !cached {
			settings, found, err := model.LoadProductionForumSettings(p.DB, item.Event.ProductionID)
			if err != nil {
				return queued, err
			}
			if !found || len(model.ForumSettingsProblems(settings)) > 0 {
				planners[item.Event.ProductionID] = nil
				continue
			}
			pl := Planner{DB: p.DB, Production: item.Event.ProductionID, Settings: settings, Policies: p.policies(), Now: now}
			planners[item.Event.ProductionID] = &pl
			planner = &pl
		}
		if planner == nil {
			continue
		}
		input := taskInputFromPayload(payload)
		input.StatusRole = planner.RoleForStatus(input.StatusID)
		card := func() (json.RawMessage, error) {
			if p.RenderCard == nil {
				return nil, errors.New("no card renderer configured")
			}
			return p.RenderCard(payload)
		}
		done, err := planner.PlanHandoff(input, card, item.Event, item.Mentions, item.Components)
		if err != nil {
			return queued, err
		}
		if done {
			queued[item.Event.ID] = true
		}
	}
	return queued, nil
}
