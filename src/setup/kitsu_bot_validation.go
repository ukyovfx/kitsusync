package setup

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"app/src/model"
	"gorm.io/gorm"
)

const (
	BotTokenFullyCompatible             = "BOT_TOKEN_FULLY_COMPATIBLE"
	BotTokenPermissionInsufficient      = "BOT_TOKEN_PERMISSION_INSUFFICIENT"
	BotTokenInvalid                     = "BOT_TOKEN_INVALID"
	BotTokenExpiredOrInactive           = "BOT_TOKEN_EXPIRED_OR_INACTIVE"
	BotTokenRequiredEndpointFailure     = "REQUIRED_ENDPOINT_FAILURE"
	BotTokenAuthenticatedParseBug       = "AUTHENTICATED_RESPONSE_PARSE_BUG"
	BotTokenAuthenticatedIdentityNotBot = "AUTHENTICATED_IDENTITY_NOT_BOT"
	BotIdentityVerificationFailed       = "BOT_IDENTITY_VERIFICATION_FAILED"
	KitsuUnreachable                    = "KITSU_UNREACHABLE"
	UnknownFailure                      = "UNKNOWN_FAILURE"

	RuntimeKitsuAuthModeSettingKey         = "kitsu.runtime_auth_mode"
	RuntimeKitsuBotIDSettingKey            = "kitsu.runtime_bot_id"
	RuntimeKitsuBotNameSettingKey          = "kitsu.runtime_bot_name"
	RuntimeKitsuTokenValidatedAtSettingKey = "kitsu.runtime_token_validated_at"
	RuntimeKitsuTokenErrorSettingKey       = "kitsu.runtime_token_error_class"
	RuntimeKitsuCommentsErrorSettingKey    = "kitsu.comments_error_class"
)

type BotTokenReadResult struct {
	Endpoint   string `json:"endpoint"`
	StatusCode int    `json:"status_code"`
	Success    bool   `json:"success"`
	ErrorClass string `json:"error_class,omitempty"`
}

type BotTokenValidationResult struct {
	Classification       string
	Stage                string
	Authenticated        bool
	IdentityID           string
	IdentityName         string
	IdentityIsBot        bool
	Reads                []BotTokenReadResult
	Failure              BotTokenReadResult
	CommentsDegraded     bool
	CommentsFailure      BotTokenReadResult
	MissingProductionIDs []string
}

func (r BotTokenValidationResult) Compatible() bool {
	return r.Classification == BotTokenFullyCompatible
}

func (r BotTokenValidationResult) HasCommentsFailure() bool {
	return r.CommentsDegraded
}

func (r BotTokenValidationResult) HasMissingProductions() bool {
	return len(r.MissingProductionIDs) > 0
}

func recordBotTokenRead(result *BotTokenValidationResult, stage string, read BotTokenReadResult) {
	result.Reads = append(result.Reads, read)
	classification := "READ_OK"
	if !read.Success {
		classification = classifyBotTokenReadFailure(read)
	}
	slog.Info("Kitsu Bot token validation read",
		"stage", stage,
		"endpoint", strings.NewReplacer("\n", "\\n", "\r", "\\r").Replace(read.Endpoint),
		"status", read.StatusCode,
		"classification", classification,
		"error_class", read.ErrorClass,
		"compatible", false,
	)
}

type botTokenIdentity struct {
	ID        string `json:"id"`
	Name      string `json:"full_name"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
	IsBot     *bool  `json:"is_bot"`
	Active    *bool  `json:"active"`
	Archived  *bool  `json:"archived"`
}

type botTokenAuthenticatedResponse struct {
	Authenticated bool              `json:"authenticated"`
	User          *botTokenIdentity `json:"user"`
	ID            string            `json:"id"`
	Name          string            `json:"full_name"`
	FirstName     string            `json:"first_name"`
	LastName      string            `json:"last_name"`
	IsBot         *bool             `json:"is_bot"`
	Active        *bool             `json:"active"`
	Archived      *bool             `json:"archived"`
}

func ValidateKitsuBotToken(db *gorm.DB, hostname, token string, includeComments bool) BotTokenValidationResult {
	result := BotTokenValidationResult{Classification: BotTokenInvalid, Stage: "host_resolution"}
	token = strings.TrimSpace(token)
	if strings.TrimSpace(hostname) == "" || token == "" {
		result.Classification = BotTokenInvalid
		return result
	}
	connection, err := ResolveAndProbeKitsu(context.Background(), hostname, APISourceExplicit)
	if err != nil {
		result.Classification = KitsuUnreachable
		result.Failure = BotTokenReadResult{ErrorClass: connectionErrorClass(err)}
		return result
	}
	client := safeKitsuClient(connection, connection.VerifiedIPs)
	if parsedBase, err := url.Parse(strings.TrimSuffix(connection.ResolvedAPIBaseURL, "/api")); err == nil && parsedBase.Scheme == "https" {
		if tr, ok := client.Transport.(*http.Transport); ok {
			cloned := tr.Clone()
			if cloned.TLSClientConfig == nil {
				cloned.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12}
			}
			cloned.TLSClientConfig.ServerName = parsedBase.Hostname()
			defer cloned.CloseIdleConnections()
			client = &http.Client{
				Transport:     cloned,
				Timeout:       client.Timeout,
				CheckRedirect: client.CheckRedirect,
			}
		}
	}
	identityBody, read := botTokenGET(client, connection, "/api/auth/authenticated", token, nil)
	result.Stage = "token_authentication"
	recordBotTokenRead(&result, result.Stage, read)
	if !read.Success {
		result.Failure = read
		switch read.StatusCode {
		case http.StatusUnauthorized:
			result.Classification = BotTokenExpiredOrInactive
		case http.StatusForbidden:
			result.Classification = BotTokenPermissionInsufficient
		case 0:
			result.Classification = KitsuUnreachable
		default:
			result.Classification = BotTokenInvalid
		}
		return result
	}
	result.Authenticated = true
	result.Stage = "bot_identity"
	var authenticated botTokenAuthenticatedResponse
	if err := json.Unmarshal(identityBody, &authenticated); err != nil {
		result.Classification = BotTokenAuthenticatedParseBug
		result.Failure = BotTokenReadResult{Endpoint: "/api/auth/authenticated", StatusCode: http.StatusOK, ErrorClass: "invalid_json"}
		logBotTokenIdentityFailure(result)
		return result
	}
	identity := authenticated.User
	if identity == nil {
		identity = &botTokenIdentity{
			ID:        authenticated.ID,
			Name:      authenticated.Name,
			FirstName: authenticated.FirstName,
			LastName:  authenticated.LastName,
			IsBot:     authenticated.IsBot,
			Active:    authenticated.Active,
			Archived:  authenticated.Archived,
		}
	}
	result.IdentityID = strings.TrimSpace(identity.ID)
	result.IdentityName = strings.TrimSpace(identity.Name)
	if result.IdentityName == "" {
		result.IdentityName = strings.TrimSpace(strings.TrimSpace(identity.FirstName) + " " + strings.TrimSpace(identity.LastName))
	}
	if result.IdentityID == "" || identity.IsBot == nil {
		result.Classification = BotIdentityVerificationFailed
		result.Failure = BotTokenReadResult{Endpoint: "/api/auth/authenticated", StatusCode: http.StatusOK, ErrorClass: "bot_identity_unavailable"}
		logBotTokenIdentityFailure(result)
		return result
	}
	result.IdentityIsBot = *identity.IsBot
	if !result.IdentityIsBot {
		result.Classification = BotTokenAuthenticatedIdentityNotBot
		result.Failure = BotTokenReadResult{Endpoint: "/api/auth/authenticated", StatusCode: http.StatusOK, ErrorClass: "authenticated_identity_is_not_bot"}
		logBotTokenIdentityFailure(result)
		return result
	}
	if (identity.Active != nil && !*identity.Active) || (identity.Archived != nil && *identity.Archived) {
		result.Classification = BotIdentityVerificationFailed
		result.Failure = BotTokenReadResult{Endpoint: "/api/auth/authenticated", StatusCode: http.StatusOK, ErrorClass: "bot_identity_inactive_or_archived"}
		logBotTokenIdentityFailure(result)
		return result
	}

	productionIDs := localKitsuProductionIDs(db)
	// These reads are used by the running notifier and current setup/user
	// linking flows. Comments are diagnostic/enrichment data and must not make
	// an otherwise usable Bot token fail validation.
	checks := []struct {
		stage    string
		endpoint string
	}{
		{"production_list", "/api/data/projects/"},
		{"persons", "/api/data/persons/"},
		{"task_status", "/api/data/task-status/"},
		{"entities", "/api/data/entities/"},
		{"entity_types", "/api/data/entity-types/"},
		{"task_types", "/api/data/task-types/"},
		{"tasks", "/api/data/tasks?relations=true"},
	}
	for _, check := range checks {
		result.Stage = check.stage
		_, read = botTokenGET(client, connection, check.endpoint, token, nil)
		recordBotTokenRead(&result, result.Stage, read)
		if !read.Success {
			result.Failure = read
			result.Classification = classifyBotTokenReadFailure(read)
			return result
		}
	}
	if includeComments {
		// Diagnostic/enrichment read: record its result and flag degraded state
		// when comments are permission-restricted or unavailable so verification
		// does not pass silently.
		_, read = botTokenGET(client, connection, "/api/data/comments", token, nil)
		recordBotTokenRead(&result, "comments", read)
		if !read.Success {
			result.CommentsDegraded = true
			result.CommentsFailure = read
			slog.Warn("Kitsu Bot token comments read degraded",
				"endpoint", safeLogField(read.Endpoint),
				"status", read.StatusCode,
				"error_class", read.ErrorClass,
			)
		}
	}
	for _, productionID := range productionIDs {
		missing := false
		for _, endpoint := range []string{
			"/api/data/projects/" + url.PathEscape(productionID),
			"/api/data/projects/" + url.PathEscape(productionID) + "/task-types",
		} {
			if strings.HasSuffix(endpoint, "/task-types") {
				result.Stage = "production_task_types"
			} else {
				result.Stage = "target_production"
			}
			_, read = botTokenGET(client, connection, endpoint, token, nil)
			recordBotTokenRead(&result, result.Stage, read)
			if !read.Success {
				if read.StatusCode == http.StatusNotFound {
					// The production was deleted in Kitsu. That is not a
					// token or permission problem: the token validated
					// against every shared endpoint, and the poller's
					// missing-production detection surfaces the deleted
					// production in the UI. Failing validation here would
					// pause notifications for every remaining production
					// on every restart.
					missing = true
					break
				}
				result.Failure = read
				result.Classification = classifyBotTokenReadFailure(read)
				return result
			}
		}
		if missing {
			result.MissingProductionIDs = append(result.MissingProductionIDs, productionID)
			slog.Warn("Kitsu production registered locally no longer exists in Kitsu; validation continues without it",
				"production_id", productionID,
			)
		}
	}
	result.Classification = BotTokenFullyCompatible
	slog.Info("Kitsu Bot token validation complete",
		"stage", result.Stage,
		"endpoint", "",
		"status", 200,
		"classification", result.Classification,
		"error_class", "",
		"compatible", true,
	)
	return result
}

func logBotTokenIdentityFailure(result BotTokenValidationResult) {
	slog.Info("Kitsu Bot token identity verification",
		"stage", result.Stage,
		"endpoint", result.Failure.Endpoint,
		"status", result.Failure.StatusCode,
		"classification", result.Classification,
		"error_class", result.Failure.ErrorClass,
		"compatible", false,
	)
}

func localKitsuProductionIDs(db *gorm.DB) []string {
	if db == nil {
		return nil
	}
	projects := model.ListProjects(db)
	ids := make([]string, 0, len(projects))
	for _, project := range projects {
		if id := strings.TrimSpace(project.KitsuProjectID); id != "" {
			ids = append(ids, id)
		}
	}
	return ids
}

func classifyBotTokenReadFailure(read BotTokenReadResult) string {
	if read.StatusCode == 0 {
		return KitsuUnreachable
	}
	if read.StatusCode == http.StatusUnauthorized {
		return BotTokenExpiredOrInactive
	}
	if read.StatusCode == http.StatusForbidden {
		return BotTokenPermissionInsufficient
	}
	if read.StatusCode == http.StatusNotFound {
		return BotTokenRequiredEndpointFailure
	}
	return UnknownFailure
}

var safeKitsuPathSegmentPattern = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

func botTokenGET(client *http.Client, connection KitsuURLModel, apiPath, token string, target interface{}) ([]byte, BotTokenReadResult) {
	read := BotTokenReadResult{Endpoint: endpointPath(apiPath)}
	if len(connection.VerifiedIPs) == 0 {
		read.ErrorClass = "invalid_endpoint"
		return nil, read
	}
	parsedBase, err := url.Parse(strings.TrimSuffix(connection.ResolvedAPIBaseURL, "/api"))
	if err != nil || (parsedBase.Scheme != "http" && parsedBase.Scheme != "https") || parsedBase.Host == "" {
		read.ErrorClass = "invalid_endpoint"
		return nil, read
	}
	scheme := "http"
	portNum := 80
	if parsedBase.Scheme == "https" {
		scheme = "https"
		portNum = 443
	}
	if rawPort := parsedBase.Port(); rawPort != "" {
		p, err := strconv.Atoi(rawPort)
		if err != nil || p < 1 || p > 65535 {
			read.ErrorClass = "invalid_endpoint"
			return nil, read
		}
		portNum = p
	}
	basePath := ""
	for _, seg := range strings.Split(strings.Trim(parsedBase.Path, "/"), "/") {
		if seg == "" {
			continue
		}
		if seg == "." || seg == ".." || !safeKitsuPathSegmentPattern.MatchString(seg) {
			read.ErrorClass = "invalid_endpoint"
			return nil, read
		}
		basePath += "/" + seg
	}
	parsedAPI, err := url.Parse(apiPath)
	if err != nil || parsedAPI.Scheme != "" || parsedAPI.Host != "" || !strings.HasPrefix(parsedAPI.Path, "/api/") {
		read.ErrorClass = "invalid_endpoint"
		return nil, read
	}
	fullPath := basePath + parsedAPI.Path
	read.Endpoint = fullPath
	if parsedAPI.RawQuery != "" {
		read.Endpoint += "?" + parsedAPI.RawQuery
	}
	pinnedHost := net.JoinHostPort(connection.VerifiedIPs[0].String(), strconv.Itoa(portNum))
	targetURL := &url.URL{
		Scheme:   scheme,
		Host:     pinnedHost,
		Path:     fullPath,
		RawQuery: parsedAPI.RawQuery,
	}
	req, err := http.NewRequest(http.MethodGet, targetURL.String(), nil)
	if err != nil {
		read.ErrorClass = "request_creation_error"
		return nil, read
	}
	req.Host = parsedBase.Host
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		read.ErrorClass = "network_error"
		return nil, read
	}
	defer resp.Body.Close()
	read.StatusCode = resp.StatusCode
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		read.ErrorClass = "response_read_error"
		return nil, read
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		read.ErrorClass = fmt.Sprintf("http_%d", resp.StatusCode)
		return nil, read
	}
	if target != nil && len(body) > 0 {
		if err := json.Unmarshal(body, target); err != nil {
			read.ErrorClass = "invalid_json"
			return nil, read
		}
	}
	read.Success = true
	return body, read
}

func endpointPath(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil {
		return "unknown"
	}
	path := parsed.Path
	if parsed.RawQuery != "" {
		path += "?" + parsed.RawQuery
	}
	return path
}

func botTokenValidationError(result BotTokenValidationResult) error {
	if result.Compatible() {
		return nil
	}
	if result.Failure.Endpoint == "" {
		return errors.New(result.Classification)
	}
	return fmt.Errorf("%s at %s (HTTP %d; %s)", result.Classification, result.Failure.Endpoint, result.Failure.StatusCode, result.Failure.ErrorClass)
}

func botTokenValidationUserMessage(lang string, result BotTokenValidationResult) string {
	switch result.Classification {
	case BotTokenExpiredOrInactive:
		return tr(lang, "kitsu_validation.the_bot_token_is_invalid_expired_2")
	case BotTokenPermissionInsufficient:
		return tr(lang, "kitsu_validation.the_bot_token_is_valid_but_2")
	case KitsuUnreachable:
		return tr(lang, "kitsu_validation.kitsu_could_not_be_reached_check")
	case BotTokenInvalid:
		return tr(lang, "kitsu_validation.the_kitsu_bot_token_could_not")
	default:
		return tr(lang, "kitsu_validation.kitsu_bot_token_validation_failed")
	}
}

func botTokenValidationUserMessageSafe(lang string, result BotTokenValidationResult) string {
	switch result.Classification {
	case BotTokenExpiredOrInactive:
		return tr(lang, "kitsu_validation.the_bot_token_is_invalid_expired")
	case BotTokenPermissionInsufficient:
		return tr(lang, "kitsu_validation.the_bot_token_is_valid_but")
	case KitsuUnreachable:
		return tr(lang, "kitsu_validation.kitsu_could_not_be_reached_check")
	case BotTokenInvalid:
		return tr(lang, "kitsu_validation.the_kitsu_bot_token_could_not")
	default:
		return tr(lang, "kitsu_validation.kitsu_bot_token_validation_failed")
	}
}

// RecordKitsuCommentsVerificationState persists or clears the degraded
// comments-read state from Kitsu Bot token verification.
func RecordKitsuCommentsVerificationState(db *gorm.DB, validation BotTokenValidationResult) {
	if db == nil {
		return
	}
	if validation.HasCommentsFailure() {
		errClass := strings.TrimSpace(validation.CommentsFailure.ErrorClass)
		if errClass == "" {
			errClass = "unknown_error"
		}
		model.SetSetting(db, RuntimeKitsuCommentsErrorSettingKey, errClass)
		return
	}
	if validation.Compatible() {
		model.DeleteSetting(db, RuntimeKitsuCommentsErrorSettingKey)
	}
}

func botTokenCommentsDegradedMessage(lang, errorClass string) string {
	switch strings.TrimSpace(errorClass) {
	case "http_401":
		return tr(lang, "kitsu_validation.kitsu_comment_read_verification_failed_unauthori")
	case "http_403":
		return tr(lang, "kitsu_validation.kitsu_comment_read_verification_failed_permissio")
	case "http_404":
		return tr(lang, "kitsu_validation.kitsu_comment_read_verification_failed_endpoint")
	case "network_error", "request_creation_error", "response_read_error":
		return t(lang, "Kitsu コメントの読み取り確認に失敗しました（通信エラー: "+strings.TrimSpace(errorClass)+"）。", "Kitsu comment-read verification failed (network error: "+strings.TrimSpace(errorClass)+").")
	default:
		code := strings.TrimSpace(errorClass)
		if code == "" {
			code = "unknown_error"
		}
		return t(lang, "Kitsu コメントの読み取り確認が完全ではありません（理由: "+code+"）。", "Kitsu comment-read verification is degraded (reason: "+code+").")
	}
}
