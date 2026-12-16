package model

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Forum ledger tables (stage D). Additive only: the lane pipeline keeps using
// Task/NotificationDeliveryEvent untouched until stage F.

const (
	ForumEntityKindShot  = "shot"
	ForumEntityKindAsset = "asset"

	ForumOutboxPending   = "pending"
	ForumOutboxSending   = "sending"
	ForumOutboxDone      = "done"
	ForumOutboxFailed    = "failed"
	ForumOutboxCancelled = "cancelled"

	ForumOutboxCreateThread = "create_thread"
	ForumOutboxSyncThread   = "sync_thread"
	ForumOutboxPostMessage  = "post_message"
	// ForumOutboxWarnMessage is the retired flap-warning kind: rows are no
	// longer queued, and queued rows are finished without posting.
	ForumOutboxWarnMessage = "warn_message"

	// ForumArchiveDoneMinutes / ForumArchiveOtherMinutes follow the design
	// tuning values; they are not user-configurable yet.
	ForumArchiveDoneMinutes  = 4320
	ForumArchiveOtherMinutes = 10080

	// ForumMentionWindow is the mention aggregation window. 30s keeps the
	// aggregation behaviour but removes the 3-minute "no notification arrived"
	// delay operators reported. Flap detection has its own window below.
	ForumMentionWindow = 30 * time.Second

	// ForumMaxAttempts bounds transient retries before a row is failed.
	ForumMaxAttempts = 20

	forumTitleMaxRunes = 100

	// SettingForumProductionLastPollPrefix is the settings key prefix storing
	// the UTC RFC3339Nano timestamp of each production's latest successful forum
	// poll. Rows whose LastSeenAt is older than this timestamp were not seen in
	// that fetch and are treated as vanished for digest purposes.
	SettingForumProductionLastPollPrefix = "forum_production_last_poll_at:"
)

// ErrForumOutboxDuplicate reports that a dedupe_key already exists.
var ErrForumOutboxDuplicate = errors.New("forum outbox row already exists")

// ForumBaseline records that a (project, task type) pair has been seeded.
type ForumBaseline struct {
	ProjectID   string `gorm:"primaryKey;size:64"`
	TaskTypeID  string `gorm:"primaryKey;size:64"`
	CompletedAt time.Time
	TaskCount   int
}

func (ForumBaseline) TableName() string { return "forum_baselines" }

// ForumTask is the per-task ledger row.
type ForumTask struct {
	TaskID         string `gorm:"primaryKey;size:64"`
	ProjectID      string `gorm:"index:idx_forum_task_project_type,priority:1;size:64;not null"`
	TaskTypeID     string `gorm:"index:idx_forum_task_project_type,priority:2;size:64;not null"`
	EntityID       string `gorm:"size:64"`
	EntityKind     string `gorm:"size:16"`
	Title          string `gorm:"size:255"`
	StatusID       string `gorm:"size:64"`
	StatusSince    time.Time
	AssigneeIDs    string `gorm:"type:text"`
	LastCommentAt  string `gorm:"size:64"`
	KitsuUpdatedAt string `gorm:"size:64"`
	ForumID        string `gorm:"size:64"`
	// NULL (not "") while no thread exists: the unique index must ignore
	// every not-yet-posted task.
	ThreadID         *string `gorm:"size:64;uniqueIndex:idx_forum_task_thread"`
	ThreadGeneration int     `gorm:"not null;default:0"`
	FirstSeenAt      time.Time
	LastSeenAt       time.Time
}

func (ForumTask) TableName() string { return "forum_tasks" }

// ForumTransition is the status history used by stage E flap detection.
type ForumTransition struct {
	ID           uint      `gorm:"primaryKey"`
	TaskID       string    `gorm:"index:idx_forum_transition_task,priority:1;size:64;not null"`
	At           time.Time `gorm:"index:idx_forum_transition_task,priority:2"`
	FromStatusID string    `gorm:"size:64"`
	ToStatusID   string    `gorm:"size:64"`
}

func (ForumTransition) TableName() string { return "forum_task_transitions" }

// ForumOutbox is the durable send queue.
type ForumOutbox struct {
	ID          uint   `gorm:"primaryKey;autoIncrement;index:idx_forum_outbox_claim,priority:3;index:idx_forum_outbox_task_claim,priority:3"`
	TaskID      string `gorm:"index:idx_forum_outbox_task_claim,priority:1;size:64"`
	Kind        string `gorm:"size:32;not null"`
	DedupeKey   string `gorm:"size:191;uniqueIndex;not null"`
	CoalesceKey string `gorm:"size:191"`
	Payload     string `gorm:"type:text"`
	State       string `gorm:"size:16;not null;index:idx_forum_outbox_claim,priority:1;index:idx_forum_outbox_task_claim,priority:2"`
	NotBefore   time.Time
	Attempts    int
	// NextAttemptAt is what the claim query filters on, so the claim index
	// leads with (state, next_attempt_at, id).
	NextAttemptAt  time.Time `gorm:"index:idx_forum_outbox_claim,priority:2"`
	ClaimedAt      *time.Time
	Rendered       string `gorm:"type:text"`
	Result         string `gorm:"type:text"`
	LastErrorClass string `gorm:"size:64"`
	Note           string `gorm:"size:191"`
	CreatedAt      time.Time
	FinishedAt     *time.Time
}

func (ForumOutbox) TableName() string { return "forum_outbox" }

// ForumOutboxRetentionDays keeps finished outbox ledger rows for this long
// before the hourly purge removes them (mirrors DeliveryPayloadRetentionDays).
const ForumOutboxRetentionDays = 30

// PurgeOldForumOutbox deletes terminal-state outbox rows whose finished_at is
// older than the retention window. Pending/sending rows are never touched.
func PurgeOldForumOutbox(db *gorm.DB, retentionDays int) int {
	if db == nil || retentionDays <= 0 {
		return 0
	}
	cutoff := time.Now().AddDate(0, 0, -retentionDays)
	result := db.Where("state IN ? AND finished_at < ?", []string{ForumOutboxDone, ForumOutboxFailed, ForumOutboxCancelled}, cutoff).Delete(&ForumOutbox{})
	if result.Error != nil {
		return 0
	}
	return int(result.RowsAffected)
}

// ForumCreateThreadPayload is the payload of a create_thread row.
type ForumCreateThreadPayload struct {
	ForumID        string `json:"forum_id"`
	Name           string `json:"name"`
	Role           string `json:"role"`
	ArchiveMinutes int    `json:"archive_minutes"`
	// Card is the rendered first message; stage D stores it as JSON so the
	// executor can send it without re-reading Kitsu. It is omitted once the
	// thread exists, because the executor only needs the title to recover.
	Card json.RawMessage `json:"card,omitempty"`
	// MentionUsers and MentionRoles are the Discord IDs the posted first
	// message actually named. The executor records them after a successful
	// send so the status signal of the same transition does not ping the same
	// people again 30s later. Rows queued before this change carry neither.
	MentionUsers []string `json:"mention_users,omitempty"`
	MentionRoles []string `json:"mention_roles,omitempty"`
}

// RecordForumThreadCreationMentions stores the IDs the first message of a new
// thread named, so the queued status signal of the same transition can tell
// that its ping already happened.
func RecordForumThreadCreationMentions(db *gorm.DB, id uint, users, roles []string) error {
	var row ForumOutbox
	if err := db.Where("id = ?", id).First(&row).Error; err != nil {
		return err
	}
	var payload ForumCreateThreadPayload
	if err := json.Unmarshal([]byte(row.Payload), &payload); err != nil {
		return err
	}
	payload.MentionUsers = users
	payload.MentionRoles = roles
	encoded, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	return db.Model(&ForumOutbox{}).Where("id = ?", id).Update("payload", string(encoded)).Error
}

// ForumPostMessagePayload is the payload of a post_message row. The quote is
// resolved when the row is queued so the executor never needs to read Kitsu.
type ForumPostMessagePayload struct {
	Intent         string    `json:"intent"`
	WindowOpenedAt time.Time `json:"window_opened_at"`
	BaseStatusID   string    `json:"base_status_id,omitempty"`
	BaseAssignees  []string  `json:"base_assignees,omitempty"`
	Quote          string    `json:"quote,omitempty"`
	// Mentions are the Kitsu person IDs named in a comment.
	Mentions []string `json:"mentions,omitempty"`
	// SuppressMentions posts the signal without pinging anyone: the status
	// changer is the only person the signal would name (interference fix
	// C-9), or the same person is already named by a paired handoff signal
	// (fix C-8). The executor skips recipient resolution for such rows.
	SuppressMentions bool `json:"suppress_mentions,omitempty"`
	// HandoffEpisodeLabel marks a refired handoff ("再確定（2回目）") so a
	// re-delivery is distinguishable from the first one (fix C-5).
	HandoffEpisodeLabel string `json:"handoff_episode_label,omitempty"`
	// Submitter is the display name read from the submitter marker in the
	// task's newest comment. Display only: it is never used as a mention.
	Submitter string `json:"submitter,omitempty"`
	// EntityType, ParentName, EntityName and TaskType are plan-time display
	// fields for the card-shaped signal embed. Rows queued before this change
	// leave them empty and the executor falls back to the task's Title.
	EntityType string `json:"entity_type,omitempty"`
	ParentName string `json:"parent_name,omitempty"`
	EntityName string `json:"entity_name,omitempty"`
	TaskType   string `json:"task_type,omitempty"`
	// PublishLine is the pre-rendered 📦 trace line of an AYON publish comment.
	PublishLine string `json:"publish_line,omitempty"`
	// StatusName is the plan-time display name of the Kitsu status, lower-case,
	// for the footer ステータス line. Status signals re-derive it at send time
	// from the ledger; comment and publish rows keep the plan-time value.
	StatusName string `json:"status_name,omitempty"`
	// Handoff carries the delivery facts of a handoff signal (intent
	// ForumIntentHandoff): the product that arrived and where it came from.
	// For handoff rows, Mentions holds the recipient Kitsu person IDs the
	// dispatcher pinned (e.g. fallback admins); empty means the receiving
	// task's current assignees.
	HandoffProductName    string `json:"handoff_product_name,omitempty"`
	HandoffProductVersion string `json:"handoff_product_version,omitempty"`
	HandoffSourceTaskType string `json:"handoff_source_task_type,omitempty"`
	HandoffSourceAuthor   string `json:"handoff_source_author,omitempty"`
	HandoffSourceTaskID   string `json:"handoff_source_task_id,omitempty"`
	HandoffEpisodeKey     string `json:"handoff_episode_key,omitempty"`
	HandoffCommentID      string `json:"handoff_comment_id,omitempty"`
	// Components is the pre-built action-row JSON (reply buttons) the
	// executor attaches to a handoff signal unchanged.
	Components json.RawMessage `json:"components,omitempty"`
}

// ForumPostIntent values.
const (
	ForumIntentStatusWFA    = "wfa"
	ForumIntentStatusRetake = "retake"
	ForumIntentStatusDone   = "done"
	ForumIntentAssign       = "assign"
	ForumIntentComment      = "comment"
	ForumIntentPublish      = "publish"
	ForumIntentHandoff      = "handoff"
)

// Stage E tuning values, fixed by the design.
const (
	ForumFlapRoundTripWindow = 3 * time.Minute
	ForumFlapCount           = 4
	ForumFlapPeriod          = time.Hour
	ForumQuoteMaxRunes       = 70
	// ForumCommentQuoteLookback is how far back a RETAKE quote may reach; it is
	// twice the poll interval plus slack so a comment written just before the
	// status change is still found.
	ForumCommentQuoteLookback = 10 * time.Minute
)

// ForumFlapState remembers the last flap episode that was recorded. (The
// visible warning message was abolished in 2026-11; the record now lives
// in the decision log.)
type ForumFlapState struct {
	TaskID    string `gorm:"primaryKey;size:64"`
	EpisodeAt time.Time
	WarnedAt  time.Time
}

func (ForumFlapState) TableName() string { return "forum_flap_states" }

// ForumDMChannel caches the DM channel of a recipient for the morning digest.
type ForumDMChannel struct {
	DiscordUserID string `gorm:"primaryKey;size:32"`
	ChannelID     string `gorm:"size:64;not null"`
	CreatedAt     time.Time
}

func (ForumDMChannel) TableName() string { return "forum_dm_channels" }

// ForumTaskState is the ledger view a planner needs.
type ForumTaskState struct {
	Row     ForumTask
	Exists  bool
	HasPost bool
}

// ForumAssigneeIDs decodes the stored assignee list.
func ForumAssigneeIDs(row ForumTask) []string {
	if strings.TrimSpace(row.AssigneeIDs) == "" {
		return nil
	}
	var ids []string
	if err := json.Unmarshal([]byte(row.AssigneeIDs), &ids); err != nil {
		return nil
	}
	return ids
}

// NormalizeForumAssigneeIDs drops empty entries and sorts for stable diffing.
func NormalizeForumAssigneeIDs(ids []string) []string {
	seen := map[string]struct{}{}
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

// FindForumTaskWithError loads a ledger row.
func FindForumTaskWithError(db *gorm.DB, taskID string) (ForumTask, error) {
	var row ForumTask
	err := db.Where("task_id = ?", taskID).First(&row).Error
	return row, err
}

// ForumTaskHasPendingCreate reports whether a create_thread row is queued or in
// flight for the task. Such a task counts as already having a post.
func ForumTaskHasPendingCreate(db *gorm.DB, taskID string) (bool, error) {
	var count int64
	err := db.Model(&ForumOutbox{}).
		Where("task_id = ? AND kind = ? AND state IN ?", taskID, ForumOutboxCreateThread, []string{ForumOutboxPending, ForumOutboxSending}).
		Count(&count).Error
	return count > 0, err
}

// ForumCreateThreadFailed reports whether the create_thread row of this thread
// generation already failed permanently. Re-queueing it would fail the same
// way again, so the planner must not retry it every poll.
func ForumCreateThreadFailed(db *gorm.DB, taskID string, generation int) (bool, error) {
	var count int64
	err := db.Model(&ForumOutbox{}).
		Where("task_id = ? AND kind = ? AND dedupe_key = ? AND state = ?",
			taskID, ForumOutboxCreateThread, ForumCreateThreadDedupeKey(taskID, generation), ForumOutboxFailed).
		Count(&count).Error
	return count > 0, err
}

// RequeueFailedForumThreadCreations resets permanently failed create_thread
// outbox rows of the current generation for tasks in productionID that still
// have no thread, so saving updated forum settings heals prior failures.
func RequeueFailedForumThreadCreations(db *gorm.DB, productionID string, routes []ProductionForumRoute) (int, error) {
	if db == nil || strings.TrimSpace(productionID) == "" {
		return 0, nil
	}
	if !db.Migrator().HasTable(&ForumTask{}) || !db.Migrator().HasTable(&ForumOutbox{}) {
		return 0, nil
	}
	forumByTaskType := make(map[string]string, len(routes))
	for _, r := range routes {
		if tt := strings.TrimSpace(r.TaskTypeID); tt != "" && strings.TrimSpace(r.ForumChannelID) != "" {
			forumByTaskType[tt] = strings.TrimSpace(r.ForumChannelID)
		}
	}
	var tasks []ForumTask
	if err := db.Where("project_id = ? AND thread_id IS NULL", productionID).Find(&tasks).Error; err != nil {
		return 0, err
	}
	requeued := 0
	now := time.Now().UTC()
	for _, task := range tasks {
		dedupeKey := ForumCreateThreadDedupeKey(task.TaskID, task.ThreadGeneration)
		var row ForumOutbox
		err := db.Where("task_id = ? AND kind = ? AND dedupe_key = ? AND state = ?",
			task.TaskID, ForumOutboxCreateThread, dedupeKey, ForumOutboxFailed).
			First(&row).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			continue
		}
		if err != nil {
			return requeued, err
		}
		updates := map[string]interface{}{
			"state":            ForumOutboxPending,
			"attempts":         0,
			"not_before":       now,
			"next_attempt_at":  now,
			"claimed_at":       nil,
			"finished_at":      nil,
			"last_error_class": "",
			"note":             "requeued_on_settings_save",
		}
		if newForumID, ok := forumByTaskType[task.TaskTypeID]; ok {
			var payload ForumCreateThreadPayload
			if json.Unmarshal([]byte(row.Payload), &payload) == nil && payload.ForumID != newForumID {
				payload.ForumID = newForumID
				if encoded, mErr := json.Marshal(payload); mErr == nil {
					updates["payload"] = string(encoded)
				}
			}
		}
		if err := db.Model(&ForumOutbox{}).Where("id = ?", row.ID).Updates(updates).Error; err != nil {
			return requeued, err
		}
		requeued++
	}
	return requeued, nil
}

// CountFailedForumThreadCreations returns how many tasks without a thread have
// a permanently failed create_thread outbox row for their current generation.
func CountFailedForumThreadCreations(db *gorm.DB) (int64, error) {
	if db == nil {
		return 0, nil
	}
	if !db.Migrator().HasTable(&ForumTask{}) || !db.Migrator().HasTable(&ForumOutbox{}) {
		return 0, nil
	}
	var tasks []ForumTask
	if err := db.Where("thread_id IS NULL").Find(&tasks).Error; err != nil {
		return 0, err
	}
	var failed int64
	for _, task := range tasks {
		isFailed, err := ForumCreateThreadFailed(db, task.TaskID, task.ThreadGeneration)
		if err != nil {
			return failed, err
		}
		if isFailed {
			failed++
		}
	}
	return failed, nil
}

// ForumBaselineExists reports whether the (project, task type) pair is seeded.
func ForumBaselineExists(db *gorm.DB, projectID, taskTypeID string) (bool, error) {
	var count int64
	err := db.Model(&ForumBaseline{}).
		Where("project_id = ? AND task_type_id = ?", projectID, taskTypeID).
		Count(&count).Error
	return count > 0, err
}

// RecordForumBaselineTasks records the tasks that exist when forum mode is
// switched on. No events and no outbox rows are produced; the baseline marker
// is written in the same transaction so an interrupted run is retried.
func RecordForumBaselineTasks(db *gorm.DB, projectID, taskTypeID string, rows []ForumTask) error {
	return db.Transaction(func(tx *gorm.DB) error {
		for _, row := range rows {
			row.ProjectID = projectID
			row.TaskTypeID = taskTypeID
			row.ThreadID = nil
			row.ThreadGeneration = 0
			if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&row).Error; err != nil {
				return err
			}
		}
		return tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&ForumBaseline{
			ProjectID:   projectID,
			TaskTypeID:  taskTypeID,
			CompletedAt: time.Now().UTC(),
			TaskCount:   len(rows),
		}).Error
	})
}

// EnqueueForumOutbox inserts an outbox row unless its dedupe key exists.
func EnqueueForumOutbox(db *gorm.DB, row ForumOutbox) (uint, error) {
	if row.State == "" {
		row.State = ForumOutboxPending
	}
	if row.CreatedAt.IsZero() {
		row.CreatedAt = time.Now().UTC()
	}
	if row.NextAttemptAt.IsZero() {
		row.NextAttemptAt = row.NotBefore
	}
	err := db.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "dedupe_key"}},
		DoNothing: true,
	}).Create(&row).Error
	if err != nil {
		return 0, err
	}
	if row.ID == 0 {
		return 0, ErrForumOutboxDuplicate
	}
	return row.ID, nil
}

// CoalesceForumPostMessage keeps a single pending post_message row per intent
// for a task. The window start (not_before) is never extended.
func CoalesceForumPostMessage(db *gorm.DB, row ForumOutbox) (uint, error) {
	if row.State == "" {
		row.State = ForumOutboxPending
	}
	if row.CreatedAt.IsZero() {
		row.CreatedAt = time.Now().UTC()
	}
	if row.NextAttemptAt.IsZero() {
		row.NextAttemptAt = row.NotBefore
	}
	if row.CoalesceKey == "" {
		return EnqueueForumOutbox(db, row)
	}
	// The caller may already hold a transaction; reuse it instead of opening a
	// nested one, which would commit outside the caller's rollback.
	tx := db
	if conn, ok := db.Statement.ConnPool.(*sql.Tx); !ok || conn == nil {
		tx = nil
	}
	if tx == nil {
		err := db.Transaction(func(inner *gorm.DB) error {
			return coalesceForumPostMessage(inner, row)
		})
		if err != nil {
			return 0, err
		}
		tx = db
	} else if err := coalesceForumPostMessage(tx, row); err != nil {
		return 0, err
	}
	var saved ForumOutbox
	if err := tx.Where("coalesce_key = ? AND state = ?", row.CoalesceKey, ForumOutboxPending).First(&saved).Error; err != nil {
		return 0, err
	}
	return saved.ID, nil
}

func coalesceForumPostMessage(tx *gorm.DB, row ForumOutbox) error {
	var existing ForumOutbox
	err := tx.Where("coalesce_key = ? AND state = ?", row.CoalesceKey, ForumOutboxPending).First(&existing).Error
	if err == nil {
		merged, mergeErr := mergeForumWindowPayload(existing.Payload, row.Payload)
		if mergeErr != nil {
			return mergeErr
		}
		// Update the payload only; not_before stays at the window start.
		return tx.Model(&ForumOutbox{}).Where("id = ?", existing.ID).
			Update("payload", merged).Error
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	_, err = EnqueueForumOutbox(tx, row)
	return err
}

// mergeForumWindowPayload keeps a coalesced row's window identity: the base
// status and window start recorded when the window opened stay in the payload
// even when later signals of the same window rewrite the intent.
func mergeForumWindowPayload(existingJSON, nextJSON string) (string, error) {
	var existing, next ForumPostMessagePayload
	if err := json.Unmarshal([]byte(existingJSON), &existing); err != nil {
		return nextJSON, nil
	}
	if err := json.Unmarshal([]byte(nextJSON), &next); err != nil {
		return nextJSON, err
	}
	if existing.BaseStatusID != "" {
		next.BaseStatusID = existing.BaseStatusID
	}
	if !existing.WindowOpenedAt.IsZero() {
		next.WindowOpenedAt = existing.WindowOpenedAt
	}
	merged, err := json.Marshal(next)
	if err != nil {
		return nextJSON, err
	}
	return string(merged), nil
}

// ClaimNextForumOutboxRow selects the oldest due row whose task has no earlier
// unfinished work. It returns nil when nothing is runnable. The ordering rules
// are enforced in SQL so a blocked head of the queue cannot hide later rows.
func ClaimNextForumOutboxRow(db *gorm.DB, now time.Time) (*ForumOutbox, error) {
	var row ForumOutbox
	err := db.Transaction(func(tx *gorm.DB) error {
		err := tx.Raw(`
			SELECT o.* FROM forum_outbox o
			WHERE o.state = ? AND o.next_attempt_at <= ?
			  AND NOT EXISTS (
			      SELECT 1 FROM forum_outbox e
			      WHERE e.task_id = o.task_id AND e.id < o.id
			        AND e.state IN (?, ?))
			  AND NOT EXISTS (
			      SELECT 1 FROM forum_outbox e
			      WHERE e.task_id = o.task_id AND e.id < o.id
			        AND e.kind IN (?, ?) AND e.state IN (?, ?))
			ORDER BY o.id
			LIMIT 1`,
			ForumOutboxPending, now,
			ForumOutboxPending, ForumOutboxSending,
			ForumOutboxPostMessage, ForumOutboxWarnMessage,
			ForumOutboxCreateThread, ForumOutboxSyncThread,
			ForumOutboxPending, ForumOutboxSending,
		).Scan(&row).Error
		if err != nil {
			return err
		}
		if row.ID == 0 {
			return nil
		}
		res := tx.Model(&ForumOutbox{}).
			Where("id = ? AND state = ?", row.ID, ForumOutboxPending).
			Updates(map[string]interface{}{
				"state":      ForumOutboxSending,
				"claimed_at": now,
				"attempts":   gorm.Expr("attempts + 1"),
			})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			row = ForumOutbox{}
			return nil
		}
		return tx.Where("id = ?", row.ID).First(&row).Error
	})
	if err != nil {
		return nil, err
	}
	if row.ID == 0 {
		return nil, nil
	}
	return &row, nil
}

// FinishForumOutboxRow marks a row done.
func FinishForumOutboxRow(db *gorm.DB, id uint, result string) error {
	now := time.Now().UTC()
	return db.Model(&ForumOutbox{}).Where("id = ?", id).Updates(map[string]interface{}{
		"state":       ForumOutboxDone,
		"result":      result,
		"rendered":    "",
		"finished_at": now,
	}).Error
}

// FailForumOutboxRow marks a row failed permanently.
func FailForumOutboxRow(db *gorm.DB, id uint, errorClass, note string) error {
	now := time.Now().UTC()
	return db.Model(&ForumOutbox{}).Where("id = ?", id).Updates(map[string]interface{}{
		"state":            ForumOutboxFailed,
		"last_error_class": errorClass,
		"note":             truncateForumNote(note),
		"finished_at":      now,
	}).Error
}

// CancelForumOutboxRow cancels a pending row with a reason.
func CancelForumOutboxRow(db *gorm.DB, id uint, note string) error {
	now := time.Now().UTC()
	return db.Model(&ForumOutbox{}).Where("id = ? AND state IN ?", id, []string{ForumOutboxPending, ForumOutboxSending}).Updates(map[string]interface{}{
		"state":       ForumOutboxCancelled,
		"note":        truncateForumNote(note),
		"finished_at": now,
	}).Error
}

// RetryForumOutboxRow returns a row to pending after a transient failure.
func RetryForumOutboxRow(db *gorm.DB, id uint, errorClass string, next time.Time) error {
	return db.Model(&ForumOutbox{}).Where("id = ?", id).Updates(map[string]interface{}{
		"state":            ForumOutboxPending,
		"last_error_class": errorClass,
		"next_attempt_at":  next,
		"claimed_at":       nil,
	}).Error
}

// ReleaseForumOutboxRow returns a row to pending without consuming the attempt
// (used after a 429, which must not count against the retry budget).
func ReleaseForumOutboxRow(db *gorm.DB, id uint, next time.Time) error {
	return db.Model(&ForumOutbox{}).Where("id = ?", id).Updates(map[string]interface{}{
		"state":           ForumOutboxPending,
		"next_attempt_at": next,
		"claimed_at":      nil,
		"attempts":        gorm.Expr("CASE WHEN attempts > 0 THEN attempts - 1 ELSE 0 END"),
	}).Error
}

// StoreForumOutboxRendered persists the rendered body before sending so a crash
// can be reconciled without duplicating the message.
func StoreForumOutboxRendered(db *gorm.DB, id uint, rendered string) error {
	return db.Model(&ForumOutbox{}).Where("id = ?", id).Update("rendered", rendered).Error
}

// ResetForumOutboxToPending re-queues a sending row (startup reconciliation).
func ResetForumOutboxToPending(db *gorm.DB, id uint, note string) error {
	return db.Model(&ForumOutbox{}).Where("id = ?", id).Updates(map[string]interface{}{
		"state":      ForumOutboxPending,
		"claimed_at": nil,
		"note":       truncateForumNote(note),
	}).Error
}

// ListForumOutboxSending returns rows left in flight by a crash.
func ListForumOutboxSending(db *gorm.DB) ([]ForumOutbox, error) {
	var rows []ForumOutbox
	err := db.Where("state = ?", ForumOutboxSending).Order("id asc").Find(&rows).Error
	return rows, err
}

// PendingForumOutboxForTask reports whether the task still has queued work.
func PendingForumOutboxForTask(db *gorm.DB, taskID string) (bool, error) {
	var count int64
	err := db.Model(&ForumOutbox{}).
		Where("task_id = ? AND state IN ?", taskID, []string{ForumOutboxPending, ForumOutboxSending}).
		Count(&count).Error
	return count > 0, err
}

// SetForumTaskThread records the thread created for a task and completes the
// create_thread row in the same transaction.
func SetForumTaskThread(db *gorm.DB, taskID, forumID, threadID string, outboxID uint) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&ForumTask{}).Where("task_id = ?", taskID).Updates(map[string]interface{}{
			"thread_id":    threadID,
			"forum_id":     forumID,
			"last_seen_at": time.Now().UTC(),
		}).Error; err != nil {
			return err
		}
		if outboxID != 0 {
			return FinishForumOutboxRow(tx, outboxID, "thread="+threadID)
		}
		return nil
	})
}

// ClearForumTaskThread drops a lost thread and bumps the generation so a fresh
// create_thread row can be queued.
func ClearForumTaskThread(db *gorm.DB, taskID string) (int, error) {
	var generation int
	err := db.Transaction(func(tx *gorm.DB) error {
		var row ForumTask
		if err := tx.Where("task_id = ?", taskID).First(&row).Error; err != nil {
			return err
		}
		generation = row.ThreadGeneration + 1
		return tx.Model(&ForumTask{}).Where("task_id = ?", taskID).Updates(map[string]interface{}{
			"thread_id":         gorm.Expr("NULL"),
			"thread_generation": generation,
		}).Error
	})
	return generation, err
}

// MigrateLegacyEmptyForumThreadIDs moves legacy empty thread ids to NULL once
// at startup. ClearForumTaskThread used to write "" into the nullable
// thread_id column; SQLite treats ” as a real value, so every later task with
// a thread collided on the unique index until the id was cleared again.
func MigrateLegacyEmptyForumThreadIDs(db *gorm.DB) error {
	if err := db.Exec("UPDATE forum_tasks SET thread_id = NULL WHERE thread_id = ''").Error; err != nil {
		return fmt.Errorf("migrate legacy empty forum thread ids: %w", err)
	}
	return nil
}

// ForumCreateThreadDedupeKey builds the dedupe key for a thread creation.
func ForumCreateThreadDedupeKey(taskID string, generation int) string {
	return fmt.Sprintf("create:%s:%d", taskID, generation)
}

// ForumSyncThreadCoalesceKey builds the coalesce key for tag/archive syncs.
func ForumSyncThreadCoalesceKey(taskID string) string {
	return "sync:" + taskID
}

// ForumPostMessageCoalesceKey builds the coalesce key for a signal message.
func ForumPostMessageCoalesceKey(intent, taskID string) string {
	return fmt.Sprintf("msg:%s:%s", intent, taskID)
}

// ForumStatusCoalesceKey is the coalesce key shared by every status signal of
// a task: the 3-minute mention window merges WFA, RETAKE and DONE legs into a
// single final-state message instead of one row per transition.
func ForumStatusCoalesceKey(taskID string) string {
	return "msg:status:" + taskID
}

// ForumCommentCoalesceKey builds the coalesce key for a comment signal. A
// comment carries its own ID so two different comments are never merged.
func ForumCommentCoalesceKey(commentID, taskID string) string {
	return fmt.Sprintf("msg:comment:%s:%s", commentID, taskID)
}

// ForumWarnDedupeKey builds the dedupe key for a flap warning of one
// episode. Rows are no longer queued (the warning was abolished); the key
// remains for rows written by older versions.
func ForumWarnDedupeKey(taskID string, episode time.Time) string {
	return fmt.Sprintf("warn:%s:%d", taskID, episode.Unix())
}

// RecentForumTransitions returns the transitions of a task since a point in time.
func RecentForumTransitions(db *gorm.DB, taskID string, since time.Time) ([]ForumTransition, error) {
	var rows []ForumTransition
	err := db.Where("task_id = ? AND at >= ?", taskID, since).Order("at asc, id asc").Find(&rows).Error
	return rows, err
}

// ForumFlapWarned reports whether the current episode was already warned about.
// An episode ends after ForumFlapPeriod without a transition.
func ForumFlapWarned(db *gorm.DB, taskID string, episode time.Time) (bool, error) {
	var row ForumFlapState
	err := db.Where("task_id = ?", taskID).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return !row.EpisodeAt.Before(episode), nil
}

// MarkForumFlapWarned records that an episode was warned about.
func MarkForumFlapWarned(db *gorm.DB, taskID string, episode time.Time) error {
	row := ForumFlapState{TaskID: taskID, EpisodeAt: episode, WarnedAt: time.Now().UTC()}
	return db.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "task_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"episode_at", "warned_at"}),
	}).Create(&row).Error
}

// SaveForumProductionLastPollAt records the timestamp of the latest successful
// forum poll for a production. ForumTask rows whose LastSeenAt is older than
// this timestamp were absent from that fetch and are excluded from digests
// without deleting their ledger rows or threads.
func SaveForumProductionLastPollAt(db *gorm.DB, projectID string, at time.Time) error {
	projectID = strings.TrimSpace(projectID)
	if db == nil || projectID == "" || at.IsZero() {
		return nil
	}
	if !db.Migrator().HasTable(&Setting{}) {
		return nil
	}
	return SetSettingWithError(db, SettingForumProductionLastPollPrefix+projectID, at.UTC().Format(time.RFC3339Nano))
}

// LoadForumProductionLastPollAt returns the timestamp of the latest successful
// forum poll for a production, or (zero, false, nil) when none has been
// recorded yet.
func LoadForumProductionLastPollAt(db *gorm.DB, projectID string) (time.Time, bool, error) {
	projectID = strings.TrimSpace(projectID)
	if db == nil || projectID == "" {
		return time.Time{}, false, nil
	}
	if !db.Migrator().HasTable(&Setting{}) {
		return time.Time{}, false, nil
	}
	var s Setting
	err := db.Where("key = ?", SettingForumProductionLastPollPrefix+projectID).First(&s).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, err
	}
	raw := strings.TrimSpace(s.Value)
	if raw == "" {
		return time.Time{}, false, nil
	}
	parsed, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return time.Time{}, false, err
	}
	return parsed.UTC(), true, nil
}

// ForumTasksWithPosts lists the active ledger rows that have a thread,
// optionally for one production. When a production has a recorded successful
// poll timestamp, rows whose LastSeenAt is older than that timestamp are
// excluded as vanished (deleted or moved in Kitsu) without deleting the rows or
// their threads.
func ForumTasksWithPosts(db *gorm.DB, projectID string) ([]ForumTask, error) {
	var rows []ForumTask
	query := db.Where("thread_id <> ''")
	if projectID != "" {
		query = query.Where("project_id = ?", projectID)
	}
	if err := query.Order("task_id asc").Find(&rows).Error; err != nil {
		return nil, err
	}
	if projectID == "" || len(rows) == 0 {
		return rows, nil
	}
	lastPollAt, ok, err := LoadForumProductionLastPollAt(db, projectID)
	if err != nil || !ok {
		return rows, err
	}
	active := make([]ForumTask, 0, len(rows))
	for _, row := range rows {
		if row.LastSeenAt.UTC().Before(lastPollAt) {
			continue
		}
		active = append(active, row)
	}
	return active, nil
}

// ForumDMChannelID returns the cached DM channel of a recipient.
func ForumDMChannelID(db *gorm.DB, discordUserID string) (string, bool, error) {
	var row ForumDMChannel
	err := db.Where("discord_user_id = ?", discordUserID).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return row.ChannelID, true, nil
}

// SaveForumDMChannel caches the DM channel of a recipient.
func SaveForumDMChannel(db *gorm.DB, discordUserID, channelID string) error {
	row := ForumDMChannel{DiscordUserID: discordUserID, ChannelID: channelID, CreatedAt: time.Now().UTC()}
	return db.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "discord_user_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"channel_id", "created_at"}),
	}).Create(&row).Error
}

// TruncateForumTitle caps a thread title at 100 runes with an ellipsis.
func TruncateForumTitle(title string) string {
	runes := []rune(strings.TrimSpace(title))
	if len(runes) <= forumTitleMaxRunes {
		return string(runes)
	}
	return string(runes[:forumTitleMaxRunes-1]) + "…"
}

func truncateForumNote(note string) string {
	runes := []rune(note)
	if len(runes) <= 191 {
		return note
	}
	return string(runes[:190]) + "…"
}

// ForumArchiveMinutesForRole maps a forum role to the auto-archive duration.
func ForumArchiveMinutesForRole(role string) int {
	if role == ForumRoleDone {
		return ForumArchiveDoneMinutes
	}
	return ForumArchiveOtherMinutes
}
