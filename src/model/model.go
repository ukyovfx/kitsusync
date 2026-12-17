package model

import (
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/gookit/slog"
	"gorm.io/gorm"
)

type AuditLog struct {
	ID                 uint      `gorm:"primaryKey"`
	CreatedAt          time.Time `gorm:"index"`
	TaskID             string    `gorm:"index"`
	ProjectID          string    `gorm:"index"`
	ProjectName        string
	GuildID            string `gorm:"index"`
	EntityName         string
	TaskType           string
	OldStatus          string
	NewStatus          string
	DiscordMsgID       string
	PreviousMsgID      string
	WebhookURL         string
	PreviousWebhookURL string
	Success            bool
	ErrorMessage       string
	RetryCount         int
	ActorKind          string
	ActorID            string
	ActorName          string
}

const (
	AuditActorHuman   = "human"
	AuditActorSystem  = "system"
	AuditActorUnknown = "unknown"
)

func WriteAuditLog(db *gorm.DB, log AuditLog) {
	if db == nil {
		return
	}
	// Webhook URLs are credentials. Audit evidence keeps the outcome and
	// destination IDs, never the secret-bearing URL itself.
	log.WebhookURL = ""
	log.PreviousWebhookURL = ""
	if err := db.Create(&log).Error; err != nil {
		slog.Warn("WriteAuditLog failed",
			"err", err,
			"task_id", log.TaskID,
			"project_id", log.ProjectID,
			"guild_id", log.GuildID,
			"new_status", log.NewStatus,
			"actor_kind", log.ActorKind,
		)
	}
}

func ListAuditLogs(db *gorm.DB, limit int) []AuditLog {
	var logs []AuditLog
	db.Order("created_at desc").Limit(limit).Find(&logs)
	return logs
}

func CountAuditLogs(db *gorm.DB) int64 {
	if db == nil {
		return 0
	}
	var count int64
	db.Model(&AuditLog{}).Count(&count)
	return count
}

type AuditHealth string

const (
	AuditHealthNormal      AuditHealth = "normal"
	AuditHealthNeedsReview AuditHealth = "needs_review"
	AuditHealthAbnormal    AuditHealth = "abnormal"
	AuditHealthNoRecords   AuditHealth = "no_records"
)

// RecentAuditHealth summarizes persisted audit outcomes in the canonical
// recent window. Severity is evaluated across all events.
func RecentAuditHealth(db *gorm.DB, now time.Time) AuditHealth {
	if db == nil {
		return AuditHealthNoRecords
	}
	var logs []AuditLog
	if err := db.Where("created_at >= ?", now.Add(-24*time.Hour)).Find(&logs).Error; err != nil || len(logs) == 0 {
		return AuditHealthNoRecords
	}
	health := AuditHealthNoRecords
	for _, log := range logs {
		text := strings.ToLower(strings.Join([]string{log.ErrorMessage, log.OldStatus, log.NewStatus, log.EntityName}, " "))
		if !log.Success || strings.Contains(text, "failure") || strings.Contains(text, "failed") || strings.Contains(text, "error") {
			return AuditHealthAbnormal
		}
		if log.RetryCount > 0 || strings.Contains(text, "warning") || strings.Contains(text, "retry") || strings.Contains(text, "partial") || strings.Contains(text, "degraded") {
			health = AuditHealthNeedsReview
			continue
		}
		if log.Success && health == AuditHealthNoRecords {
			health = AuditHealthNormal
		}
	}
	return health
}

func PurgeOldAuditLogs(db *gorm.DB, keepDays int) int64 {
	cutoff := time.Now().AddDate(0, 0, -keepDays)
	return db.Where("created_at < ?", cutoff).Delete(&AuditLog{}).RowsAffected
}

type Task struct {
	ID            uint `gorm:"primaryKey"`
	CreatedAt     time.Time
	UpdatedAt     time.Time
	DeletedAt     gorm.DeletedAt `gorm:"index"`
	TaskID        string         `gorm:"index"`
	TaskUpdatedAt string
	TaskStatus    string `gorm:"index"`
	// LastObservedStatus and PreviousObservedStatus retain the actual Kitsu
	// status sequence independently from delivery state. TaskStatus remains the
	// last successfully handled status so transient delivery failures retry.
	LastObservedStatus        string `gorm:"index"`
	PreviousObservedStatus    string
	CommentID                 string
	CommentUpdatedAt          string
	DiscordMessageID          string
	WebhookURL                string
	DiscordThreadID           string
	DeliveredTaskUpdatedAt    string
	DeliveredTaskStatus       string
	DeliveredCommentID        string
	DeliveredCommentUpdatedAt string
	// ProductionID and EntityName let the digest and cards work from the
	// observation table alone: tasks silently accepted by the initial
	// checkpoint never enter the delivery ledger, so membership cannot be
	// derived from it. StatusChangedAt records when the observed status last
	// changed (Kitsu updated_at of that transition), which is the completion
	// time for DONE tasks.
	ProductionID    string `gorm:"index"`
	EntityName      string
	StatusChangedAt time.Time
}

type Project struct {
	ID                 uint   `gorm:"primaryKey"`
	KitsuProjectID     string `gorm:"uniqueIndex"`
	Name               string
	ProjectType        string
	DiscordGuildID     string `gorm:"index"`
	DiscordCategoryID  string
	Language           string
	StorageURL         string
	ValidationOnly     bool   `gorm:"index"`
	ValidationDataJSON string `gorm:"type:text"`
	ReadOnlyPreview    bool   `gorm:"-"`
}

// ValidationKitsuData is read-only Kitsu metadata captured for an isolated
// validation profile. It deliberately contains no Discord identifiers.
type ValidationKitsuData struct {
	TaskTypes    []ValidationTaskType `json:"task_types,omitempty"`
	Participants []ValidationPerson   `json:"participants,omitempty"`
}

type ValidationTaskType struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type ValidationPerson struct {
	ID       string `json:"id"`
	FullName string `json:"full_name"`
	Email    string `json:"email,omitempty"`
}

func (p Project) ValidationData() ValidationKitsuData {
	var data ValidationKitsuData
	if strings.TrimSpace(p.ValidationDataJSON) == "" {
		return data
	}
	if err := json.Unmarshal([]byte(p.ValidationDataJSON), &data); err != nil {
		return ValidationKitsuData{}
	}
	return data
}

func IsValidationOnlyProject(db *gorm.DB, kitsuProjectID string) bool {
	var project Project
	if db == nil || db.Where("kitsu_project_id = ?", strings.TrimSpace(kitsuProjectID)).First(&project).Error != nil {
		return false
	}
	return project.ValidationOnly
}

type ProjectWebhook struct {
	ID               uint   `gorm:"primaryKey"`
	KitsuProjectID   string `gorm:"index"`
	ChannelName      string
	TaskType         string
	WebhookURL       string
	DiscordChannelID string
}

// ProductionChannelMapping is the stable-ID mapping for the current
// Production -> Discord Guild -> Kitsu Task Type channel model. Display names
// are retained as metadata; routing must use the IDs.
type ProductionChannelMapping struct {
	ID             uint   `gorm:"primaryKey"`
	ProductionID   string `gorm:"not null;uniqueIndex:idx_production_task_channel"`
	GuildID        string `gorm:"not null;index"`
	TaskTypeID     string `gorm:"not null;uniqueIndex:idx_production_task_channel"`
	TaskTypeName   string
	ChannelID      string `gorm:"not null;index"`
	ChannelName    string
	Active         bool
	MigrationState string `gorm:"not null;default:'current'"`
	OperationID    string `gorm:"index"`
	State          string `gorm:"not null;default:'current'"`
	LastError      string
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

const (
	ChannelMappingStateCurrent        = "current"
	ChannelMappingStatePending        = "pending"
	ChannelMappingStatePartial        = "partial"
	ChannelMappingStateReviewRequired = "review_required"
)

func ListProductionChannelMappings(db *gorm.DB, productionID string) []ProductionChannelMapping {
	var rows []ProductionChannelMapping
	if db == nil {
		return rows
	}
	db.Where("production_id = ?", strings.TrimSpace(productionID)).Order("task_type_id asc").Find(&rows)
	return rows
}

// SavePendingProductionChannelMapping records a verified Discord result before
// the complete channel plan is ready. Pending rows are deliberately inactive;
// they make retries and manual recovery possible without enabling partial
// notification routing.
func SavePendingProductionChannelMapping(db *gorm.DB, mapping ProductionChannelMapping) error {
	if db == nil || strings.TrimSpace(mapping.ProductionID) == "" || strings.TrimSpace(mapping.GuildID) == "" || strings.TrimSpace(mapping.TaskTypeID) == "" || strings.TrimSpace(mapping.ChannelID) == "" {
		return gorm.ErrInvalidData
	}
	mapping.Active = false
	mapping.State = ChannelMappingStatePending
	mapping.MigrationState = ChannelMappingStatePending
	var existing ProductionChannelMapping
	if err := db.Where("production_id = ? AND task_type_id = ?", mapping.ProductionID, mapping.TaskTypeID).First(&existing).Error; err == nil {
		mapping.ID = existing.ID
		mapping.CreatedAt = existing.CreatedAt
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	return db.Save(&mapping).Error
}

// ProductionNotificationConfig is the explicit opt-in boundary for the
// production-scoped notification router. ProductionName is display metadata;
// ProductionID is the only routing identity.
type ProductionNotificationConfig struct {
	ID             uint   `gorm:"primaryKey"`
	ProductionID   string `gorm:"uniqueIndex;not null"`
	ProductionName string
	Enabled        bool
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

type ProductionNotificationRoute struct {
	ID                     uint   `gorm:"primaryKey"`
	ProductionID           string `gorm:"index;not null;uniqueIndex:idx_production_task_type"`
	TaskTypeID             string `gorm:"not null;uniqueIndex:idx_production_task_type"`
	TaskTypeName           string
	DestinationKind        string `gorm:"not null;default:channel;index"`
	DestinationWebhookID   uint
	DestinationChannelID   string
	DestinationChannelName string
	CreatedAt              time.Time
	UpdatedAt              time.Time
}

type NotificationRoutingDiagnosis struct {
	ID           uint      `gorm:"primaryKey"`
	CreatedAt    time.Time `gorm:"index;index:idx_notification_routing_diagnoses_prod_created,priority:2"`
	TaskID       string    `gorm:"index"`
	ProductionID string    `gorm:"index;index:idx_notification_routing_diagnoses_prod_created,priority:1"`
	TaskTypeID   string    `gorm:"index"`
	Reason       string
	Detail       string
}

func FindProductionNotificationConfig(db *gorm.DB, productionID string) *ProductionNotificationConfig {
	if db == nil || strings.TrimSpace(productionID) == "" {
		return nil
	}
	var row ProductionNotificationConfig
	if err := db.Where("production_id = ?", strings.TrimSpace(productionID)).First(&row).Error; err != nil {
		return nil
	}
	return &row
}

func ListProductionNotificationRoutes(db *gorm.DB, productionID string) []ProductionNotificationRoute {
	var rows []ProductionNotificationRoute
	if db == nil {
		return rows
	}
	db.Where("production_id = ?", strings.TrimSpace(productionID)).Order("id asc").Find(&rows)
	return rows
}

// DeleteProductionOperationalState removes current routing state owned by a
// KitsuSync Production connection. Audit history is intentionally retained.
func DeleteProductionOperationalState(db *gorm.DB, productionID string) error {
	if db == nil || strings.TrimSpace(productionID) == "" {
		return gorm.ErrInvalidData
	}
	productionID = strings.TrimSpace(productionID)
	// Forum ledger rows survive keyed by project/task, not production_id, so
	// they must be removed explicitly with the routing state.
	if err := deleteProductionForumLedger(db, productionID); err != nil {
		return err
	}
	for _, table := range []interface{}{
		&ProductionNotificationRoute{},
		&ProductionNotificationConfig{},
		&ProductionChannelMapping{},
		&ProductionForumRoute{},
		&ProductionForumStatusRole{},
		&ProductionForumTag{},
		&ProductionForumConfig{},
		&ManagedChannelDeletion{},
	} {
		if !db.Migrator().HasTable(table) {
			continue
		}
		if err := db.Where("production_id = ?", productionID).Delete(table).Error; err != nil {
			return err
		}
	}
	if db.Migrator().HasTable(&ProductionNotificationWriteLock{}) {
		if err := db.Where("production_id = ?", productionID).Delete(&ProductionNotificationWriteLock{}).Error; err != nil {
			return err
		}
	}
	return nil
}

// HasProductionOperationalState reports whether a Production has any local
// routing state without requiring a connected Project row.
func HasProductionOperationalState(db *gorm.DB, productionID string) bool {
	if db == nil || strings.TrimSpace(productionID) == "" {
		return false
	}
	productionID = strings.TrimSpace(productionID)
	var count int64
	for _, table := range []interface{}{
		&ProductionNotificationRoute{},
		&ProductionNotificationConfig{},
		&ProductionChannelMapping{},
		&ProductionForumConfig{},
		&ProductionForumRoute{},
		&ProductionForumStatusRole{},
		&ProductionForumTag{},
	} {
		if !db.Migrator().HasTable(table) {
			continue
		}
		if err := db.Model(table).Where("production_id = ?", productionID).Count(&count).Error; err == nil && count > 0 {
			return true
		}
	}
	return false
}

func RecordNotificationRoutingDiagnosis(db *gorm.DB, diagnosis NotificationRoutingDiagnosis) {
	if db != nil {
		db.Create(&diagnosis)
	}
}

func ListNotificationRoutingDiagnoses(db *gorm.DB, productionID string, limit int) []NotificationRoutingDiagnosis {
	var rows []NotificationRoutingDiagnosis
	if db == nil {
		return rows
	}
	query := db.Where("production_id = ?", strings.TrimSpace(productionID)).Order("created_at desc")
	if limit > 0 {
		query = query.Limit(limit)
	}
	query.Find(&rows)
	return rows
}

func CreateProject(db *gorm.DB, kitsuProjectID, name, projectType, guildID, categoryID, language string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if FindProjectByKitsuID(tx, kitsuProjectID) != nil {
			return errors.New("project is already connected")
		}
		if err := DeleteProductionOperationalState(tx, kitsuProjectID); err != nil {
			return err
		}
		return tx.Create(&Project{
			KitsuProjectID:    kitsuProjectID,
			Name:              name,
			ProjectType:       projectType,
			DiscordGuildID:    guildID,
			DiscordCategoryID: categoryID,
			Language:          language,
		}).Error
	})
}

func UpdateProjectGuildID(db *gorm.DB, kitsuProjectID, guildID string) error {
	return db.Model(&Project{}).Where("kitsu_project_id = ?", kitsuProjectID).Update("discord_guild_id", guildID).Error
}

func UpdateProjectCategoryID(db *gorm.DB, kitsuProjectID, categoryID string) error {
	return db.Model(&Project{}).Where("kitsu_project_id = ?", kitsuProjectID).Update("discord_category_id", categoryID).Error
}

func ResolveProjectGuildID(db *gorm.DB, kitsuProjectID, fallbackGuildID string) string {
	if p := FindProjectByKitsuID(db, kitsuProjectID); p != nil && strings.TrimSpace(p.DiscordGuildID) != "" {
		return strings.TrimSpace(p.DiscordGuildID)
	}
	return strings.TrimSpace(fallbackGuildID)
}

// SeedProjectGuildFallback copies legacy global guild ID into existing projects
// that do not have project-scoped guild IDs yet.
func SeedProjectGuildFallback(db *gorm.DB, fallbackGuildID string) {
	fallbackGuildID = strings.TrimSpace(fallbackGuildID)
	if fallbackGuildID == "" || db == nil {
		return
	}
	_ = db.Model(&Project{}).
		Where("discord_guild_id = '' OR discord_guild_id IS NULL").
		Update("discord_guild_id", fallbackGuildID).Error
}

func FindProjectByKitsuID(db *gorm.DB, kitsuProjectID string) *Project {
	var p Project
	if err := db.Where("kitsu_project_id = ?", kitsuProjectID).First(&p).Error; err != nil {
		return nil
	}
	return &p
}

func CreateProjectWebhook(db *gorm.DB, kitsuProjectID, channelName, taskType, webhookURL, channelID string) error {
	return db.Create(&ProjectWebhook{
		KitsuProjectID:   kitsuProjectID,
		ChannelName:      channelName,
		TaskType:         taskType,
		WebhookURL:       webhookURL,
		DiscordChannelID: channelID,
	}).Error
}

func ListProjectWebhooks(db *gorm.DB, kitsuProjectID string) []ProjectWebhook {
	var rows []ProjectWebhook
	db.Where("kitsu_project_id = ?", kitsuProjectID).Order("id asc").Find(&rows)
	return rows
}

func FindProjectWebhookByID(db *gorm.DB, id uint) *ProjectWebhook {
	var wh ProjectWebhook
	if err := db.First(&wh, id).Error; err != nil {
		return nil
	}
	return &wh
}

var (
	webhookURLEncrypt func(string) (string, error)
	webhookURLDecrypt func(string) (string, error)
)

// RegisterWebhookURLCrypto wires runtime secret encryption/decryption for
// ProjectWebhook.WebhookURL without introducing a model->setup import cycle.
func RegisterWebhookURLCrypto(encrypt, decrypt func(string) (string, error)) {
	webhookURLEncrypt = encrypt
	webhookURLDecrypt = decrypt
}

func encryptProjectWebhookURL(raw string) (string, error) {
	if raw == "" || strings.HasPrefix(raw, "v1:") || webhookURLEncrypt == nil {
		return raw, nil
	}
	return webhookURLEncrypt(raw)
}

func (w *ProjectWebhook) BeforeSave(_ *gorm.DB) error {
	enc, err := encryptProjectWebhookURL(w.WebhookURL)
	if err != nil {
		return err
	}
	w.WebhookURL = enc
	return nil
}

func (w *ProjectWebhook) AfterFind(_ *gorm.DB) error {
	if !strings.HasPrefix(w.WebhookURL, "v1:") || webhookURLDecrypt == nil {
		return nil
	}
	dec, err := webhookURLDecrypt(w.WebhookURL)
	if err != nil {
		slog.Warn("ProjectWebhook decrypt failed", "id", w.ID, "error_class", "webhook_decrypt_failed")
		w.WebhookURL = ""
		return nil
	}
	w.WebhookURL = dec
	return nil
}

// UpdateProjectWebhookURL replaces the webhook URL for an existing ProjectWebhook record.
// Used by the reconnect flow when a stale/broken webhook is replaced with a new one.
func UpdateProjectWebhookURL(db *gorm.DB, id uint, newURL string) error {
	stored, err := encryptProjectWebhookURL(newURL)
	if err != nil {
		return err
	}
	return db.Model(&ProjectWebhook{}).Where("id = ?", id).Update("webhook_url", stored).Error
}

func ListProjects(db *gorm.DB) []Project {
	var rows []Project
	db.Order("name asc").Find(&rows)
	return rows
}

// ListAllProjectWebhooks returns every webhook row across all projects.
func ListAllProjectWebhooks(db *gorm.DB) []ProjectWebhook {
	var rows []ProjectWebhook
	db.Order("kitsu_project_id asc, id asc").Find(&rows)
	return rows
}

// FindChannelNameByWebhookURL returns the channel name associated with the given webhook URL.
func FindChannelNameByWebhookURL(db *gorm.DB, webhookURL string) string {
	if db == nil || webhookURL == "" {
		return ""
	}
	for _, wh := range ListAllProjectWebhooks(db) {
		if wh.WebhookURL == webhookURL {
			return wh.ChannelName
		}
	}
	return ""
}

type UserMap struct {
	ID                 uint   `gorm:"primaryKey"`
	KitsuID            string `gorm:"index"`
	KitsuName          string `gorm:"index"`
	KitsuEmail         string
	DiscordGuildID     string `gorm:"index"`
	DiscordID          string
	DiscordDisplayName string
}

type CheckerMap struct {
	ID                uint   `gorm:"primaryKey"`
	TaskTypeID        string `gorm:"index"`
	TaskType          string `gorm:"index"`
	KitsuName         string
	KitsuEmail        string `gorm:"index"`
	DiscordID         string
	OverrideDiscordID string
}

type Setting struct {
	Key   string `gorm:"primaryKey"`
	Value string
}

// AdminSession stores only the server-side session identity and lifetime.
// The opaque browser token is stored as a digest; Kitsu access tokens are
// intentionally never persisted in this table.
type AdminSession struct {
	ID           uint   `gorm:"primaryKey"`
	TokenHash    string `gorm:"uniqueIndex;not null"`
	Email        string
	Role         string
	Expiry       time.Time `gorm:"index"`
	BotEditUntil time.Time
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

func ListUserMap(db *gorm.DB) []UserMap {
	var rows []UserMap
	db.Order("kitsu_name asc").Find(&rows)
	return rows
}

func FindUserMapByID(db *gorm.DB, id uint) *UserMap {
	var u UserMap
	if err := db.First(&u, id).Error; err != nil {
		return nil
	}
	return &u
}

func FindProjectUserMapByID(db *gorm.DB, id uint) *ProjectUserMap {
	var row ProjectUserMap
	if err := db.First(&row, id).Error; err != nil {
		return nil
	}
	return &row
}

func UpdateUserMap(db *gorm.DB, id uint, kitsuName, kitsuEmail, discordID string) error {
	if db == nil {
		return errors.New("database is nil")
	}
	return db.Model(&UserMap{}).Where("id = ?", id).Updates(map[string]interface{}{
		"kitsu_name":  kitsuName,
		"kitsu_email": kitsuEmail,
		"discord_id":  discordID,
	}).Error
}

func UpdateUserMapDisplayName(db *gorm.DB, id uint, displayName string) error {
	if db == nil {
		return errors.New("database is nil")
	}
	return db.Model(&UserMap{}).Where("id = ?", id).Update("discord_display_name", strings.TrimSpace(displayName)).Error
}

// UpdateUserMapDiscordIdentity refreshes both the guild ID and display name
// cached on a UserMap row from a live guild member read.
func UpdateUserMapDiscordIdentity(db *gorm.DB, id uint, guildID, displayName string) error {
	if db == nil {
		return errors.New("database is nil")
	}
	return db.Model(&UserMap{}).Where("id = ?", id).Updates(map[string]interface{}{
		"discord_guild_id":     strings.TrimSpace(guildID),
		"discord_display_name": strings.TrimSpace(displayName),
	}).Error
}

func UpsertUserMapWithIdentity(db *gorm.DB, kitsuID, kitsuName, kitsuEmail, discordGuildID, discordID, displayName string) (*UserMap, error) {
	if db == nil {
		return nil, errors.New("database is nil")
	}
	var user UserMap
	query := db
	if strings.TrimSpace(kitsuID) != "" {
		query = query.Where("kitsu_id = ?", strings.TrimSpace(kitsuID))
	} else if strings.TrimSpace(kitsuEmail) != "" {
		query = query.Where("kitsu_email = ?", strings.TrimSpace(kitsuEmail))
	} else {
		query = query.Where("kitsu_name = ?", strings.TrimSpace(kitsuName))
	}
	if err := query.First(&user).Error; err != nil {
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, err
		}
		user = UserMap{}
	}
	user.KitsuID = strings.TrimSpace(kitsuID)
	user.KitsuName = strings.TrimSpace(kitsuName)
	user.KitsuEmail = strings.TrimSpace(kitsuEmail)
	user.DiscordGuildID = strings.TrimSpace(discordGuildID)
	user.DiscordID = strings.TrimSpace(discordID)
	user.DiscordDisplayName = strings.TrimSpace(displayName)
	if user.ID == 0 {
		if err := db.Create(&user).Error; err != nil {
			return nil, err
		}
	} else {
		if err := db.Save(&user).Error; err != nil {
			return nil, err
		}
	}
	return &user, nil
}

func DeleteUserMapByID(db *gorm.DB, id uint) {
	db.Delete(&UserMap{}, id)
}

func UpdateProjectUserMap(db *gorm.DB, id uint, kitsuName, kitsuEmail, discordUserID string) {
	db.Model(&ProjectUserMap{}).Where("id = ?", id).Updates(map[string]interface{}{
		"kitsu_name":      kitsuName,
		"kitsu_email":     kitsuEmail,
		"discord_user_id": discordUserID,
	})
}

func DeleteProjectUserMapByID(db *gorm.DB, id uint) {
	db.Delete(&ProjectUserMap{}, id)
}

func FindDiscordIDByKitsuNameOrEmail(db *gorm.DB, kitsuName, kitsuEmail string) string {
	var u UserMap
	if kitsuEmail != "" {
		if err := db.Where("kitsu_email = ?", kitsuEmail).First(&u).Error; err == nil {
			if kitsuName != "" && u.KitsuName != kitsuName {
				db.Model(&u).Update("kitsu_name", kitsuName)
			}
			return u.DiscordID
		}
	}
	if err := db.Where("kitsu_name = ?", kitsuName).First(&u).Error; err == nil {
		return u.DiscordID
	}
	return ""
}

func UpsertUserMap(db *gorm.DB, kitsuName, discordID string) {
	UpsertUserMapWithEmail(db, kitsuName, "", discordID)
}

func UpsertUserMapWithEmail(db *gorm.DB, kitsuName, kitsuEmail, discordID string) {
	var u UserMap
	found := false
	if kitsuEmail != "" {
		if err := db.Where("kitsu_email = ?", kitsuEmail).First(&u).Error; err == nil {
			found = true
		}
	}
	if !found {
		if err := db.Where("kitsu_name = ?", kitsuName).First(&u).Error; err == nil {
			found = true
		}
	}
	if found {
		u.KitsuName = kitsuName
		if kitsuEmail != "" {
			u.KitsuEmail = kitsuEmail
		}
		u.DiscordID = discordID
		db.Save(&u)
		return
	}
	db.Create(&UserMap{KitsuName: kitsuName, KitsuEmail: kitsuEmail, DiscordID: discordID})
}

func ListCheckerMap(db *gorm.DB) []CheckerMap {
	var rows []CheckerMap
	db.Order("task_type asc").Find(&rows)
	return rows
}

func FindCheckersByTaskType(db *gorm.DB, taskType string) []string {
	var rows []CheckerMap
	db.Where("task_type = ?", taskType).Find(&rows)
	return resolveCheckerMapDiscordIDs(db, rows)
}

// FindCheckersByTaskTypeID prefers exact stable Task Type ID rows and falls
// back to the legacy display-name key only when no ID-backed rows exist.
func FindCheckersByTaskTypeID(db *gorm.DB, taskTypeID, taskTypeName string) []string {
	var rows []CheckerMap
	taskTypeID = strings.TrimSpace(taskTypeID)
	if taskTypeID != "" {
		if err := db.Where("task_type_id = ?", taskTypeID).Find(&rows).Error; err != nil {
			return nil
		}
		if len(rows) > 0 {
			return resolveCheckerMapDiscordIDs(db, rows)
		}
	}
	return FindCheckersByTaskType(db, taskTypeName)
}

func resolveCheckerMapDiscordIDs(db *gorm.DB, rows []CheckerMap) []string {
	ids := make([]string, 0, len(rows))
	seen := map[string]bool{}
	for _, c := range rows {
		discordID := ResolveCheckerDiscordID(db, c)
		if discordID == "" || seen[discordID] {
			continue
		}
		seen[discordID] = true
		ids = append(ids, discordID)
	}
	return ids
}

func ResolveCheckerDiscordID(db *gorm.DB, row CheckerMap) string {
	if strings.TrimSpace(row.OverrideDiscordID) != "" {
		return strings.TrimSpace(row.OverrideDiscordID)
	}
	if row.KitsuName != "" || row.KitsuEmail != "" {
		if resolved := FindDiscordIDByKitsuNameOrEmail(db, row.KitsuName, row.KitsuEmail); resolved != "" {
			return resolved
		}
	}
	return strings.TrimSpace(row.DiscordID)
}

func AddCheckerMap(db *gorm.DB, taskType, discordID string) {
	AddCheckerMapWithTaskTypeID(db, "", taskType, discordID)
}

func AddCheckerMapWithTaskTypeID(db *gorm.DB, taskTypeID, taskType, discordID string) {
	var c CheckerMap
	if err := db.Where("task_type = ? AND discord_id = ?", taskType, discordID).First(&c).Error; err != nil {
		db.Create(&CheckerMap{TaskTypeID: strings.TrimSpace(taskTypeID), TaskType: taskType, DiscordID: discordID})
	} else if strings.TrimSpace(taskTypeID) != "" {
		db.Model(&c).Update("task_type_id", strings.TrimSpace(taskTypeID))
	}
}

func UpdateCheckerMapWithOverride(db *gorm.DB, id uint, taskType, kitsuName, kitsuEmail, overrideDiscordID string) {
	UpdateCheckerMapWithOverrideAndTaskTypeID(db, id, "", taskType, kitsuName, kitsuEmail, overrideDiscordID)
}

func UpdateCheckerMapWithOverrideAndTaskTypeID(db *gorm.DB, id uint, taskTypeID, taskType, kitsuName, kitsuEmail, overrideDiscordID string) {
	if strings.TrimSpace(taskType) == "" || strings.TrimSpace(kitsuName) == "" {
		return
	}
	discordID := FindDiscordIDByKitsuNameOrEmail(db, kitsuName, kitsuEmail)
	overrideDiscordID = strings.TrimSpace(overrideDiscordID)
	updates := map[string]interface{}{
		"task_type":           taskType,
		"kitsu_name":          kitsuName,
		"kitsu_email":         kitsuEmail,
		"discord_id":          discordID,
		"override_discord_id": overrideDiscordID,
	}
	if strings.TrimSpace(taskTypeID) != "" {
		updates["task_type_id"] = strings.TrimSpace(taskTypeID)
	}
	db.Model(&CheckerMap{}).Where("id = ?", id).Updates(updates)
}

func DeleteCheckerEntryByID(db *gorm.DB, id uint) {
	db.Delete(&CheckerMap{}, id)
}

// ProjectUserMap stores project-scoped Kitsu → Discord user mappings.
// Falls back to the global UserMap when no project-scoped entry exists.
type ProjectUserMap struct {
	ID            uint   `gorm:"primaryKey"`
	ProjectID     uint   `gorm:"uniqueIndex:idx_projusermap;not null"`
	KitsuName     string `gorm:"uniqueIndex:idx_projusermap"`
	KitsuEmail    string `gorm:"index"`
	DiscordUserID string
	CreatedAt     time.Time
}

// ProjectCheckerMap stores project-scoped task type → Discord reviewer mappings.
// Falls back to the global CheckerMap when no project-scoped entry exists.
type ProjectCheckerMap struct {
	ID                uint   `gorm:"primaryKey"`
	ProjectID         uint   `gorm:"uniqueIndex:idx_projcheckermap;not null"`
	TaskTypeID        string `gorm:"index"`
	TaskType          string `gorm:"uniqueIndex:idx_projcheckermap;not null"`
	KitsuName         string
	KitsuEmail        string
	DiscordUserID     string
	OverrideDiscordID string
	CreatedAt         time.Time
}

// ProjectSetting stores per-project key-value settings.
type ProjectSetting struct {
	ID        uint   `gorm:"primaryKey"`
	ProjectID uint   `gorm:"uniqueIndex:idx_projsetting;not null"`
	Key       string `gorm:"uniqueIndex:idx_projsetting;not null"`
	Value     string
	CreatedAt time.Time
}

// GetUserMapForProject resolves a Kitsu user to a Discord ID.
// Checks the project-scoped mapping first, then falls back to the global UserMap.
func GetUserMapForProject(db *gorm.DB, kitsuProjectID, kitsuName, kitsuEmail string) string {
	return GetUserMapForProjectWithIdentity(db, kitsuProjectID, "", kitsuName, kitsuEmail)
}

// GetUserMapForProjectWithIdentity resolves a Kitsu user to a Discord ID.
// Stable Person IDs are authoritative. Name/email fallback is allowed only
// when exactly one matching row has no stable ID; conflicting or ambiguous
// stable identities fail closed. Legacy project-scoped rows are considered
// only when no global row conflicts with the supplied identity.
func GetUserMapForProjectWithIdentity(db *gorm.DB, kitsuProjectID, kitsuPersonID, kitsuName, kitsuEmail string) string {
	if db == nil {
		return ""
	}
	project := FindProjectByKitsuID(db, kitsuProjectID)
	kitsuPersonID = strings.TrimSpace(kitsuPersonID)
	kitsuName = strings.TrimSpace(kitsuName)
	kitsuEmail = strings.TrimSpace(kitsuEmail)
	if kitsuPersonID != "" {
		var exact []UserMap
		if err := db.Where("kitsu_id = ?", kitsuPersonID).Order("id asc").Find(&exact).Error; err != nil {
			return ""
		}
		if len(exact) == 1 {
			return strings.TrimSpace(exact[0].DiscordID)
		}
		if len(exact) > 1 {
			return ""
		}
	}
	globalQuery := db.Model(&UserMap{})
	conditions := make([]string, 0, 2)
	args := make([]any, 0, 2)
	if kitsuEmail != "" {
		conditions = append(conditions, "kitsu_email = ?")
		args = append(args, kitsuEmail)
	}
	if kitsuName != "" {
		conditions = append(conditions, "kitsu_name = ?")
		args = append(args, kitsuName)
	}
	var globalRows []UserMap
	if len(conditions) > 0 {
		if err := globalQuery.Where(strings.Join(conditions, " OR "), args...).Order("id asc").Find(&globalRows).Error; err != nil {
			return ""
		}
		if len(globalRows) > 0 {
			if len(globalRows) != 1 || strings.TrimSpace(globalRows[0].KitsuID) != "" {
				return ""
			}
			return strings.TrimSpace(globalRows[0].DiscordID)
		}
	}
	if project != nil {
		query := db.Model(&ProjectUserMap{}).Where("project_id = ?", project.ID)
		if len(conditions) > 0 {
			var legacyRows []ProjectUserMap
			if err := query.Where(strings.Join(conditions, " OR "), append([]any{project.ID}, args...)...).Order("id asc").Find(&legacyRows).Error; err != nil {
				return ""
			}
			if len(legacyRows) == 1 {
				return strings.TrimSpace(legacyRows[0].DiscordUserID)
			}
		}
	}
	return ""
}

// GetProjectCheckerForTaskType resolves only the Production-scoped Reviewer
// mapping for a Task Type. It returns nil when no usable Production override exists.
func GetProjectCheckerForTaskType(db *gorm.DB, kitsuProjectID, taskType string) []string {
	if p := FindProjectByKitsuID(db, kitsuProjectID); p != nil {
		var rows []ProjectCheckerMap
		db.Where("project_id = ? AND task_type = ?", p.ID, taskType).Find(&rows)
		if len(rows) > 0 {
			ids := make([]string, 0, len(rows))
			seen := map[string]bool{}
			for _, c := range rows {
				discordID := resolveProjectCheckerDiscordID(db, c)
				if discordID == "" || seen[discordID] {
					continue
				}
				seen[discordID] = true
				ids = append(ids, discordID)
			}
			if len(ids) > 0 {
				return ids
			}
		}
	}
	return nil
}

// GetProjectCheckerForTaskTypeID prefers exact stable Task Type ID rows and
// falls back to legacy name-only rows only when no exact ID row exists.
func GetProjectCheckerForTaskTypeID(db *gorm.DB, kitsuProjectID, taskTypeID, taskTypeName string) []string {
	if p := FindProjectByKitsuID(db, kitsuProjectID); p != nil {
		taskTypeID = strings.TrimSpace(taskTypeID)
		if taskTypeID != "" {
			var rows []ProjectCheckerMap
			if err := db.Where("project_id = ? AND task_type_id = ?", p.ID, taskTypeID).Find(&rows).Error; err == nil && len(rows) > 0 {
				return resolveProjectCheckerDiscordIDs(db, rows)
			}
		}
		return GetProjectCheckerForTaskType(db, kitsuProjectID, taskTypeName)
	}
	return nil
}

// GetCheckerForProject preserves the legacy Production-then-global resolution.
func GetCheckerForProject(db *gorm.DB, kitsuProjectID, taskType string) []string {
	if ids := GetProjectCheckerForTaskType(db, kitsuProjectID, taskType); len(ids) > 0 {
		return ids
	}
	return FindCheckersByTaskType(db, taskType)
}

func GetCheckerForProjectByTaskTypeID(db *gorm.DB, kitsuProjectID, taskTypeID, taskTypeName string) []string {
	if ids := GetProjectCheckerForTaskTypeID(db, kitsuProjectID, taskTypeID, taskTypeName); len(ids) > 0 {
		return ids
	}
	return FindCheckersByTaskTypeID(db, taskTypeID, taskTypeName)
}

func resolveProjectCheckerDiscordID(db *gorm.DB, row ProjectCheckerMap) string {
	if strings.TrimSpace(row.OverrideDiscordID) != "" {
		return strings.TrimSpace(row.OverrideDiscordID)
	}
	if row.KitsuName != "" || row.KitsuEmail != "" {
		if resolved := FindDiscordIDByKitsuNameOrEmail(db, row.KitsuName, row.KitsuEmail); resolved != "" {
			return resolved
		}
	}
	return strings.TrimSpace(row.DiscordUserID)
}

func resolveProjectCheckerDiscordIDs(db *gorm.DB, rows []ProjectCheckerMap) []string {
	ids := make([]string, 0, len(rows))
	seen := map[string]bool{}
	for _, row := range rows {
		discordID := resolveProjectCheckerDiscordID(db, row)
		if discordID == "" || seen[discordID] {
			continue
		}
		seen[discordID] = true
		ids = append(ids, discordID)
	}
	return ids
}

// DeleteProjectScopedData removes all project-scoped mapping rows for the given Project row ID.
// Call this before deleting the Project record itself.
func DeleteProjectScopedData(db *gorm.DB, projectRowID uint) error {
	if db == nil || projectRowID == 0 {
		return gorm.ErrInvalidData
	}
	for _, table := range []interface{}{
		&ProjectUserMap{},
		&ProjectCheckerMap{},
		&ProjectReviewerTarget{},
		&ProjectSetting{},
	} {
		if !db.Migrator().HasTable(table) {
			continue
		}
		if err := db.Where("project_id = ?", projectRowID).Delete(table).Error; err != nil {
			return err
		}
	}
	return nil
}

// ListProjectUserMaps returns all user mappings for the given project row ID.
func ListProjectUserMaps(db *gorm.DB, projectRowID uint) []ProjectUserMap {
	var rows []ProjectUserMap
	db.Where("project_id = ?", projectRowID).Order("kitsu_name").Find(&rows)
	return rows
}

// ListProjectCheckerMaps returns all checker mappings for the given project row ID.
func ListProjectCheckerMaps(db *gorm.DB, projectRowID uint) []ProjectCheckerMap {
	var rows []ProjectCheckerMap
	db.Where("project_id = ?", projectRowID).Order("task_type").Find(&rows)
	return rows
}

// UpsertProjectUserMap creates or updates a project-scoped user mapping.
func UpsertProjectUserMap(db *gorm.DB, projectRowID uint, kitsuName, kitsuEmail, discordUserID string) {
	var row ProjectUserMap
	err := db.Where("project_id = ? AND kitsu_name = ?", projectRowID, kitsuName).First(&row).Error
	if err == nil {
		db.Model(&row).Updates(map[string]interface{}{
			"kitsu_email":     kitsuEmail,
			"discord_user_id": discordUserID,
		})
		return
	}
	db.Create(&ProjectUserMap{
		ProjectID:     projectRowID,
		KitsuName:     kitsuName,
		KitsuEmail:    kitsuEmail,
		DiscordUserID: discordUserID,
	})
}

// UpsertProjectCheckerMap creates or updates a project-scoped checker mapping.
func UpsertProjectCheckerMap(db *gorm.DB, projectRowID uint, taskType, discordUserID string) {
	UpsertProjectCheckerMapWithTaskTypeID(db, projectRowID, "", taskType, discordUserID)
}

// UpsertProjectCheckerMapWithTaskTypeID stores the stable ID when available
// while retaining the Task Type name for display and legacy compatibility.
func UpsertProjectCheckerMapWithTaskTypeID(db *gorm.DB, projectRowID uint, taskTypeID, taskType, discordUserID string) {
	var row ProjectCheckerMap
	taskTypeID = strings.TrimSpace(taskTypeID)
	err := gorm.ErrRecordNotFound
	if taskTypeID != "" {
		err = db.Where("project_id = ? AND task_type_id = ?", projectRowID, taskTypeID).Order("id asc").First(&row).Error
	}
	if err != nil {
		err = db.Where("project_id = ? AND task_type = ?", projectRowID, taskType).First(&row).Error
	}
	if err == nil {
		updates := map[string]interface{}{"discord_user_id": discordUserID}
		if taskTypeID != "" {
			updates["task_type_id"] = taskTypeID
			var nameConflict ProjectCheckerMap
			if db.Where("project_id = ? AND task_type = ? AND id <> ?", projectRowID, taskType, row.ID).First(&nameConflict).Error != nil {
				updates["task_type"] = taskType
			}
		}
		db.Model(&row).Updates(updates)
		return
	}
	db.Create(&ProjectCheckerMap{
		ProjectID:     projectRowID,
		TaskTypeID:    strings.TrimSpace(taskTypeID),
		TaskType:      taskType,
		DiscordUserID: discordUserID,
	})
}

// DeleteProjectUserMapByName removes a project-scoped user mapping by Kitsu name.
func DeleteProjectUserMapByName(db *gorm.DB, projectRowID uint, kitsuName string) {
	db.Where("project_id = ? AND kitsu_name = ?", projectRowID, kitsuName).Delete(&ProjectUserMap{})
}

// DeleteProjectCheckerMapByTaskType removes a project-scoped checker mapping by task type.
func DeleteProjectCheckerMapByTaskType(db *gorm.DB, projectRowID uint, taskType string) {
	db.Where("project_id = ? AND task_type = ?", projectRowID, taskType).Delete(&ProjectCheckerMap{})
}

func DeleteProjectCheckerMapByTaskTypeID(db *gorm.DB, projectRowID uint, taskTypeID string) {
	db.Where("project_id = ? AND task_type_id = ?", projectRowID, strings.TrimSpace(taskTypeID)).Delete(&ProjectCheckerMap{})
}

func FindProjectCheckerMapByID(db *gorm.DB, id uint) *ProjectCheckerMap {
	var row ProjectCheckerMap
	if err := db.First(&row, id).Error; err != nil {
		return nil
	}
	return &row
}

func UpsertProjectCheckerMapWithUser(db *gorm.DB, projectRowID uint, taskType, kitsuName, kitsuEmail, discordUserID, overrideDiscordID string) {
	UpsertProjectCheckerMapWithUserAndTaskTypeID(db, projectRowID, "", taskType, kitsuName, kitsuEmail, discordUserID, overrideDiscordID)
}

func UpsertProjectCheckerMapWithUserAndTaskTypeID(db *gorm.DB, projectRowID uint, taskTypeID, taskType, kitsuName, kitsuEmail, discordUserID, overrideDiscordID string) {
	var row ProjectCheckerMap
	taskTypeID = strings.TrimSpace(taskTypeID)
	err := gorm.ErrRecordNotFound
	if taskTypeID != "" {
		err = db.Where("project_id = ? AND task_type_id = ?", projectRowID, taskTypeID).Order("id asc").First(&row).Error
	}
	if err != nil {
		err = db.Where("project_id = ? AND task_type = ?", projectRowID, taskType).First(&row).Error
	}
	if err == nil {
		updates := map[string]interface{}{
			"kitsu_name":          kitsuName,
			"kitsu_email":         kitsuEmail,
			"discord_user_id":     discordUserID,
			"override_discord_id": overrideDiscordID,
		}
		if taskTypeID != "" {
			updates["task_type_id"] = taskTypeID
			var nameConflict ProjectCheckerMap
			if db.Where("project_id = ? AND task_type = ? AND id <> ?", projectRowID, taskType, row.ID).First(&nameConflict).Error != nil {
				updates["task_type"] = taskType
			}
		}
		db.Model(&row).Updates(updates)
		return
	}
	db.Create(&ProjectCheckerMap{
		ProjectID:         projectRowID,
		TaskTypeID:        strings.TrimSpace(taskTypeID),
		TaskType:          taskType,
		KitsuName:         kitsuName,
		KitsuEmail:        kitsuEmail,
		DiscordUserID:     discordUserID,
		OverrideDiscordID: overrideDiscordID,
	})
}

func UpdateProjectCheckerMapWithUser(db *gorm.DB, id uint, taskType, kitsuName, kitsuEmail, discordUserID, overrideDiscordID string) {
	db.Model(&ProjectCheckerMap{}).Where("id = ?", id).Updates(map[string]interface{}{
		"task_type":           taskType,
		"kitsu_name":          kitsuName,
		"kitsu_email":         kitsuEmail,
		"discord_user_id":     discordUserID,
		"override_discord_id": overrideDiscordID,
	})
}

func DeleteProjectCheckerMapByID(db *gorm.DB, id uint) {
	db.Delete(&ProjectCheckerMap{}, id)
}

func SetProjectStorageURL(db *gorm.DB, kitsuProjectID, storageURL string) error {
	if db == nil {
		return errors.New("database is unavailable")
	}
	result := db.Model(&Project{}).Where("kitsu_project_id = ?", kitsuProjectID).Update("storage_url", storageURL)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return errors.New("project was not found")
	}
	return nil
}

func GetProjectStorageURL(db *gorm.DB, kitsuProjectID string) string {
	p := FindProjectByKitsuID(db, kitsuProjectID)
	if p == nil {
		return ""
	}
	return p.StorageURL
}

func GetSetting(db *gorm.DB, key string) string {
	var s Setting
	if err := db.Where("key = ?", key).First(&s).Error; err != nil {
		return ""
	}
	return s.Value
}

func SetSetting(db *gorm.DB, key, value string) {
	_ = SetSettingWithError(db, key, value)
}

// SetSettingWithError makes durable configuration failures visible to callers
// that must not report a successful connection save after a failed write.
func SetSettingWithError(db *gorm.DB, key, value string) error {
	if IsSecretSettingKey(key) {
		return nil
	}
	var s Setting
	if err := db.Where("key = ?", key).First(&s).Error; err != nil {
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		return db.Create(&Setting{Key: key, Value: value}).Error
	}
	s.Value = value
	return db.Save(&s).Error
}

func SetSecretSetting(db *gorm.DB, key, value string) {
	_ = SetSecretSettingWithError(db, key, value)
}

func SetSecretSettingWithError(db *gorm.DB, key, value string) error {
	var s Setting
	if err := db.Where("key = ?", key).First(&s).Error; err != nil {
		return db.Create(&Setting{Key: key, Value: value}).Error
	}
	s.Value = value
	return db.Save(&s).Error
}

func DeleteSetting(db *gorm.DB, key string) {
	_ = DeleteSettingWithError(db, key)
}

func DeleteSettingWithError(db *gorm.DB, key string) error {
	return db.Where("key = ?", key).Delete(&Setting{}).Error
}

const SettingProductionMissingPrefix = "kitsu.production_missing."

const (
	// SettingDisplayNameSyncEnabled controls whether Kitsu display names are
	// periodically synced from Discord display names (default ON).
	SettingDisplayNameSyncEnabled = "display_name_sync.enabled"
	// SettingDisplayNameSyncLastRunPrefix prefixes the per-production RFC3339Nano
	// timestamp of the last display-name sync attempt.
	SettingDisplayNameSyncLastRunPrefix = "display_name_sync.last_run."
	// SettingDisplayNameSyncExcludedPrefix prefixes the per-person override that
	// keeps one linked member out of display-name sync.
	SettingDisplayNameSyncExcludedPrefix = "display_name_sync.excluded."
	// SettingDisplayNameSyncOriginalPrefix prefixes the original Kitsu name
	// recorded before display-name sync first overwrote a person.
	SettingDisplayNameSyncOriginalPrefix = "display_name_sync.original."
)

// DisplayNameSyncEnabled reports whether automatic Kitsu display-name sync
// from Discord is enabled. Unset defaults to true.
func DisplayNameSyncEnabled(db *gorm.DB) bool {
	if db == nil {
		return true
	}
	raw := strings.ToLower(strings.TrimSpace(GetSetting(db, SettingDisplayNameSyncEnabled)))
	switch raw {
	case "false", "0", "off", "no":
		return false
	default:
		return true
	}
}

// DisplayNameSyncLastRunKey returns the settings key recording the last
// display-name sync attempt timestamp for a Kitsu production.
func DisplayNameSyncLastRunKey(projectID string) string {
	return SettingDisplayNameSyncLastRunPrefix + strings.TrimSpace(projectID)
}

// DisplayNameSyncLastRunAt returns the last recorded display-name sync time for
// a production, if one has been persisted.
func DisplayNameSyncLastRunAt(db *gorm.DB, projectID string) (time.Time, bool) {
	if db == nil {
		return time.Time{}, false
	}
	id := strings.TrimSpace(projectID)
	if id == "" {
		return time.Time{}, false
	}
	raw := strings.TrimSpace(GetSetting(db, DisplayNameSyncLastRunKey(id)))
	if raw == "" {
		return time.Time{}, false
	}
	if parsed, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return parsed, true
	}
	if parsed, err := time.Parse(time.RFC3339, raw); err == nil {
		return parsed, true
	}
	return time.Time{}, false
}

// SaveDisplayNameSyncLastRunAt persists the last display-name sync attempt
// timestamp for a production.
func SaveDisplayNameSyncLastRunAt(db *gorm.DB, projectID string, at time.Time) error {
	if db == nil {
		return errors.New("database is nil")
	}
	id := strings.TrimSpace(projectID)
	if id == "" {
		return errors.New("project ID is required")
	}
	return SetSettingWithError(db, DisplayNameSyncLastRunKey(id), at.UTC().Format(time.RFC3339Nano))
}

// DisplayNameSyncOriginalName is the Kitsu first_name and last_name a person
// had before display-name sync first overwrote them.
type DisplayNameSyncOriginalName struct {
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
}

// DisplayNameSyncExcludedKey returns the settings key holding one member's
// display-name sync exclusion.
func DisplayNameSyncExcludedKey(kitsuID string) string {
	return SettingDisplayNameSyncExcludedPrefix + strings.TrimSpace(kitsuID)
}

// DisplayNameSyncOriginalKey returns the settings key holding one member's
// recorded original Kitsu name.
func DisplayNameSyncOriginalKey(kitsuID string) string {
	return SettingDisplayNameSyncOriginalPrefix + strings.TrimSpace(kitsuID)
}

// DisplayNameSyncMemberExcluded reports whether one linked member is excluded
// from display-name sync. Unset defaults to false (sync applies).
func DisplayNameSyncMemberExcluded(db *gorm.DB, kitsuID string) bool {
	id := strings.TrimSpace(kitsuID)
	if db == nil || id == "" {
		return false
	}
	raw := strings.ToLower(strings.TrimSpace(GetSetting(db, DisplayNameSyncExcludedKey(id))))
	switch raw {
	case "true", "1", "on", "yes":
		return true
	default:
		return false
	}
}

// SetDisplayNameSyncMemberExcluded persists or clears one member's exclusion
// from display-name sync.
func SetDisplayNameSyncMemberExcluded(db *gorm.DB, kitsuID string, excluded bool) error {
	if db == nil {
		return errors.New("database is nil")
	}
	id := strings.TrimSpace(kitsuID)
	if id == "" {
		return errors.New("Kitsu person ID is required")
	}
	if excluded {
		return SetSettingWithError(db, DisplayNameSyncExcludedKey(id), "true")
	}
	return DeleteSettingWithError(db, DisplayNameSyncExcludedKey(id))
}

// DisplayNameSyncOriginalNameFor returns the original Kitsu name recorded for a
// member, if one was captured before an overwrite.
func DisplayNameSyncOriginalNameFor(db *gorm.DB, kitsuID string) (DisplayNameSyncOriginalName, bool) {
	id := strings.TrimSpace(kitsuID)
	if db == nil || id == "" {
		return DisplayNameSyncOriginalName{}, false
	}
	raw := strings.TrimSpace(GetSetting(db, DisplayNameSyncOriginalKey(id)))
	if raw == "" {
		return DisplayNameSyncOriginalName{}, false
	}
	var name DisplayNameSyncOriginalName
	if err := json.Unmarshal([]byte(raw), &name); err != nil {
		return DisplayNameSyncOriginalName{}, false
	}
	name.FirstName = strings.TrimSpace(name.FirstName)
	name.LastName = strings.TrimSpace(name.LastName)
	if name.FirstName == "" && name.LastName == "" {
		return DisplayNameSyncOriginalName{}, false
	}
	return name, true
}

// RecordDisplayNameSyncOriginalName stores the original Kitsu name once. A
// later call for the same member is ignored so the name captured before the
// first overwrite survives every subsequent sync.
func RecordDisplayNameSyncOriginalName(db *gorm.DB, kitsuID string, name DisplayNameSyncOriginalName) error {
	if db == nil {
		return errors.New("database is nil")
	}
	id := strings.TrimSpace(kitsuID)
	if id == "" {
		return errors.New("Kitsu person ID is required")
	}
	if _, recorded := DisplayNameSyncOriginalNameFor(db, id); recorded {
		return nil
	}
	name.FirstName = strings.TrimSpace(name.FirstName)
	name.LastName = strings.TrimSpace(name.LastName)
	if name.FirstName == "" && name.LastName == "" {
		return nil
	}
	payload, err := json.Marshal(name)
	if err != nil {
		return err
	}
	return SetSettingWithError(db, DisplayNameSyncOriginalKey(id), string(payload))
}

// ListSettingsWithPrefix returns every persisted setting whose key starts with
// prefix, keyed by the remainder after that prefix.
func ListSettingsWithPrefix(db *gorm.DB, prefix string) map[string]string {
	values := map[string]string{}
	if db == nil || prefix == "" {
		return values
	}
	var rows []Setting
	if err := db.Where("key LIKE ?", prefix+"%").Find(&rows).Error; err != nil {
		return values
	}
	for _, row := range rows {
		// The LIKE prefilter treats "_" as a wildcard; keep only exact prefixes.
		if !strings.HasPrefix(row.Key, prefix) {
			continue
		}
		values[strings.TrimPrefix(row.Key, prefix)] = row.Value
	}
	return values
}

// SettingUnroutedTaskTypeAlertPrefix prefixes the settings key that records the
// one-shot operations alert for a Task Type that has tasks but no forum route.
const SettingUnroutedTaskTypeAlertPrefix = "forum.unrouted_task_type_alert."

// UnroutedTaskTypeAlertKey returns the settings key recording that the owner
// was already told about this unrouted Task Type, so a restart does not repeat
// the alert.
func UnroutedTaskTypeAlertKey(productionID, taskTypeID string) string {
	return SettingUnroutedTaskTypeAlertPrefix + strings.TrimSpace(productionID) + "." + strings.TrimSpace(taskTypeID)
}

// SettingUnroutedTaskTypeBaseline is the settings key recording that the first
// forum poll after the unrouted-Task-Type notice shipped has already turned the
// Task Types that were in use before it into a silent baseline. It lives in the
// settings table, so a restart does not take the next poll for a first poll.
const SettingUnroutedTaskTypeBaseline = "forum.unrouted_task_type_baseline"

// UnroutedTaskTypeBaselineRecorded reports whether the baseline poll ran. An
// unreadable key reads as "not recorded": staying silent for one more poll is
// the safe direction compared with telling the owner about every type at once.
func UnroutedTaskTypeBaselineRecorded(db *gorm.DB) bool {
	return strings.TrimSpace(GetSetting(db, SettingUnroutedTaskTypeBaseline)) != ""
}

// ProductionMissingSettingKey returns the settings key recording when a
// registered production was first detected as missing in Kitsu.
func ProductionMissingSettingKey(projectID string) string {
	return SettingProductionMissingPrefix + strings.TrimSpace(projectID)
}

// ProductionMissingInKitsu reports whether the production is currently marked
// as deleted/missing in Kitsu in the settings table.
func ProductionMissingInKitsu(db *gorm.DB, projectID string) bool {
	if db == nil {
		return false
	}
	id := strings.TrimSpace(projectID)
	if id == "" {
		return false
	}
	return strings.TrimSpace(GetSetting(db, ProductionMissingSettingKey(id))) != ""
}

func IsSecretSettingKey(key string) bool {
	switch key {
	case "kitsu.password", "kitsu.runtime_password_encrypted", "kitsu.runtime_token_encrypted", "discord.botToken", "discord.webhookURL", "discord.runtime_bot_token", "discord.runtime_bot_token_encrypted":
		return true
	default:
		return false
	}
}

func PurgeLegacySensitiveData(db *gorm.DB) {
	for _, key := range []string{"kitsu.password", "discord.botToken", "discord.webhookURL"} {
		DeleteSetting(db, key)
	}
	db.Model(&Task{}).Where("webhook_url <> ''").Update("webhook_url", "")
}
