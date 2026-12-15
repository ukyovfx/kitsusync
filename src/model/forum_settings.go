package model

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"gorm.io/gorm"
)

// Forum roles a Kitsu status can play. Only wfa/retake/done trigger a post or a
// mention; wip only moves the tag. A status without a role is unmanaged.
const (
	ForumRoleWFA    = "wfa"
	ForumRoleRetake = "retake"
	ForumRoleDone   = "done"
	ForumRoleWIP    = "wip"
)

func validForumRole(role string) bool {
	switch role {
	case ForumRoleWFA, ForumRoleRetake, ForumRoleDone, ForumRoleWIP:
		return true
	}
	return false
}

// ProductionForumConfig is one Production's forum notification configuration
// (guild + bookkeeping). Every production runs the forum path.
type ProductionForumConfig struct {
	ID           uint   `gorm:"primaryKey"`
	ProductionID string `gorm:"uniqueIndex;not null"`
	GuildID      string
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// ProductionForumRoute maps one Kitsu Task Type to the Discord forum channel
// its posts are created in. IDs are the identity; names are display metadata.
type ProductionForumRoute struct {
	ID               uint   `gorm:"primaryKey"`
	ProductionID     string `gorm:"not null;uniqueIndex:idx_forum_route_task_type"`
	TaskTypeID       string `gorm:"not null;uniqueIndex:idx_forum_route_task_type"`
	TaskTypeName     string
	ForumChannelID   string `gorm:"not null;index"`
	ForumChannelName string
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

// ProductionForumStatusRole maps a Kitsu task status ID to the role it plays.
type ProductionForumStatusRole struct {
	ID           uint   `gorm:"primaryKey"`
	ProductionID string `gorm:"not null;uniqueIndex:idx_forum_status_role"`
	StatusID     string `gorm:"not null;uniqueIndex:idx_forum_status_role"`
	StatusName   string
	Role         string `gorm:"not null"`
	CreatedAt    time.Time
}

// ProductionForumTag maps a role to a forum's tag ID. Tag IDs differ per forum,
// so the key includes the forum channel.
type ProductionForumTag struct {
	ID             uint   `gorm:"primaryKey"`
	ProductionID   string `gorm:"not null;uniqueIndex:idx_forum_tag"`
	ForumChannelID string `gorm:"not null;uniqueIndex:idx_forum_tag"`
	Role           string `gorm:"not null;uniqueIndex:idx_forum_tag"`
	TagID          string `gorm:"not null"`
	CreatedAt      time.Time
}

// ProductionForumSettings is one Production's complete forum configuration.
type ProductionForumSettings struct {
	Config      ProductionForumConfig
	Routes      []ProductionForumRoute
	StatusRoles []ProductionForumStatusRole
	Tags        []ProductionForumTag
}

// LoadProductionForumSettings reads a Production's forum configuration. ok is
// false when the Production has no forum configuration row.
func LoadProductionForumSettings(db *gorm.DB, productionID string) (settings ProductionForumSettings, ok bool, err error) {
	if db == nil || strings.TrimSpace(productionID) == "" {
		return settings, false, gorm.ErrInvalidData
	}
	productionID = strings.TrimSpace(productionID)
	if err := db.Where("production_id = ?", productionID).First(&settings.Config).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return settings, false, nil
		}
		return settings, false, err
	}
	if err := db.Where("production_id = ?", productionID).Order("id asc").Find(&settings.Routes).Error; err != nil {
		return settings, true, err
	}
	if err := db.Where("production_id = ?", productionID).Order("id asc").Find(&settings.StatusRoles).Error; err != nil {
		return settings, true, err
	}
	if err := db.Where("production_id = ?", productionID).Order("id asc").Find(&settings.Tags).Error; err != nil {
		return settings, true, err
	}
	return settings, true, nil
}

// HasProductionForumConfig reports whether a Production has a forum
// configuration row, without loading its routes.
func HasProductionForumConfig(db *gorm.DB, productionID string) (bool, error) {
	if db == nil || strings.TrimSpace(productionID) == "" {
		return false, gorm.ErrInvalidData
	}
	if !db.Migrator().HasTable(&ProductionForumConfig{}) {
		return false, nil
	}
	var count int64
	if err := db.Model(&ProductionForumConfig{}).Where("production_id = ?", strings.TrimSpace(productionID)).Count(&count).Error; err != nil {
		return false, err
	}
	return count > 0, nil
}

// ForumSettingsProblem is one validation failure as a code plus arguments, so
// the admin page can word it in the viewer's language.
type ForumSettingsProblem struct {
	Code string
	Args []string
}

// English renders the problem as a plain English sentence (logs, tests, API).
func (p ForumSettingsProblem) English() string {
	arg := func(i int) string {
		if i < len(p.Args) {
			return p.Args[i]
		}
		return ""
	}
	switch p.Code {
	case ProblemProductionRequired:
		return "production ID is required"
	case ProblemRouteIncomplete:
		return "every forum route needs a Task Type ID and a forum channel ID"
	case ProblemTaskTypeDuplicate:
		return fmt.Sprintf("Task Type %s is routed more than once", arg(0))
	case ProblemStatusNoRole:
		return fmt.Sprintf("status %q has no valid role", arg(0))
	case ProblemStatusDuplicate:
		return fmt.Sprintf("status %s is mapped more than once", arg(0))
	case ProblemTagUnroutedForum:
		return fmt.Sprintf("tag for forum %s, which no Task Type routes to", arg(0))
	case ProblemTagInvalid:
		return fmt.Sprintf("forum %s has an invalid tag mapping", arg(0))
	case ProblemTagRoleDuplicate:
		return fmt.Sprintf("forum %s maps role %s more than once", arg(0), arg(1))
	case ProblemTagReused:
		return fmt.Sprintf("forum %s uses tag %s for more than one role", arg(0), arg(1))
	case ProblemGuildRequired:
		return "forum mode needs a Discord server (guild) ID"
	case ProblemRoutesRequired:
		return "forum mode needs at least one Task Type routed to a forum"
	case ProblemRoleStatusMissing:
		return fmt.Sprintf("forum mode needs a Kitsu status mapped to role %s", arg(0))
	case ProblemForumTagMissing:
		return fmt.Sprintf("forum %s has no tag for role %s", arg(0), arg(1))
	case ProblemForumListUnavailable:
		return "the Discord forum list is needed to derive the tag mapping from the tag names"
	}
	return p.Code
}

// Problem codes of ForumSettingsProblem.
const (
	ProblemProductionRequired = "production_required"
	ProblemRouteIncomplete    = "route_incomplete"
	ProblemTaskTypeDuplicate  = "task_type_duplicate"
	ProblemStatusNoRole       = "status_no_role"
	ProblemStatusDuplicate    = "status_duplicate"
	ProblemTagUnroutedForum   = "tag_unrouted_forum"
	ProblemTagInvalid         = "tag_invalid"
	ProblemTagRoleDuplicate   = "tag_role_duplicate"
	ProblemTagReused          = "tag_reused"
	ProblemGuildRequired      = "guild_required"
	ProblemRoutesRequired     = "routes_required"
	ProblemRoleStatusMissing  = "role_status_missing"
	ProblemForumTagMissing    = "forum_tag_missing"
	// ProblemForumListUnavailable marks a save that could not read the Discord
	// forum list and has no saved tag mapping to keep, so the tag names the
	// mapping is derived from are unreachable.
	ProblemForumListUnavailable = "forum_list_unavailable"
)

// ForumSettingsError carries the structured problems of a rejected save.
type ForumSettingsError struct {
	Problems []ForumSettingsProblem
}

func (e *ForumSettingsError) Error() string {
	parts := make([]string, 0, len(e.Problems))
	for _, problem := range e.Problems {
		parts = append(parts, problem.English())
	}
	return "invalid forum settings: " + strings.Join(parts, "; ")
}

// ValidateProductionForumSettings is ForumSettingsProblems rendered in English.
func ValidateProductionForumSettings(settings ProductionForumSettings) []string {
	var messages []string
	for _, problem := range ForumSettingsProblems(settings) {
		messages = append(messages, problem.English())
	}
	return messages
}

// ForumSettingsProblems checks the configuration without touching Discord or
// Kitsu (live ID checks happen at startup validation). A Production needs a
// complete configuration before it can post.
func ForumSettingsProblems(settings ProductionForumSettings) []ForumSettingsProblem {
	var problems []ForumSettingsProblem
	add := func(code string, args ...string) {
		problems = append(problems, ForumSettingsProblem{Code: code, Args: args})
	}
	if strings.TrimSpace(settings.Config.ProductionID) == "" {
		add(ProblemProductionRequired)
	}

	forums := map[string]struct{}{}
	taskTypes := map[string]struct{}{}
	for _, route := range settings.Routes {
		taskTypeID := strings.TrimSpace(route.TaskTypeID)
		forumID := strings.TrimSpace(route.ForumChannelID)
		if taskTypeID == "" || forumID == "" {
			add(ProblemRouteIncomplete)
			continue
		}
		if _, dup := taskTypes[taskTypeID]; dup {
			add(ProblemTaskTypeDuplicate, taskTypeID)
		}
		taskTypes[taskTypeID] = struct{}{}
		forums[forumID] = struct{}{}
	}

	statusSeen := map[string]struct{}{}
	rolesInUse := map[string]struct{}{}
	for _, row := range settings.StatusRoles {
		statusID := strings.TrimSpace(row.StatusID)
		if statusID == "" || !validForumRole(row.Role) {
			add(ProblemStatusNoRole, row.StatusID)
			continue
		}
		if _, dup := statusSeen[statusID]; dup {
			add(ProblemStatusDuplicate, statusID)
		}
		statusSeen[statusID] = struct{}{}
		rolesInUse[row.Role] = struct{}{}
	}

	tagsByForum := map[string]map[string]string{}
	tagIDs := map[string]map[string]struct{}{}
	for _, tag := range settings.Tags {
		forumID := strings.TrimSpace(tag.ForumChannelID)
		tagID := strings.TrimSpace(tag.TagID)
		if _, known := forums[forumID]; !known {
			add(ProblemTagUnroutedForum, forumID)
			continue
		}
		if !validForumRole(tag.Role) || tagID == "" {
			add(ProblemTagInvalid, forumID)
			continue
		}
		if tagsByForum[forumID] == nil {
			tagsByForum[forumID] = map[string]string{}
			tagIDs[forumID] = map[string]struct{}{}
		}
		if _, dup := tagsByForum[forumID][tag.Role]; dup {
			add(ProblemTagRoleDuplicate, forumID, tag.Role)
		}
		if _, dup := tagIDs[forumID][tagID]; dup {
			add(ProblemTagReused, forumID, tagID)
		}
		tagsByForum[forumID][tag.Role] = tagID
		tagIDs[forumID][tagID] = struct{}{}
	}

	{
		if strings.TrimSpace(settings.Config.GuildID) == "" {
			add(ProblemGuildRequired)
		}
		if len(settings.Routes) == 0 {
			add(ProblemRoutesRequired)
		}
		// Every trigger role must have a status, and a tag in every forum, or a
		// post could be created without a state tag.
		for _, role := range []string{ForumRoleWFA, ForumRoleRetake, ForumRoleDone} {
			if _, ok := rolesInUse[role]; !ok {
				add(ProblemRoleStatusMissing, role)
			}
			for _, forumID := range sortedKeys(forums) {
				if _, ok := tagsByForum[forumID][role]; !ok {
					add(ProblemForumTagMissing, forumID, role)
				}
			}
		}
	}
	return problems
}

// sortedKeys keeps problem lists in a stable order (map iteration is random).
func sortedKeys(set map[string]struct{}) []string {
	keys := make([]string, 0, len(set))
	for key := range set {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// SaveProductionForumSettings validates and replaces a Production's whole forum
// configuration in one transaction. A Task Type that loses its route also loses
// its baseline, so re-routing it later seeds from the tasks of that moment
// instead of replaying everything that changed meanwhile.
func SaveProductionForumSettings(db *gorm.DB, settings ProductionForumSettings) error {
	if db == nil {
		return gorm.ErrInvalidDB
	}
	settings.Config.ProductionID = strings.TrimSpace(settings.Config.ProductionID)
	if problems := ForumSettingsProblems(settings); len(problems) > 0 {
		return &ForumSettingsError{Problems: problems}
	}
	productionID := settings.Config.ProductionID
	return db.Transaction(func(tx *gorm.DB) error {
		var existing ProductionForumConfig
		if err := tx.Where("production_id = ?", productionID).First(&existing).Error; err == nil {
			settings.Config.ID = existing.ID
			settings.Config.CreatedAt = existing.CreatedAt
		} else if err != gorm.ErrRecordNotFound {
			return err
		}
		settings.Config.ID = existing.ID
		if err := tx.Save(&settings.Config).Error; err != nil {
			return err
		}
		if err := deleteProductionForumBaselinesOutside(tx, productionID, routedTaskTypeIDs(settings.Routes)); err != nil {
			return err
		}
		if err := deleteProductionForumChildren(tx, productionID); err != nil {
			return err
		}
		for i := range settings.Routes {
			settings.Routes[i].ID = 0
			settings.Routes[i].ProductionID = productionID
			if err := tx.Create(&settings.Routes[i]).Error; err != nil {
				return err
			}
		}
		for i := range settings.StatusRoles {
			settings.StatusRoles[i].ID = 0
			settings.StatusRoles[i].ProductionID = productionID
			if err := tx.Create(&settings.StatusRoles[i]).Error; err != nil {
				return err
			}
		}
		for i := range settings.Tags {
			settings.Tags[i].ID = 0
			settings.Tags[i].ProductionID = productionID
			if err := tx.Create(&settings.Tags[i]).Error; err != nil {
				return err
			}
		}
		if _, err := RequeueFailedForumThreadCreations(tx, productionID, settings.Routes); err != nil {
			return err
		}
		return clearUnroutedTaskTypeAlerts(tx, productionID, routedTaskTypeIDs(settings.Routes))
	})
}

// clearUnroutedTaskTypeAlerts drops the "owner was told" markers of the Task
// Types that are routed now, so a route that is removed again later alerts
// once more. A schema without the settings table has no marker to drop.
func clearUnroutedTaskTypeAlerts(tx *gorm.DB, productionID string, taskTypeIDs []string) error {
	if len(taskTypeIDs) == 0 || !tx.Migrator().HasTable(&Setting{}) {
		return nil
	}
	keys := make([]string, 0, len(taskTypeIDs))
	for _, taskTypeID := range taskTypeIDs {
		keys = append(keys, UnroutedTaskTypeAlertKey(productionID, taskTypeID))
	}
	return tx.Where("key IN ?", keys).Delete(&Setting{}).Error
}

func deleteProductionForumChildren(tx *gorm.DB, productionID string) error {
	for _, table := range []any{&ProductionForumRoute{}, &ProductionForumStatusRole{}, &ProductionForumTag{}} {
		if err := tx.Where("production_id = ?", productionID).Delete(table).Error; err != nil {
			return err
		}
	}
	return nil
}

func routedTaskTypeIDs(routes []ProductionForumRoute) []string {
	ids := make([]string, 0, len(routes))
	for _, route := range routes {
		ids = append(ids, route.TaskTypeID)
	}
	return ids
}

// deleteProductionForumBaselinesOutside drops the baseline and ledger rows of
// Task Types that are no longer routed. Rows of still-routed Task Types are
// kept: they carry the threads already posted and must not be recreated.
func deleteProductionForumBaselinesOutside(tx *gorm.DB, productionID string, keep []string) error {
	baselines := tx.Where("project_id = ?", productionID)
	tasks := tx.Where("project_id = ?", productionID)
	if len(keep) > 0 {
		baselines = baselines.Where("task_type_id NOT IN ?", keep)
		tasks = tasks.Where("task_type_id NOT IN ?", keep)
	}
	if err := baselines.Delete(&ForumBaseline{}).Error; err != nil {
		return err
	}
	return tasks.Delete(&ForumTask{}).Error
}

// deleteProductionForumLedger removes a Production's forum ledger rows.
// Outbox and transition rows key by task_id, so this production's task IDs
// are collected while the task ledger still exists.
func deleteProductionForumLedger(tx *gorm.DB, productionID string) error {
	var taskIDs []string
	if tx.Migrator().HasTable(&ForumTask{}) {
		if err := tx.Model(&ForumTask{}).Where("project_id = ?", productionID).Pluck("task_id", &taskIDs).Error; err != nil {
			return err
		}
	}
	for _, taskKeyed := range []any{&ForumOutbox{}, &ForumTransition{}} {
		if len(taskIDs) == 0 {
			break
		}
		if !tx.Migrator().HasTable(taskKeyed) {
			continue
		}
		if err := tx.Where("task_id IN ?", taskIDs).Delete(taskKeyed).Error; err != nil {
			return err
		}
	}
	for _, projectKeyed := range []any{&ForumTask{}, &ForumBaseline{}} {
		if !tx.Migrator().HasTable(projectKeyed) {
			continue
		}
		if err := tx.Where("project_id = ?", productionID).Delete(projectKeyed).Error; err != nil {
			return err
		}
	}
	if tx.Migrator().HasTable(&Setting{}) {
		if err := tx.Where("key = ?", SettingForumProductionLastPollPrefix+productionID).Delete(&Setting{}).Error; err != nil {
			return err
		}
	}
	return nil
}

// DeleteProductionForumSettings removes a Production's forum configuration and
// its baseline/ledger rows, so a re-added configuration starts from scratch.
func DeleteProductionForumSettings(db *gorm.DB, productionID string) error {
	if db == nil || strings.TrimSpace(productionID) == "" {
		return gorm.ErrInvalidData
	}
	productionID = strings.TrimSpace(productionID)
	return db.Transaction(func(tx *gorm.DB) error {
		if err := deleteProductionForumBaselinesOutside(tx, productionID, nil); err != nil {
			return err
		}
		if err := deleteProductionForumChildren(tx, productionID); err != nil {
			return err
		}
		return tx.Where("production_id = ?", productionID).Delete(&ProductionForumConfig{}).Error
	})
}
