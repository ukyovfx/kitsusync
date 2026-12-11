package setup

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"app/src/model"
	"gorm.io/gorm"
)

const (
	RuntimeKitsuPasswordSettingKey   = "kitsu.runtime_password_encrypted"
	RuntimeKitsuTokenSettingKey      = "kitsu.runtime_token_encrypted"
	RuntimeDiscordBotTokenSettingKey = "discord.runtime_bot_token_encrypted"
	// DiscordApplicationPublicKeySettingKey holds the Discord application's
	// Ed25519 public key (hex), used to verify interaction callbacks. It is
	// a public value by design, so unlike the bot token it is stored
	// unencrypted, like discord.guildID.
	DiscordApplicationPublicKeySettingKey = "discord.application_public_key"
	// DiscordInteractionsLastPingAtSettingKey stores the Unix timestamp (seconds)
	// of the last verified Discord interaction PING callback.
	DiscordInteractionsLastPingAtSettingKey = "discord.interactions_last_ping_at"
	// AppExternalURLSettingKey holds the externally reachable base URL for this
	// KitsuSync instance, used to pin the Discord Interactions Endpoint URL.
	AppExternalURLSettingKey = "app.external_url"
	// AppTrustedProxyCIDRsSettingKey holds an operator-set, comma-separated list
	// of CIDRs (e.g. a Docker bridge gateway network) whose peers may supply
	// X-Real-IP / X-Forwarded-For / X-Forwarded-Proto, in addition to loopback.
	// Empty means loopback only.
	AppTrustedProxyCIDRsSettingKey = "app.trusted_proxy_cidrs"
	// AppObservedPublicURLSettingKey holds the last public-looking scheme+host
	// observed from an admin request, used as a fallback candidate before
	// app.external_url is explicitly saved.
	AppObservedPublicURLSettingKey = "app.observed_public_url"
	// AppOperationPatternSettingKey holds the declared operation pattern for
	// this KitsuSync instance ("internal" or "external"; anything else means
	// undeclared).
	AppOperationPatternSettingKey = "app.operation_pattern"
	OperationPatternInternal      = "internal"
	OperationPatternExternal      = "external"
	// AppMorningDigestEnabledSettingKey controls whether the daily 09:00 JST
	// morning digest DM is sent ("on" or "off"; unset or any other value means
	// enabled).
	AppMorningDigestEnabledSettingKey = "app.morning_digest_enabled"
	MorningDigestEnabledOn            = "on"
	MorningDigestEnabledOff           = "off"
	// AppOpsAlertChannelIDSettingKey holds the Discord channel ID where
	// operations alerts (stall, fetch failure, missing production) are posted
	// via the bot token. Empty means unset.
	AppOpsAlertChannelIDSettingKey = "app.ops_alert_channel_id"
	// AppOpsAlertDMUserIDSettingKey holds the Discord user ID (snowflake)
	// where operations alerts are sent via DM using the bot token. Empty means unset.
	AppOpsAlertDMUserIDSettingKey = "app.ops_alert_dm_user_id"
	RuntimeSecretKeyFileEnv       = "KITSUSYNC_SECRET_KEY_FILE"
	defaultRuntimeSecretKeyFile   = "data/runtime-secret.key"
)

// AppOperationPattern returns the declared operation pattern ("internal" or
// "external"), or "" when undeclared or invalid.
func AppOperationPattern(db *gorm.DB) string {
	if db == nil {
		return ""
	}
	switch strings.TrimSpace(model.GetSetting(db, AppOperationPatternSettingKey)) {
	case OperationPatternInternal:
		return OperationPatternInternal
	case OperationPatternExternal:
		return OperationPatternExternal
	default:
		return ""
	}
}

// AppMorningDigestEnabled reports whether the daily morning digest is enabled.
// Unset or any value other than an explicit off value ("off", "false", "0")
// means enabled.
func AppMorningDigestEnabled(db *gorm.DB) bool {
	if db == nil {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(model.GetSetting(db, AppMorningDigestEnabledSettingKey))) {
	case MorningDigestEnabledOff, "false", "0":
		return false
	default:
		return true
	}
}

// AppExternalURL returns the configured external base URL for this app,
// or "" when unset.
func AppExternalURL(db *gorm.DB) string {
	if db == nil {
		return ""
	}
	return strings.TrimSpace(model.GetSetting(db, AppExternalURLSettingKey))
}

// AppOpsAlertChannelID returns the configured ops-alert Discord channel ID,
// or "" when unset.
func AppOpsAlertChannelID(db *gorm.DB) string {
	if db == nil {
		return ""
	}
	return strings.TrimSpace(model.GetSetting(db, AppOpsAlertChannelIDSettingKey))
}

// AppOpsAlertDMUserID returns the configured ops-alert Discord DM recipient
// user ID, or "" when unset.
func AppOpsAlertDMUserID(db *gorm.DB) string {
	if db == nil {
		return ""
	}
	return strings.TrimSpace(model.GetSetting(db, AppOpsAlertDMUserIDSettingKey))
}

// AppTrustedProxyCIDRs parses the operator-set trusted proxy CIDRs. Entries
// that are not valid CIDRs are skipped (a bare IP is read as a single-host
// range); the result is empty when unset.
func AppTrustedProxyCIDRs(db *gorm.DB) []netip.Prefix {
	if db == nil {
		return nil
	}
	var prefixes []netip.Prefix
	for _, entry := range strings.Split(model.GetSetting(db, AppTrustedProxyCIDRsSettingKey), ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		if prefix, err := netip.ParsePrefix(entry); err == nil {
			prefixes = append(prefixes, prefix.Masked())
		} else if addr, err := netip.ParseAddr(entry); err == nil {
			prefixes = append(prefixes, netip.PrefixFrom(addr.Unmap(), addr.Unmap().BitLen()))
		}
	}
	return prefixes
}

// AppObservedPublicURL returns the last observed public-looking base URL
// for this app, or "" when none has been recorded.
func AppObservedPublicURL(db *gorm.DB) string {
	if db == nil {
		return ""
	}
	return strings.TrimSpace(model.GetSetting(db, AppObservedPublicURLSettingKey))
}

// DiscordApplicationPublicKey returns the configured Discord application
// public key, or "" when interaction callbacks are not set up.
func DiscordApplicationPublicKey(db *gorm.DB) string {
	if db == nil {
		return ""
	}
	return strings.TrimSpace(model.GetSetting(db, DiscordApplicationPublicKeySettingKey))
}

// DiscordInteractionsLastPingAt returns the timestamp of the last verified
// Discord PING interaction, or (zero, false) when none has been recorded.
func DiscordInteractionsLastPingAt(db *gorm.DB) (time.Time, bool) {
	if db == nil {
		return time.Time{}, false
	}
	raw := strings.TrimSpace(model.GetSetting(db, DiscordInteractionsLastPingAtSettingKey))
	if raw == "" {
		return time.Time{}, false
	}
	sec, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || sec <= 0 {
		return time.Time{}, false
	}
	return time.Unix(sec, 0), true
}

// StoredRuntimeDiscordBotToken reads the encrypted Discord token. The legacy
// setting is consulted only when no encrypted value exists, allowing existing
// installations to migrate without making the plaintext value authoritative.
func StoredRuntimeDiscordBotToken(db *gorm.DB) string {
	if db == nil {
		return ""
	}
	if ciphertext := strings.TrimSpace(model.GetSetting(db, RuntimeDiscordBotTokenSettingKey)); ciphertext != "" {
		token, err := decryptRuntimeSecret(ciphertext)
		if err != nil {
			return ""
		}
		return strings.TrimSpace(token)
	}
	return strings.TrimSpace(model.GetSetting(db, "discord.runtime_bot_token"))
}

// RuntimeDiscordBotToken returns the configured runtime token without falling
// back to another source when an encrypted setting exists but cannot be read.
// That fail-closed behavior prevents a stale environment/config token from
// masking a broken persisted credential.
func RuntimeDiscordBotToken(db *gorm.DB) string {
	if db != nil && strings.TrimSpace(model.GetSetting(db, RuntimeDiscordBotTokenSettingKey)) != "" {
		return StoredRuntimeDiscordBotToken(db)
	}
	if db != nil {
		if token := strings.TrimSpace(model.GetSetting(db, "discord.runtime_bot_token")); token != "" {
			return token
		}
	}
	return strings.TrimSpace(os.Getenv("DISCORD_BOT_TOKEN"))
}

// MigrateRuntimeDiscordBotToken upgrades the legacy plaintext setting only
// after encryption and a decrypt/read-back check have succeeded. The old
// value remains intact if any database or cryptographic step fails.
func MigrateRuntimeDiscordBotToken(db *gorm.DB) error {
	if db == nil {
		return errors.New("database unavailable")
	}
	if ciphertext := strings.TrimSpace(model.GetSetting(db, RuntimeDiscordBotTokenSettingKey)); ciphertext != "" {
		if _, err := decryptRuntimeSecret(ciphertext); err != nil {
			return fmt.Errorf("encrypted Discord token is unavailable: %w", err)
		}
		return nil
	}
	legacy := strings.TrimSpace(model.GetSetting(db, "discord.runtime_bot_token"))
	if legacy == "" {
		return nil
	}
	ciphertext, err := encryptRuntimeSecret(legacy)
	if err != nil {
		return fmt.Errorf("encrypt legacy Discord token: %w", err)
	}
	verified, err := decryptRuntimeSecret(ciphertext)
	if err != nil || verified != legacy {
		return errors.New("encrypted Discord token read-back verification failed")
	}
	if err := db.Transaction(func(tx *gorm.DB) error {
		if err := model.SetSecretSettingWithError(tx, RuntimeDiscordBotTokenSettingKey, ciphertext); err != nil {
			return fmt.Errorf("save encrypted Discord token: %w", err)
		}
		stored := strings.TrimSpace(model.GetSetting(tx, RuntimeDiscordBotTokenSettingKey))
		readBack, err := decryptRuntimeSecret(stored)
		if err != nil || readBack != legacy {
			return errors.New("encrypted Discord token database read-back failed")
		}
		return tx.Where("key = ?", "discord.runtime_bot_token").Delete(&model.Setting{}).Error
	}); err != nil {
		return err
	}
	if strings.TrimSpace(model.GetSetting(db, "discord.runtime_bot_token")) != "" {
		return errors.New("legacy Discord token remained after migration")
	}
	stored, err := decryptRuntimeSecret(strings.TrimSpace(model.GetSetting(db, RuntimeDiscordBotTokenSettingKey)))
	if err != nil || stored != legacy {
		return errors.New("encrypted Discord token post-migration verification failed")
	}
	return nil
}

func init() {
	model.RegisterWebhookURLCrypto(encryptRuntimeSecret, decryptRuntimeSecret)
}

// MigrateProjectWebhookURLs upgrades legacy plaintext ProjectWebhook.WebhookURL
// rows to encrypted form, verifying decrypt/read-back before committing.
func MigrateProjectWebhookURLs(db *gorm.DB) error {
	if db == nil {
		return errors.New("database unavailable")
	}
	type rawWebhookRow struct {
		ID         uint
		WebhookURL string
	}
	var rows []rawWebhookRow
	if err := db.Table("project_webhooks").Select("id, webhook_url").Order("id asc").Scan(&rows).Error; err != nil {
		return err
	}
	for _, row := range rows {
		raw := strings.TrimSpace(row.WebhookURL)
		if raw == "" {
			continue
		}
		if strings.HasPrefix(raw, "v1:") {
			if _, err := decryptRuntimeSecret(raw); err != nil {
				return fmt.Errorf("encrypted webhook URL %d is unavailable: %w", row.ID, err)
			}
			continue
		}
		ciphertext, err := encryptRuntimeSecret(raw)
		if err != nil {
			return fmt.Errorf("encrypt legacy webhook URL %d: %w", row.ID, err)
		}
		verified, err := decryptRuntimeSecret(ciphertext)
		if err != nil || verified != raw {
			return fmt.Errorf("encrypted webhook URL %d read-back verification failed", row.ID)
		}
		if err := db.Transaction(func(tx *gorm.DB) error {
			if err := tx.Table("project_webhooks").Where("id = ?", row.ID).Update("webhook_url", ciphertext).Error; err != nil {
				return fmt.Errorf("save encrypted webhook URL %d: %w", row.ID, err)
			}
			var stored rawWebhookRow
			if err := tx.Table("project_webhooks").Select("id, webhook_url").Where("id = ?", row.ID).First(&stored).Error; err != nil {
				return fmt.Errorf("read back encrypted webhook URL %d: %w", row.ID, err)
			}
			readBack, err := decryptRuntimeSecret(strings.TrimSpace(stored.WebhookURL))
			if err != nil || readBack != raw {
				return fmt.Errorf("encrypted webhook URL %d database read-back failed", row.ID)
			}
			return nil
		}); err != nil {
			return err
		}
	}
	return nil
}

func SetRuntimeDiscordBotToken(db *gorm.DB, token string) error {
	token = strings.TrimSpace(token)
	if token == "" {
		return errors.New("Discord Bot Token is empty")
	}
	ciphertext, err := encryptRuntimeSecret(token)
	if err != nil {
		return err
	}
	if db != nil {
		if err := model.SetSecretSettingWithError(db, RuntimeDiscordBotTokenSettingKey, ciphertext); err != nil {
			return fmt.Errorf("save encrypted Discord token: %w", err)
		}
		stored := StoredRuntimeDiscordBotToken(db)
		if stored != token {
			return errors.New("encrypted Discord token persistence verification failed")
		}
	}
	if err := os.Setenv("DISCORD_BOT_TOKEN", token); err != nil {
		return fmt.Errorf("set Discord runtime token: %w", err)
	}
	return nil
}

type RuntimeKitsuCredentialState struct {
	EmailPresent      bool
	CiphertextPresent bool
	Decryptable       bool
	ErrorClass        string
}

// InspectRuntimeKitsuCredential reports only safe credential state. It never
// returns or logs the email, ciphertext, key, or decrypted password.
func InspectRuntimeKitsuCredential(db *gorm.DB) RuntimeKitsuCredentialState {
	state := RuntimeKitsuCredentialState{}
	if db == nil {
		state.ErrorClass = "database_unavailable"
		return state
	}
	state.EmailPresent = strings.TrimSpace(model.GetSetting(db, RuntimeKitsuEmailSettingKey)) != ""
	ciphertext := strings.TrimSpace(model.GetSetting(db, RuntimeKitsuPasswordSettingKey))
	state.CiphertextPresent = ciphertext != ""
	if !state.CiphertextPresent {
		state.ErrorClass = "ciphertext_missing"
		return state
	}
	if _, err := decryptRuntimeSecret(ciphertext); err != nil {
		state.ErrorClass = runtimeSecretErrorClass(err)
		return state
	}
	state.Decryptable = true
	return state
}

func runtimeSecretErrorClass(err error) string {
	if err == nil {
		return ""
	}
	switch {
	case strings.Contains(err.Error(), "read runtime secret key"):
		return "key_unavailable"
	case strings.Contains(err.Error(), "invalid length"):
		return "key_invalid"
	case strings.Contains(err.Error(), "malformed"):
		return "ciphertext_malformed"
	case strings.Contains(err.Error(), "could not be decrypted"):
		return "ciphertext_undecryptable"
	default:
		return "decryption_failed"
	}
}

func runtimeSecretKeyPath() string {
	if value := strings.TrimSpace(os.Getenv(RuntimeSecretKeyFileEnv)); value != "" {
		return value
	}
	return defaultRuntimeSecretKeyFile
}

func loadRuntimeSecretKey() ([]byte, error) {
	key, err := os.ReadFile(runtimeSecretKeyPath())
	if err != nil {
		return nil, fmt.Errorf("read runtime secret key: %w", err)
	}
	if len(key) != 32 {
		return nil, errors.New("runtime secret key has an invalid length")
	}
	return key, nil
}

func loadOrCreateRuntimeSecretKey() ([]byte, error) {
	path := runtimeSecretKeyPath()
	if key, err := os.ReadFile(path); err == nil {
		if len(key) != 32 {
			return nil, errors.New("runtime secret key has an invalid length")
		}
		return key, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("read runtime secret key: %w", err)
	}

	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, fmt.Errorf("create runtime secret directory: %w", err)
	}
	key := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, key); err != nil {
		return nil, fmt.Errorf("generate runtime secret key: %w", err)
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if errors.Is(err, os.ErrExist) {
		return loadOrCreateRuntimeSecretKey()
	}
	if err != nil {
		return nil, fmt.Errorf("create runtime secret key: %w", err)
	}
	if _, err := file.Write(key); err != nil {
		file.Close()
		_ = os.Remove(path)
		return nil, fmt.Errorf("write runtime secret key: %w", err)
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(path)
		return nil, fmt.Errorf("close runtime secret key: %w", err)
	}
	_ = os.Chmod(path, 0600)
	return key, nil
}

func encryptRuntimeSecret(plaintext string) (string, error) {
	key, err := loadOrCreateRuntimeSecretKey()
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	sealed := gcm.Seal(nonce, nonce, []byte(plaintext), nil)
	return "v1:" + base64.RawStdEncoding.EncodeToString(sealed), nil
}

func decryptRuntimeSecret(ciphertext string) (string, error) {
	if !strings.HasPrefix(ciphertext, "v1:") {
		return "", errors.New("unsupported runtime secret format")
	}
	key, err := loadRuntimeSecretKey()
	if err != nil {
		return "", err
	}
	encoded := strings.TrimPrefix(ciphertext, "v1:")
	sealed, err := base64.RawStdEncoding.DecodeString(encoded)
	if err != nil {
		return "", errors.New("runtime secret is malformed")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	if len(sealed) < gcm.NonceSize() {
		return "", errors.New("runtime secret is too short")
	}
	nonce, data := sealed[:gcm.NonceSize()], sealed[gcm.NonceSize():]
	plaintext, err := gcm.Open(nil, nonce, data, nil)
	if err != nil {
		return "", errors.New("runtime secret could not be decrypted")
	}
	return string(plaintext), nil
}

func setRuntimeKitsuPassword(db *gorm.DB, password string) error {
	if password == "" {
		return nil
	}
	ciphertext, err := encryptRuntimeSecret(password)
	if err != nil {
		return err
	}
	if db != nil {
		if err := model.SetSecretSettingWithError(db, RuntimeKitsuPasswordSettingKey, ciphertext); err != nil {
			return fmt.Errorf("save encrypted runtime credential: %w", err)
		}
	}
	os.Setenv(RuntimeKitsuPasswordEnv, password)
	os.Unsetenv("KITSU_PASSWORD")
	return nil
}

func StoredRuntimeKitsuPassword(db *gorm.DB) string {
	if db != nil {
		ciphertext := strings.TrimSpace(model.GetSetting(db, RuntimeKitsuPasswordSettingKey))
		if ciphertext != "" {
			if password, err := decryptRuntimeSecret(ciphertext); err == nil {
				return password
			}
		}
	}
	return strings.TrimSpace(os.Getenv(RuntimeKitsuPasswordEnv))
}

func setRuntimeKitsuToken(db *gorm.DB, token string) error {
	token = strings.TrimSpace(token)
	if token == "" {
		return errors.New("runtime Kitsu token is empty")
	}
	ciphertext, err := encryptRuntimeSecret(token)
	if err != nil {
		return err
	}
	if db != nil {
		if err := model.SetSecretSettingWithError(db, RuntimeKitsuTokenSettingKey, ciphertext); err != nil {
			return fmt.Errorf("save encrypted runtime Kitsu token: %w", err)
		}
	}
	invalidateKitsuListCaches()
	return nil
}

func StoredRuntimeKitsuToken(db *gorm.DB) string {
	if db == nil {
		return ""
	}
	ciphertext := strings.TrimSpace(model.GetSetting(db, RuntimeKitsuTokenSettingKey))
	if ciphertext == "" {
		return ""
	}
	token, err := decryptRuntimeSecret(ciphertext)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(token)
}

// runtimeKitsuDataSource resolves the credential and endpoint used by live
// read-only Kitsu views. An encrypted persisted token is authoritative: if it
// exists but cannot be decrypted, the source is unavailable and legacy env
// credentials are not used as a fallback. Environment credentials remain
// supported only for installations without a persisted runtime token.
func runtimeKitsuDataSource(db *gorm.DB) (baseURL, token string, ok bool) {
	return runtimeKitsuDataSourceWithHost(db, KitsuHostForUI)
}

func adminRuntimeKitsuDataSource(db *gorm.DB) (baseURL, token string, ok bool) {
	return runtimeKitsuDataSourceWithHost(db, adminKitsuHostForUI)
}

func runtimeKitsuDataSourceWithHost(db *gorm.DB, hostForUI func(*gorm.DB) string) (baseURL, token string, ok bool) {
	if db != nil {
		if ciphertext := strings.TrimSpace(model.GetSetting(db, RuntimeKitsuTokenSettingKey)); ciphertext != "" {
			persisted, err := decryptRuntimeSecret(ciphertext)
			if err != nil || strings.TrimSpace(persisted) == "" {
				return "", "", false
			}
			baseURL = strings.TrimSpace(model.GetSetting(db, KitsuAPIBaseURLSettingKey))
			if baseURL == "" {
				baseURL = hostForUI(db)
			}
			if baseURL == "" {
				// Keep a configured-but-unreachable endpoint available to the
				// lookup layer so it can report a safe failure instead of
				// collapsing the request into an empty dataset.
				baseURL = strings.TrimSpace(model.GetSetting(db, "kitsu.hostname"))
			}
			if baseURL == "" {
				return "", "", false
			}
			return baseURL, strings.TrimSpace(persisted), true
		}
	}
	token = strings.TrimSpace(os.Getenv("KitsuJWTToken"))
	if token == "" {
		return "", "", false
	}
	baseURL = strings.TrimSpace(os.Getenv("KITSU_API_BASE_URL"))
	if baseURL == "" {
		baseURL = hostForUI(db)
	}
	if baseURL == "" {
		baseURL = strings.TrimSpace(os.Getenv("KITSU_HOSTNAME"))
	}
	return baseURL, token, baseURL != ""
}

func StoreValidatedKitsuBotMetadata(db *gorm.DB, result BotTokenValidationResult) error {
	if db == nil || !result.Compatible() {
		return errors.New("Kitsu Bot validation is not successful")
	}
	for _, setting := range []struct{ key, value string }{
		{RuntimeKitsuAuthModeSettingKey, "bot_token"},
		{RuntimeKitsuBotIDSettingKey, strings.TrimSpace(result.IdentityID)},
		{RuntimeKitsuBotNameSettingKey, strings.TrimSpace(result.IdentityName)},
		{RuntimeKitsuTokenValidatedAtSettingKey, time.Now().UTC().Format(time.RFC3339)},
		{RuntimeKitsuTokenErrorSettingKey, ""},
	} {
		if err := model.SetSettingWithError(db, setting.key, setting.value); err != nil {
			return fmt.Errorf("save Kitsu Bot metadata: %w", err)
		}
	}
	return nil
}

func RecordKitsuRuntimeAuthMode(db *gorm.DB, mode, errorClass string) {
	if db == nil {
		return
	}
	model.SetSetting(db, RuntimeKitsuAuthModeSettingKey, strings.TrimSpace(mode))
	model.SetSetting(db, RuntimeKitsuTokenErrorSettingKey, strings.TrimSpace(errorClass))
}
