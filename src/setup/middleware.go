package setup

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"app/src/model"
	"github.com/gookit/slog"
	"gorm.io/gorm"
)

type sessionData struct {
	Expiry       time.Time
	Email        string
	KitsuToken   string
	Role         string
	BotEditUntil time.Time
	Wizard       wizardState
}

type wizardState struct {
	ProductionID    string
	GuildID         string
	PlanFingerprint string
	Confirmed       bool
	Repair          bool
}

var (
	sessionMu       sync.Mutex
	sessions        = map[string]sessionData{}
	revokedSessions = map[string]time.Time{}
	sessionStoreDB  *gorm.DB
	sessionTTL = 30 * 24 * time.Hour
	// recentAuthWindow is how long a fresh login counts as recently
	// authenticated for the bot-token and destructive-action step-ups.
	recentAuthWindow = 12 * time.Hour
	// sessionDigestKey is loaded from or created in the runtime data directory
	// (session-digest.key) when the SQLite session store is configured, so admin
	// sessions survive process restarts (owner-approved policy). Isolated unit
	// tests without a configured store keep a process-local ephemeral key.
	sessionDigestKey = newSessionDigestKey()
	loginAttempts    = struct {
		sync.Mutex
		started map[string][]time.Time
	}{started: make(map[string][]time.Time)}
)

const (
	sessionCookieName    = "kitsu_admin_session"
	sessionDigestKeyFile = "session-digest.key"
)

// ConfigureSessionStore enables SQLite-backed session validation. A nil DB
// retains the in-memory mode used by isolated unit tests.
func ConfigureSessionStore(db *gorm.DB) {
	sessionMu.Lock()
	defer sessionMu.Unlock()
	if sessionStoreDB != db {
		sessions = map[string]sessionData{}
	}
	sessionStoreDB = db
	if db != nil {
		sessionDigestKey = loadOrCreateSessionDigestKey()
	}
}

func sessionDigestKeyPath() string {
	return filepath.Join(filepath.Dir(runtimeSecretKeyPath()), sessionDigestKeyFile)
}

func loadOrCreateSessionDigestKey() []byte {
	path := sessionDigestKeyPath()
	key, err := os.ReadFile(path)
	if err == nil {
		if len(key) == sha256.Size {
			return key
		}
		corruptPath := path + ".corrupt"
		if renameErr := os.Rename(path, corruptPath); renameErr != nil {
			slog.Warn("session digest key has invalid length and could not be quarantined; falling back to ephemeral key", "path", path, "length", len(key), "err", renameErr)
			return newSessionDigestKey()
		}
		slog.Warn("session digest key had invalid length; quarantined corrupt file and generating fresh key", "path", path, "corrupt_path", corruptPath, "length", len(key))
	} else if !errors.Is(err, os.ErrNotExist) {
		slog.Warn("session digest key is unreadable; falling back to ephemeral key", "path", path, "err", err)
		return newSessionDigestKey()
	}

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		slog.Warn("failed to create session digest key directory; falling back to ephemeral key", "dir", dir, "err", err)
		return newSessionDigestKey()
	}

	key = newSessionDigestKey()
	tmp, err := os.CreateTemp(dir, ".session-digest.key.tmp-*")
	if err != nil {
		slog.Warn("failed to create temporary session digest key; falling back to ephemeral key", "dir", dir, "err", err)
		return newSessionDigestKey()
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(key); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		slog.Warn("failed to write temporary session digest key; falling back to ephemeral key", "path", tmpPath, "err", err)
		return newSessionDigestKey()
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		slog.Warn("failed to close temporary session digest key; falling back to ephemeral key", "path", tmpPath, "err", err)
		return newSessionDigestKey()
	}
	if err := os.Chmod(tmpPath, 0600); err != nil {
		_ = os.Remove(tmpPath)
		slog.Warn("failed to chmod temporary session digest key; falling back to ephemeral key", "path", tmpPath, "err", err)
		return newSessionDigestKey()
	}
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		slog.Warn("failed to rename session digest key into place; falling back to ephemeral key", "path", path, "err", err)
		return newSessionDigestKey()
	}
	return key
}

func newSessionDigestKey() []byte {
	key := make([]byte, sha256.Size)
	if _, err := rand.Read(key); err != nil {
		// Starting without a process-local secret could allow persisted sessions
		// to outlive the process that issued them, so fail closed at startup.
		panic("admin session digest key entropy unavailable")
	}
	return key
}

func sessionTokenHash(token string) string {
	digest := hmac.New(sha256.New, sessionDigestKey)
	_, _ = digest.Write([]byte(token))
	return hex.EncodeToString(digest.Sum(nil))
}

func isHTTPSRequest(r *http.Request) bool {
	if r == nil {
		return false
	}
	if r.TLS != nil {
		return true
	}
	if publicOrigin := configuredPublicOriginURL(); publicOrigin != nil &&
		publicOrigin.Scheme == "https" &&
		strings.EqualFold(strings.TrimSpace(r.Host), publicOrigin.Host) {
		return true
	}
	if !requestFromTrustedProxy(r) {
		return false
	}
	proto := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Proto"), ",")[0])
	return strings.EqualFold(proto, "https")
}

// baselineContentSecurityPolicy restricts script sources to this origin. The
// pages carry many inline <script> blocks and inline event-handler attributes
// (onchange=...), so a nonce would have to touch every template; 'unsafe-inline'
// is therefore kept deliberately. The policy still blocks scripts from other
// origins and eval-style execution, neither of which any page uses.
const baselineContentSecurityPolicy = "frame-ancestors 'none'; base-uri 'self'; form-action 'self'; script-src 'self' 'unsafe-inline'"

// SecurityHeaders sets baseline browser security headers on all HTTP responses.
func SecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Frame-Options", "DENY")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Content-Security-Policy", baselineContentSecurityPolicy)
		next.ServeHTTP(w, r)
	})
}

func sessionCookie(r *http.Request, value string, maxAge int) *http.Cookie {
	return &http.Cookie{
		Name:     sessionCookieName,
		Value:    value,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   isHTTPSRequest(r),
		// Lax is intentionally used to preserve login redirect flows.
		SameSite: http.SameSiteLaxMode,
	}
}

func newSessionToken(email, kitsuToken, role, next string) string {
	token, _ := newSessionTokenChecked(email, kitsuToken, role, next)
	return token
}

func newSessionTokenChecked(email, kitsuToken, role, next string) (string, error) {
	return createSessionTokenChecked(email, kitsuToken, role, shouldGrantRecentBotAuth(next))
}

func shouldGrantRecentBotAuth(next string) bool {
	parsed, err := url.Parse(strings.TrimSpace(next))
	if err != nil || parsed.Scheme != "" || parsed.Host != "" {
		return false
	}
	return parsed.Path == "/bot/admin/bot" && parsed.Query().Get("edit") == "1"
}

func newRecentlyAuthenticatedSessionTokenChecked(email, kitsuToken, role string) (string, error) {
	return createSessionTokenChecked(email, kitsuToken, role, true)
}

func createSessionTokenChecked(email, kitsuToken, role string, grantRecentAuth bool) (string, error) {
	buffer := make([]byte, 16)
	if _, err := rand.Read(buffer); err != nil {
		return "", err
	}
	token := hex.EncodeToString(buffer)
	session := sessionData{
		Expiry:     time.Now().Add(sessionTTL),
		Email:      email,
		KitsuToken: kitsuToken,
		Role:       role,
	}
	if grantRecentAuth {
		// The authenticated login path reaches this only after successful Kitsu
		// manager/admin verification. Reuse that verification for the
		// recent-auth window; it remains independent of the session TTL.
		session.BotEditUntil = time.Now().Add(recentAuthWindow)
	}
	sessionMu.Lock()
	delete(revokedSessions, token)
	sessions[token] = session
	db := sessionStoreDB
	sessionMu.Unlock()
	if db != nil {
		if err := db.Create(&model.AdminSession{
			TokenHash:    sessionTokenHash(token),
			Email:        session.Email,
			Role:         session.Role,
			Expiry:       session.Expiry,
			BotEditUntil: session.BotEditUntil,
		}).Error; err != nil {
			sessionMu.Lock()
			delete(sessions, token)
			sessionMu.Unlock()
			return "", fmt.Errorf("persist admin session: %w", err)
		}
	}
	return token, nil
}

// classifySessionPersistenceError intentionally returns only a stable,
// non-sensitive category suitable for logs and diagnostics. SQLite errors can
// include SQL text, paths, or values, so callers must not log the raw error.
func classifySessionPersistenceError(err error) string {
	return classifySQLitePersistenceError(err)
}

func classifySQLitePersistenceError(err error) string {
	if err == nil {
		return ""
	}
	message := strings.ToLower(err.Error())
	switch {
	case strings.Contains(message, "no such table"):
		return "schema_table_missing"
	case strings.Contains(message, "no such column"), strings.Contains(message, "has no column"), strings.Contains(message, "database schema"):
		return "schema_incompatible"
	case strings.Contains(message, "readonly"):
		return "database_readonly"
	case strings.Contains(message, "database is locked"), strings.Contains(message, "database is busy"), strings.Contains(message, "sqlite_busy"):
		return "database_busy"
	case strings.Contains(message, "constraint failed"), strings.Contains(message, "unique constraint"):
		return "constraint_failed"
	default:
		return "persistence_failed"
	}
}

func validSession(token string) bool {
	_, ok := sessionForToken(token)
	return ok
}

func sessionForToken(token string) (sessionData, bool) {
	if token == "" {
		return sessionData{}, false
	}
	now := time.Now()
	sessionMu.Lock()
	for revokedToken, until := range revokedSessions {
		if !now.Before(until) {
			delete(revokedSessions, revokedToken)
		}
	}
	if until, revoked := revokedSessions[token]; revoked && now.Before(until) {
		sessionMu.Unlock()
		return sessionData{}, false
	}
	cached, cachedOK := sessions[token]
	db := sessionStoreDB
	if db == nil {
		if !cachedOK || !now.Before(cached.Expiry) {
			delete(sessions, token)
			sessionMu.Unlock()
			return sessionData{}, false
		}
		sessionMu.Unlock()
		return cached, true
	}
	sessionMu.Unlock()

	var persisted model.AdminSession
	if err := db.Where("token_hash = ?", sessionTokenHash(token)).First(&persisted).Error; err != nil {
		if !errors.Is(err, gorm.ErrRecordNotFound) && cachedOK && now.Before(cached.Expiry) {
			// A transient store failure must not log the operator out or
			// destroy the cached session: serve the still-valid cached
			// session for this request and let the next one retry the
			// store. Revocation is only inferred from a definitively
			// missing row, handled below.
			return cached, true
		}
		sessionMu.Lock()
		delete(sessions, token)
		if cachedOK && errors.Is(err, gorm.ErrRecordNotFound) {
			revocationUntil := cached.Expiry
			if !revocationUntil.After(now) {
				revocationUntil = now.Add(sessionTTL)
			}
			revokedSessions[token] = revocationUntil
		}
		sessionMu.Unlock()
		return sessionData{}, false
	}
	if !now.Before(persisted.Expiry) {
		sessionMu.Lock()
		delete(sessions, token)
		revokedSessions[token] = now.Add(sessionTTL)
		sessionMu.Unlock()
		_ = db.Where("token_hash = ?", persisted.TokenHash).Delete(&model.AdminSession{}).Error
		return sessionData{}, false
	}

	session := sessionData{
		Expiry:       persisted.Expiry,
		Email:        persisted.Email,
		Role:         persisted.Role,
		BotEditUntil: persisted.BotEditUntil,
	}
	if cachedOK {
		session.KitsuToken = cached.KitsuToken
		session.Wizard = cached.Wizard
	}
	sessionMu.Lock()
	if until, revoked := revokedSessions[token]; revoked && time.Now().Before(until) {
		sessionMu.Unlock()
		return sessionData{}, false
	}
	sessions[token] = session
	sessionMu.Unlock()
	return session, true
}

func destroySession(token string) error {
	if token == "" {
		return nil
	}
	now := time.Now()
	sessionMu.Lock()
	revocationUntil := now.Add(sessionTTL)
	if session, ok := sessions[token]; ok && session.Expiry.After(now) {
		revocationUntil = session.Expiry
	}
	delete(sessions, token)
	revokedSessions[token] = revocationUntil
	db := sessionStoreDB
	sessionMu.Unlock()
	if db != nil {
		if err := db.Where("token_hash = ?", sessionTokenHash(token)).Delete(&model.AdminSession{}).Error; err != nil {
			return fmt.Errorf("revoke admin session: %w", err)
		}
	}
	return nil
}

// renewSessionIfNeeded slides a valid session forward once its remaining
// lifetime falls below half the TTL, so an operator who keeps using the
// console is not logged out mid-work. The persisted row and the browser
// cookie are refreshed together; the recent-auth window is not extended,
// so step-ups still re-verify on their own schedule.
func renewSessionIfNeeded(w http.ResponseWriter, r *http.Request, token string) {
	session, ok := sessionForToken(token)
	if !ok {
		return
	}
	now := time.Now()
	if session.Expiry.Sub(now) >= sessionTTL/2 {
		return
	}
	newExpiry := now.Add(sessionTTL)
	sessionMu.Lock()
	if until, revoked := revokedSessions[token]; revoked && now.Before(until) {
		sessionMu.Unlock()
		return
	}
	if cached, ok := sessions[token]; ok {
		cached.Expiry = newExpiry
		sessions[token] = cached
	}
	db := sessionStoreDB
	sessionMu.Unlock()
	if db != nil {
		_ = db.Model(&model.AdminSession{}).Where("token_hash = ?", sessionTokenHash(token)).Update("expiry", newExpiry).Error
	}
	http.SetCookie(w, sessionCookie(r, token, int(sessionTTL.Seconds())))
}

func botEditAllowed(r *http.Request) bool {
	session, ok := currentSessionData(r)
	if !ok {
		return false
	}
	return time.Now().Before(session.BotEditUntil)
}

func RequireSession(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie(sessionCookieName)
		if err != nil || !validSession(cookie.Value) {
			http.Redirect(w, r, appendLang("/bot/login?next="+url.QueryEscape(r.URL.RequestURI()), currentLang(r)), http.StatusSeeOther)
			return
		}
		renewSessionIfNeeded(w, r, cookie.Value)
		next(w, r)
	}
}

// CSRFProtection rejects cross-site browser mutations for authenticated
// administration and setup routes. SameSite=Lax remains an additional
// defense, while Origin/Fetch Metadata checks protect cookie-authenticated
// POST forms without adding a token to every existing form.
func CSRFProtection(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r == nil || !csrfProtectedPath(r.URL.Path) || !csrfUnsafeMethod(r.Method) {
			next.ServeHTTP(w, r)
			return
		}
		if !isLoginCSRFPath(r.URL.Path) {
			if _, ok := currentSessionData(r); !ok {
				// Preserve the existing unauthenticated behavior; RequireSession
				// remains responsible for redirecting or rejecting the request.
				next.ServeHTTP(w, r)
				return
			}
		}
		if strings.EqualFold(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")), "cross-site") {
			http.Error(w, "cross-site request rejected", http.StatusForbidden)
			return
		}
		effective := requestOrigin(r)
		publicOrigin := configuredPublicOrigin()
		if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" {
			if !sameOrigin(origin, effective) && (publicOrigin == "" || !sameOrigin(origin, publicOrigin)) {
				http.Error(w, "origin mismatch", http.StatusForbidden)
				return
			}
		} else if referer := strings.TrimSpace(r.Header.Get("Referer")); referer != "" {
			if !sameOriginReferer(referer, effective) && (publicOrigin == "" || !sameOriginReferer(referer, publicOrigin)) {
				http.Error(w, "referer mismatch", http.StatusForbidden)
				return
			}
		} else {
			// Browsers send Origin on every state-changing request; with neither
			// header there is nothing to verify the request came from our pages.
			http.Error(w, "origin required", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func csrfUnsafeMethod(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions, http.MethodTrace:
		return false
	default:
		return true
	}
}

func isLoginCSRFPath(path string) bool {
	return path == "/login" || path == "/bot/login"
}

func csrfProtectedPath(path string) bool {
	return path == "/setup" || path == "/bot/setup" ||
		path == "/admin" || path == "/bot/admin" ||
		strings.HasPrefix(path, "/admin/") || strings.HasPrefix(path, "/bot/admin/") ||
		strings.HasPrefix(path, "/api/setup/") || strings.HasPrefix(path, "/bot/api/setup/") ||
		path == "/logout" || path == "/bot/logout" ||
		isLoginCSRFPath(path)
}

func requestOrigin(r *http.Request) string {
	if r == nil || strings.TrimSpace(r.Host) == "" {
		return ""
	}
	scheme := "http"
	if isHTTPSRequest(r) {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

// configuredPublicOriginURL returns the operator-configured public origin
// (app.external_url, falling back to app.observed_public_url) normalized to
// scheme://host[:port], or nil when unset or invalid.
func configuredPublicOriginURL() *url.URL {
	sessionMu.Lock()
	db := sessionStoreDB
	sessionMu.Unlock()
	if db == nil {
		return nil
	}
	for _, raw := range []string{AppExternalURL(db), AppObservedPublicURL(db)} {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		parsed, err := url.Parse(raw)
		if err != nil || parsed.Host == "" || parsed.User != nil {
			continue
		}
		scheme := strings.ToLower(parsed.Scheme)
		if scheme != "http" && scheme != "https" {
			continue
		}
		return &url.URL{Scheme: scheme, Host: parsed.Host}
	}
	return nil
}

func configuredPublicOrigin() string {
	u := configuredPublicOriginURL()
	if u == nil {
		return ""
	}
	return u.String()
}

func sameOrigin(candidate, expected string) bool {
	candidateURL, err := url.Parse(candidate)
	if err != nil || candidateURL.Scheme == "" || candidateURL.Host == "" ||
		candidateURL.User != nil || candidateURL.Path != "" ||
		candidateURL.RawQuery != "" || candidateURL.Fragment != "" {
		return false
	}
	return sameOriginURL(candidateURL, expected)
}

func sameOriginReferer(candidate, expected string) bool {
	candidateURL, err := url.Parse(candidate)
	if err != nil || candidateURL.Scheme == "" || candidateURL.Host == "" || candidateURL.User != nil || candidateURL.Opaque != "" {
		return false
	}
	return sameOriginURL(candidateURL, expected)
}

func sameOriginURL(candidateURL *url.URL, expected string) bool {
	expectedURL, err := url.Parse(expected)
	if err != nil || expectedURL.Scheme == "" || expectedURL.Host == "" {
		return false
	}
	return strings.EqualFold(candidateURL.Scheme, expectedURL.Scheme) &&
		strings.EqualFold(candidateURL.Host, expectedURL.Host)
}

// RequestTrace wraps the current admin/setup routes with secret-safe request
// diagnostics. It deliberately records only routing metadata and the final
// HTTP status; request bodies and credential-bearing fields are never logged.
func RequestTrace(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r == nil || !tracePath(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		action, err := traceAction(r)
		if err != nil {
			if errors.Is(err, errTraceRequestBodyTooLarge) {
				http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
			} else {
				http.Error(w, "invalid request body", http.StatusBadRequest)
			}
			return
		}
		authenticated := false
		if _, ok := currentSessionData(r); ok {
			authenticated = true
		}
		statusWriter := &traceResponseWriter{ResponseWriter: w}
		next.ServeHTTP(statusWriter, r)
		status := statusWriter.status
		if status == 0 {
			status = http.StatusOK
		}
		slog.Info("admin/setup request", "method", r.Method, "path", r.URL.Path, "status", status, "action", action, "session_authenticated", authenticated)
	})
}

const (
	maxLoginRequestBodyBytes = 64 << 10
	maxAdminRequestBodyBytes = 256 << 10
	maxRequestBodyBytes      = 1 << 20
	maxTraceActionBodyBytes  = 64 << 10
	maxLoginAttemptsPerPeer  = 6
)

var errTraceRequestBodyTooLarge = errors.New("trace request body too large")

// RequestBodyLimit bounds request bodies before authentication, CSRF parsing,
// tracing, or downstream handlers can consume them. MaxBytesReader also
// protects chunked requests whose Content-Length is unknown.
func RequestBodyLimit(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r == nil || r.Body == nil || r.Body == http.NoBody {
			next.ServeHTTP(w, r)
			return
		}
		limit := requestBodyLimit(r.URL.Path)
		if r.ContentLength > limit {
			http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, limit)
		next.ServeHTTP(w, r)
	})
}

// LoginRateLimit applies a small per-peer login budget. Forwarded identity is
// accepted only from the loopback proxy boundary; headers from any other peer
// are treated as untrusted input.
func LoginRateLimit(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r == nil || r.Method != http.MethodPost {
			next.ServeHTTP(w, r)
			return
		}
		key := loginPeerKey(r)
		now := time.Now()
		loginAttempts.Lock()
		if _, known := loginAttempts.started[key]; !known {
			makeRoomForRateKey(loginAttempts.started, now, time.Minute, maxRateLimitKeys)
		}
		entries := loginAttempts.started[key][:0]
		for _, at := range loginAttempts.started[key] {
			if now.Sub(at) < time.Minute {
				entries = append(entries, at)
			}
		}
		allowed := len(entries) < maxLoginAttemptsPerPeer
		if allowed {
			entries = append(entries, now)
		}
		loginAttempts.started[key] = entries
		loginAttempts.Unlock()
		if !allowed {
			w.Header().Set("Retry-After", "60")
			http.Error(w, "login rate limit exceeded", http.StatusTooManyRequests)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// maxRateLimitKeys bounds the in-memory per-peer rate-limit maps.
const maxRateLimitKeys = 4096

// makeRoomForRateKey must be called with the owning mutex held before a new
// key is inserted. It drops keys whose attempts have all expired; if the map is
// still full it evicts the key with the oldest latest attempt, so new clients
// are never locked out until restart.
func makeRoomForRateKey(m map[string][]time.Time, now time.Time, window time.Duration, limit int) {
	if len(m) < limit {
		return
	}
	var oldestKey string
	var oldestAt time.Time
	found := false
	for key, entries := range m {
		var last time.Time
		for _, at := range entries {
			if at.After(last) {
				last = at
			}
		}
		if now.Sub(last) >= window {
			delete(m, key)
			continue
		}
		if !found || last.Before(oldestAt) {
			oldestKey, oldestAt, found = key, last, true
		}
	}
	if len(m) >= limit && found {
		delete(m, oldestKey)
	}
}

// Sources a request's client address can be classified as. Only loopback and
// trusted_proxy peers may supply forwarded identity.
const (
	peerSourceLoopback     = "loopback"
	peerSourceTrustedProxy = "trusted_proxy"
	peerSourceDirect       = "direct"
)

func requestFromTrustedProxy(r *http.Request) bool {
	return classifyPeerSource(r) != peerSourceDirect
}

// classifyPeerSource classifies the direct peer: loopback, a peer inside an
// operator-configured trusted CIDR (app.trusted_proxy_cidrs), or direct.
func classifyPeerSource(r *http.Request) string {
	if r == nil {
		return peerSourceDirect
	}
	direct := strings.TrimSpace(r.RemoteAddr)
	host := direct
	if parsed, _, err := net.SplitHostPort(direct); err == nil {
		host = parsed
	}
	ip := net.ParseIP(strings.TrimSpace(host))
	if ip == nil {
		return peerSourceDirect
	}
	return peerSourceForIP(ip, trustedProxyCIDRs())
}

func peerSourceForIP(ip net.IP, cidrs []netip.Prefix) string {
	if isTrustedProxyPeer(ip) {
		return peerSourceLoopback
	}
	if addr, ok := netip.AddrFromSlice(ip); ok {
		addr = addr.Unmap()
		for _, prefix := range cidrs {
			if prefix.Contains(addr) {
				return peerSourceTrustedProxy
			}
		}
	}
	return peerSourceDirect
}

func trustedProxyCIDRs() []netip.Prefix {
	sessionMu.Lock()
	db := sessionStoreDB
	sessionMu.Unlock()
	return AppTrustedProxyCIDRs(db)
}

func loginPeerKey(r *http.Request) string {
	direct := strings.TrimSpace(r.RemoteAddr)
	host := direct
	if parsed, _, err := net.SplitHostPort(direct); err == nil {
		host = parsed
	}
	if requestFromTrustedProxy(r) {
		if forwarded := forwardedPeerIP(r); forwarded != "" {
			return "forwarded:" + forwarded
		}
	}
	if host == "" {
		return "direct:local"
	}
	return "direct:" + host
}

// isTrustedProxyPeer is the built-in rule: a proxy connected through host
// loopback is always trusted to supply forwarded identity. Other peers are
// trusted only when the operator lists their network in
// app.trusted_proxy_cidrs; private-address classification alone is never
// sufficient to establish proxy authority.
func isTrustedProxyPeer(ip net.IP) bool {
	return ip.IsLoopback()
}

// forwardedPeerIP reads the client address supplied by the loopback proxy.
// X-Real-IP is overwritten by the documented proxy configuration. For
// X-Forwarded-For only the last entry is used: that is the one the proxy
// appended, while earlier entries are client-supplied and spoofable.
func forwardedPeerIP(r *http.Request) string {
	values := []string{r.Header.Get("X-Real-IP")}
	parts := strings.Split(r.Header.Get("X-Forwarded-For"), ",")
	values = append(values, parts[len(parts)-1])
	for _, value := range values {
		if ip := net.ParseIP(strings.TrimSpace(value)); ip != nil {
			return ip.String()
		}
	}
	return ""
}

func requestBodyLimit(path string) int64 {
	if path == "/login" || path == "/bot/login" {
		return maxLoginRequestBodyBytes
	}
	if tracePath(path) {
		return maxAdminRequestBodyBytes
	}
	return maxRequestBodyBytes
}

type traceResponseWriter struct {
	http.ResponseWriter
	status int
}

func (w *traceResponseWriter) WriteHeader(status int) {
	if w.status != 0 {
		return
	}
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

func (w *traceResponseWriter) Write(body []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(body)
}

func tracePath(path string) bool {
	return path == "/setup" || path == "/bot/setup" ||
		path == "/admin" || path == "/bot/admin" ||
		strings.HasPrefix(path, "/admin/") || strings.HasPrefix(path, "/bot/admin/")
}

func traceAction(r *http.Request) (string, error) {
	if r == nil {
		return "missing", nil
	}
	action := strings.TrimSpace(r.URL.Query().Get("action"))
	if action == "" && r.Method == http.MethodPost && strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "application/x-www-form-urlencoded") && r.Body != nil {
		body, err := io.ReadAll(io.LimitReader(r.Body, maxTraceActionBodyBytes+1))
		if err == nil {
			if int64(len(body)) > maxTraceActionBodyBytes {
				return "", errTraceRequestBodyTooLarge
			}
			r.Body = io.NopCloser(strings.NewReader(string(body)))
			if values, parseErr := url.ParseQuery(string(body)); parseErr == nil {
				action = strings.TrimSpace(values.Get("action"))
			}
		} else {
			return "", err
		}
	}
	if action == "" {
		return "missing", nil
	}
	for _, ch := range action {
		if !(ch == '_' || ch == '-' || ch == ':' || ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9') {
			return "other", nil
		}
	}
	if len(action) > 64 {
		return "other", nil
	}
	return action, nil
}

func isRequestBodyTooLarge(err error) bool {
	if err == nil {
		return false
	}
	var maxErr *http.MaxBytesError
	return errors.As(err, &maxErr)
}

func currentSessionData(r *http.Request) (sessionData, bool) {
	if r == nil {
		return sessionData{}, false
	}
	cookie, err := r.Cookie(sessionCookieName)
	if err != nil {
		return sessionData{}, false
	}
	return sessionForToken(cookie.Value)
}

func CurrentSessionKitsuAuth(r *http.Request) (email, token, role string, ok bool) {
	session, ok := currentSessionData(r)
	if !ok {
		return "", "", "", false
	}
	return session.Email, session.KitsuToken, session.Role, true
}

func wizardStateForRequest(r *http.Request) wizardState {
	session, ok := currentSessionData(r)
	if !ok {
		return wizardState{}
	}
	return session.Wizard
}

func updateWizardState(r *http.Request, update func(*wizardState)) {
	if r == nil {
		return
	}
	cookie, err := r.Cookie(sessionCookieName)
	if err != nil || cookie.Value == "" {
		return
	}
	// Hydrate a persisted session into the process cache before applying the
	// update, so wizard state remains available after a container replacement.
	if _, ok := currentSessionData(r); !ok {
		return
	}
	sessionMu.Lock()
	session, ok := sessions[cookie.Value]
	db := sessionStoreDB
	if !ok || time.Now().After(session.Expiry) {
		sessionMu.Unlock()
		return
	}
	update(&session.Wizard)
	sessions[cookie.Value] = session
	sessionMu.Unlock()
	if db != nil {
		_ = db.Model(&model.AdminSession{}).Where("token_hash = ?", sessionTokenHash(cookie.Value)).Updates(map[string]interface{}{"updated_at": time.Now()}).Error
	}
}

func LoginHandler(kitsuHostname string) http.HandlerFunc {
	return loginHandlerWithPersist(kitsuHostname, nil, nil, nil)
}

// KitsuLoginAuthority is operator-managed connection state used to decide
// where login credentials may be sent. Browser form values must never populate
// this structure.
type KitsuLoginAuthority struct {
	RuntimeHost string
	APIBaseURL  string
	Source      string
}

func trustedKitsuLoginAuthoritySource(source string) bool {
	switch strings.TrimSpace(source) {
	case "configured", "explicit", "persisted", APISourceInstallerHint:
		return true
	default:
		return false
	}
}

// LoginHandlerWithDiscovery persists a trusted resolved host after successful
// authentication. Browser input is never a discovery source.
func LoginHandlerWithDiscovery(resolve func() (string, string), persist func(string)) http.HandlerFunc {
	return LoginHandlerWithDiscoveryAndConnection(resolve, func(host, _ string) {
		if persist != nil {
			persist(host)
		}
	})
}

// LoginHandlerWithDiscoveryAndConnection persists the trusted runtime host and
// optional API base after a successful sign-in.
func LoginHandlerWithDiscoveryAndConnection(resolve func() (string, string), persist func(string, string)) http.HandlerFunc {
	return LoginHandlerWithDiscoveryAndURLs(resolve, func(_, runtimeHost, apiOverride string) {
		if persist != nil {
			persist(runtimeHost, apiOverride)
		}
	})
}

// LoginHandlerWithDiscoveryAndURLs persists distinct trusted user-facing and
// runtime URLs after a verified sign-in.
func LoginHandlerWithDiscoveryAndURLs(resolve func() (string, string), persist func(displayHost, runtimeHost, apiOverride string)) http.HandlerFunc {
	return LoginHandlerWithDiscoveryAndStoredDisplay(resolve, nil, persist)
}

// LoginHandlerWithDiscoveryAndStoredDisplay preserves an existing human-facing
// display URL while authenticating against a trusted resolved runtime endpoint.
func LoginHandlerWithDiscoveryAndStoredDisplay(resolve func() (string, string), currentDisplay func() string, persist func(displayHost, runtimeHost, apiOverride string)) http.HandlerFunc {
	return LoginHandlerWithTrustedAuthority(func() KitsuLoginAuthority {
		if resolve == nil {
			return KitsuLoginAuthority{}
		}
		runtimeHost, source := resolve()
		return KitsuLoginAuthority{RuntimeHost: runtimeHost, Source: source}
	}, currentDisplay, persist)
}

// LoginHandlerWithTrustedAuthority accepts only authority state established by
// operator-managed configuration, persisted settings, or an installer hint.
// It deliberately has no browser-input fallback.
func LoginHandlerWithTrustedAuthority(resolve func() KitsuLoginAuthority, currentDisplay func() string, persist func(displayHost, runtimeHost, apiOverride string)) http.HandlerFunc {
	return loginHandlerWithPersist("", currentDisplay, resolve, persist)
}

func loginHandlerWithPersist(kitsuHostname string, currentDisplay func() string, resolve func() KitsuLoginAuthority, persist func(displayHost, runtimeHost, apiOverride string)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		lang := currentLang(r)
		configuredHostname := normalizeKitsuHostname(kitsuHostname)
		authority := KitsuLoginAuthority{RuntimeHost: configuredHostname, Source: "configured"}
		if configuredHostname == "" && resolve != nil {
			authority = resolve()
			authority.RuntimeHost = normalizeKitsuHostname(authority.RuntimeHost)
			authority.APIBaseURL = strings.TrimSpace(authority.APIBaseURL)
		}
		authorityConfigured := authority.RuntimeHost != "" && trustedKitsuLoginAuthoritySource(authority.Source)

		if r.Method == http.MethodPost {
			if r.Body != nil && r.Body != http.NoBody {
				r.Body = http.MaxBytesReader(w, r.Body, maxLoginRequestBodyBytes)
			}
			if err := r.ParseForm(); err != nil {
				if isRequestBodyTooLarge(err) {
					http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
				} else {
					http.Error(w, "invalid request body", http.StatusBadRequest)
				}
				return
			}
			slog.Info("admin login client address classified", "peer_source", classifyPeerSource(r))
			runtimeHostname := authority.RuntimeHost
			displayHostname := runtimeHostname
			if currentDisplay != nil {
				if current := normalizeKitsuHostname(currentDisplay()); current != "" {
					displayHostname = current
				}
			}
			email := strings.TrimSpace(r.FormValue("email"))
			password := r.FormValue("password")
			next := strings.TrimSpace(r.FormValue("next"))
			validNext := strings.HasPrefix(next, "/bot/")
			if next == "" || !validNext {
				if !authorityConfigured {
					next = withLang("/bot/setup", r)
				} else {
					next = withLang("/bot/admin", r)
				}
			}
			if !authorityConfigured {
				w.WriteHeader(http.StatusServiceUnavailable)
				fmt.Fprint(w, loginPageHTML(lang, tr(lang, "auth.the_kitsu_authentication_authority_is_not"), next, true, r))
				return
			}
			connection, connectionErr := ResolveKitsuConnection(context.Background(), runtimeHostname, authority.APIBaseURL)
			if connectionErr != nil {
				w.WriteHeader(http.StatusBadRequest)
				fmt.Fprint(w, loginPageHTML(lang, tr(lang, "auth.kitsu_could_not_be_verified_before")+" ("+connectionErrorClass(connectionErr)+")", next, false, r))
				return
			}
			kitsuToken, role, authErr := AuthenticateKitsuCredentials(context.Background(), connection, email, password)
			if authErr != nil || !isStudioManagerOrHigher(role) {
				w.WriteHeader(http.StatusUnauthorized)
				fmt.Fprint(w, loginPageHTML(lang, tr(lang, "auth.login_failed_check_the_kitsu_email"), next, false, r))
				return
			}
			token, sessionErr := newRecentlyAuthenticatedSessionTokenChecked(email, kitsuToken, role)
			if sessionErr != nil {
				slog.Error("admin session persistence failed", "error_class", classifySessionPersistenceError(sessionErr))
				w.WriteHeader(http.StatusInternalServerError)
				fmt.Fprint(w, loginPageHTML(lang, tr(lang, "auth.kitsu_authentication_succeeded_but_kitsusync_cou"), next, false, r))
				return
			}
			if persist != nil {
				persist(displayHostname, connection.RuntimeBaseURL, authority.APIBaseURL)
			}
			http.SetCookie(w, sessionCookie(r, token, int(sessionTTL.Seconds())))
			safeLocalRedirect(w, r, next, "/bot/admin")
			return
		}

		next := r.URL.Query().Get("next")
		errMsg := ""
		if !authorityConfigured {
			errMsg = tr(lang, "auth.the_kitsu_authentication_authority_is_not")
		}
		fmt.Fprint(w, loginPageHTML(lang, errMsg, next, !authorityConfigured, r))
	}
}

func LogoutHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			http.Error(w, "logout requires POST", http.StatusMethodNotAllowed)
			return
		}
		if cookie, err := r.Cookie(sessionCookieName); err == nil {
			if err := destroySession(cookie.Value); err != nil {
				http.SetCookie(w, sessionCookie(r, "", -1))
				slog.Error("admin session revocation failed; persisted session may remain valid until expiry",
					"error_class", classifySessionPersistenceError(err),
					"session_token_hash_prefix", sessionTokenHash(cookie.Value)[:8],
					"err", err)
				http.Error(w, "logout could not revoke the session", http.StatusInternalServerError)
				return
			}
		}
		http.SetCookie(w, sessionCookie(r, "", -1))
		http.Redirect(w, r, withLang("/bot/login", r), http.StatusSeeOther)
	}
}

// isValidRedirectURL returns true only for same-app relative paths (single
// leading slash, no scheme, no host, no backslash). Its name matches CodeQL's
// OpenUrlRedirect RedirectCheckBarrierGuard pattern.
func isValidRedirectURL(target string) bool {
	if !strings.HasPrefix(target, "/") || strings.HasPrefix(target, "//") || strings.HasPrefix(target, "/\\") {
		return false
	}
	parsed, err := url.Parse(target)
	return err == nil && parsed.Scheme == "" && parsed.Host == ""
}

func safeLocalRedirect(w http.ResponseWriter, r *http.Request, target, fallback string) {
	if isValidRedirectURL(target) {
		http.Redirect(w, r, target, http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, fallback, http.StatusSeeOther)
}

func isStudioManagerOrHigher(role string) bool {
	switch strings.ToLower(strings.TrimSpace(role)) {
	case "manager", "admin":
		return true
	default:
		return false
	}
}

func loginPageHTML(lang, errMsg, next string, showHostname bool, r *http.Request) string {
	errHTML := ""
	if errMsg != "" {
		errHTML = `<div class="toast glass" role="alert" aria-live="assertive">` + html.EscapeString(errMsg) + `</div>`
	}
	nextInput := ""
	if next != "" {
		nextInput = `<input type="hidden" name="next" value="` + html.EscapeString(next) + `">`
	}
	authorityNotice := ""
	if showHostname {
		authorityNotice = `<p class="field-help" role="status">` + esc(tr(lang, "auth.kitsu_unreachable_check_config")) + `</p>` +
			`<p class="field-help">` + esc(tr(lang, "auth.the_server_administrator_must_provide_the")) + `</p>`
	}
	body := `<div class="login-page"><div class="page-card glass login-card" style="width:100%;max-width:520px"><div class="page-heading"><div><div class="eyebrow">` + esc(tr(lang, "login.admin_access")) + `</div><h1>KitsuSync</h1><p>` + esc(tr(lang, "login.description")) + `</p></div></div>` + errHTML + `<form method="POST" class="section-stack">` + nextInput + `<div class="section-card glass">` + authorityNotice + `<label for="login-email">` + esc(tr(lang, "login.email")) + `</label><input id="login-email" type="email" name="email" autocomplete="email" required autofocus><label for="login-password">` + esc(tr(lang, "login.password")) + `</label><input id="login-password" type="password" name="password" autocomplete="current-password" required><div class="button-row"><button type="submit" class="btn">` + esc(tr(lang, "login.submit")) + `</button></div></div></form></div></div>`
	return appShellWithSurface("KitsuSync", "", lang, r, "", "login-surface", body)
}
