package setup

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"app/src/model"
	gookitslog "github.com/gookit/slog"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func resetSessions() {
	sessionMu.Lock()
	sessions = map[string]sessionData{}
	revokedSessions = map[string]time.Time{}
	sessionStoreDB = nil
	sessionMu.Unlock()
}

// rotateSessionDigestKey simulates a process restart without exposing the
// process-local key outside this package.
func rotateSessionDigestKey(t *testing.T) {
	t.Helper()
	previous := sessionDigestKey
	sessionDigestKey = newSessionDigestKey()
	t.Cleanup(func() {
		sessionDigestKey = previous
	})
}

func addRecentBotEditSession(t *testing.T, req *http.Request) string {
	t.Helper()
	resetSessions()
	token := newSessionToken("manager@example.com", "jwt-token", "manager", "/bot/admin/bot?edit=1")
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: token})
	t.Cleanup(resetSessions)
	return token
}

func TestRequireSessionRedirectsWithoutCookie(t *testing.T) {
	resetSessions()

	req := httptest.NewRequest(http.MethodGet, "/bot/admin?tab=health", nil)
	rr := httptest.NewRecorder()

	RequireSession(func(w http.ResponseWriter, r *http.Request) {
		t.Fatal("next handler should not run without a session")
	})(rr, req)

	if rr.Code != http.StatusSeeOther {
		t.Fatalf("expected redirect status, got %d", rr.Code)
	}
	location := rr.Header().Get("Location")
	if !strings.Contains(location, "/bot/login?lang=ja&next=%2Fbot%2Fadmin%3Ftab%3Dhealth") {
		t.Fatalf("unexpected redirect location: %s", location)
	}
}

func TestRequireSessionAllowsValidCookie(t *testing.T) {
	resetSessions()

	token := newSessionToken("manager@example.com", "jwt-token", "manager", "/bot/admin")
	req := httptest.NewRequest(http.MethodGet, "/bot/admin", nil)
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: token})
	rr := httptest.NewRecorder()

	called := false
	RequireSession(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusNoContent)
	})(rr, req)

	if !called {
		t.Fatal("expected next handler to run for a valid session")
	}
	if rr.Code != http.StatusNoContent {
		t.Fatalf("expected next handler status, got %d", rr.Code)
	}
}

func TestRequireSessionRenewsSessionPastHalfLife(t *testing.T) {
	resetSessions()
	t.Cleanup(resetSessions)

	token, err := newSessionTokenChecked("manager@example.com", "", "manager", "/bot/admin")
	if err != nil {
		t.Fatal(err)
	}
	sessionMu.Lock()
	session := sessions[token]
	session.Expiry = time.Now().Add(time.Hour)
	sessions[token] = session
	sessionMu.Unlock()

	req := httptest.NewRequest(http.MethodGet, "/bot/admin", nil)
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: token})
	rr := httptest.NewRecorder()
	called := false
	RequireSession(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusNoContent)
	})(rr, req)
	if !called {
		t.Fatal("expected next handler to run for a valid session")
	}
	var renewed *http.Cookie
	for _, cookie := range rr.Result().Cookies() {
		if cookie.Name == sessionCookieName {
			renewed = cookie
		}
	}
	if renewed == nil {
		t.Fatal("session past half its TTL was not renewed (no cookie re-issued)")
	}
	if renewed.MaxAge != int(sessionTTL.Seconds()) {
		t.Fatalf("renewed cookie MaxAge = %d, want %d", renewed.MaxAge, int(sessionTTL.Seconds()))
	}
	sessionMu.Lock()
	newExpiry := sessions[token].Expiry
	sessionMu.Unlock()
	if time.Until(newExpiry) < sessionTTL-time.Hour {
		t.Fatalf("session expiry was not extended: %v remaining", time.Until(newExpiry))
	}
}

func TestRequireSessionDoesNotRenewFreshSession(t *testing.T) {
	resetSessions()
	t.Cleanup(resetSessions)

	token, err := newSessionTokenChecked("manager@example.com", "", "manager", "/bot/admin")
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/bot/admin", nil)
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: token})
	rr := httptest.NewRecorder()
	RequireSession(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})(rr, req)
	for _, cookie := range rr.Result().Cookies() {
		if cookie.Name == sessionCookieName {
			t.Fatal("fresh session was renewed unnecessarily")
		}
	}
}

func TestSessionValidationFallsBackToCacheOnStoreError(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "sessions.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.AdminSession{}); err != nil {
		t.Fatal(err)
	}
	ConfigureSessionStore(db)
	t.Cleanup(resetSessions)

	token, err := newSessionTokenChecked("manager@example.com", "", "manager", "/bot/admin")
	if err != nil {
		t.Fatal(err)
	}
	if !validSession(token) {
		t.Fatal("new persistent session was not valid")
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	if err := sqlDB.Close(); err != nil {
		t.Fatal(err)
	}
	if !validSession(token) {
		t.Fatal("transient session-store failure logged the operator out instead of using the cached session")
	}
}

func TestLogoutClearsSessionCookie(t *testing.T) {
	resetSessions()

	token := newSessionToken("manager@example.com", "jwt-token", "manager", "/bot/admin")
	req := httptest.NewRequest(http.MethodPost, "/bot/logout", nil)
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: token})
	rr := httptest.NewRecorder()

	LogoutHandler()(rr, req)

	if rr.Code != http.StatusSeeOther {
		t.Fatalf("expected redirect status, got %d", rr.Code)
	}
	if validSession(token) {
		t.Fatal("expected session to be destroyed on logout")
	}
	cookieHeader := rr.Header().Get("Set-Cookie")
	if !strings.Contains(cookieHeader, sessionCookieName+"=") || !strings.Contains(cookieHeader, "Max-Age=0") {
		t.Fatalf("expected clearing cookie, got %s", cookieHeader)
	}
}

func TestLogoutRejectsStateChangingGET(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/bot/logout", nil)
	rr := httptest.NewRecorder()
	LogoutHandler()(rr, req)
	if rr.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected GET logout to be rejected, got %d", rr.Code)
	}
}

func TestCSRFProtectionAllowsSameOriginPOST(t *testing.T) {
	resetSessions()
	token := newSessionToken("manager@example.com", "", "manager", "/bot/admin")
	req := httptest.NewRequest(http.MethodPost, "http://admin.example/bot/admin", nil)
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: token})
	req.Header.Set("Origin", "http://admin.example")
	rr := httptest.NewRecorder()
	called := false
	CSRFProtection(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true })).ServeHTTP(rr, req)
	if rr.Code != http.StatusOK || !called {
		t.Fatalf("same-origin POST must be allowed, status=%d called=%v", rr.Code, called)
	}
}

func TestCSRFProtectionRejectsCrossSiteFetchMetadata(t *testing.T) {
	resetSessions()
	token := newSessionToken("manager@example.com", "", "manager", "/bot/admin")
	req := httptest.NewRequest(http.MethodPost, "http://admin.example/bot/admin", nil)
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: token})
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	req.Header.Set("Origin", "http://admin.example")
	rr := httptest.NewRecorder()
	called := false
	CSRFProtection(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true })).ServeHTTP(rr, req)
	if rr.Code != http.StatusForbidden || called {
		t.Fatalf("cross-site Fetch Metadata must be rejected, status=%d called=%v", rr.Code, called)
	}
}

func TestCSRFProtectionOriginAndRefererValidation(t *testing.T) {
	tests := []struct {
		name       string
		origin     string
		referer    string
		forwarded  string
		remoteAddr string
		wantStatus int
	}{
		{name: "wrong origin", origin: "https://evil.example", wantStatus: http.StatusForbidden},
		{name: "correct origin", origin: "https://admin.example", forwarded: "https", remoteAddr: "127.0.0.1:12345", wantStatus: http.StatusOK},
		{name: "untrusted forwarded proto ignored", origin: "https://admin.example", forwarded: "https", remoteAddr: "198.51.100.10:12345", wantStatus: http.StatusForbidden},
		{name: "same origin referer fallback", referer: "http://admin.example/bot/admin", wantStatus: http.StatusOK},
		{name: "wrong referer fallback", referer: "http://evil.example/bot/admin", wantStatus: http.StatusForbidden},
		{name: "missing browser origin headers", wantStatus: http.StatusForbidden},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetSessions()
			token := newSessionToken("manager@example.com", "", "manager", "/bot/admin")
			req := httptest.NewRequest(http.MethodPost, "http://admin.example/bot/admin", nil)
			if tt.remoteAddr != "" {
				req.RemoteAddr = tt.remoteAddr
			}
			req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: token})
			if tt.origin != "" {
				req.Header.Set("Origin", tt.origin)
			}
			if tt.referer != "" {
				req.Header.Set("Referer", tt.referer)
			}
			if tt.forwarded != "" {
				req.Header.Set("X-Forwarded-Proto", tt.forwarded)
			}
			rr := httptest.NewRecorder()
			called := false
			CSRFProtection(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true })).ServeHTTP(rr, req)
			if rr.Code != tt.wantStatus || called != (tt.wantStatus == http.StatusOK) {
				t.Fatalf("status=%d called=%v, want status=%d", rr.Code, called, tt.wantStatus)
			}
		})
	}
}

func TestSameOriginRefererAllowsPathAndQueryButRejectsUnsafeOrigins(t *testing.T) {
	for _, tc := range []struct {
		name      string
		candidate string
		want      bool
	}{
		{name: "same origin path and query", candidate: "http://127.0.0.1:18091/bot/admin/projects?lang=ja", want: true},
		{name: "cross origin", candidate: "http://evil.example/bot/admin?lang=ja"},
		{name: "changed port", candidate: "http://127.0.0.1:18092/bot/admin"},
		{name: "userinfo", candidate: "http://admin@example.com/bot/admin"},
		{name: "malformed escape", candidate: "http://127.0.0.1:18091/%zz"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := sameOriginReferer(tc.candidate, "http://127.0.0.1:18091"); got != tc.want {
				t.Fatalf("sameOriginReferer(%q)=%v want %v", tc.candidate, got, tc.want)
			}
		})
	}
}

func TestCSRFProtectionLeavesGETAndUnauthenticatedRequestsUnchanged(t *testing.T) {
	resetSessions()
	for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodOptions} {
		req := httptest.NewRequest(method, "http://admin.example/bot/admin", nil)
		rr := httptest.NewRecorder()
		called := false
		CSRFProtection(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true })).ServeHTTP(rr, req)
		if !called || rr.Code != http.StatusOK {
			t.Fatalf("%s should remain unchanged, status=%d called=%v", method, rr.Code, called)
		}
	}
	// An unauthenticated mutation is passed through so RequireSession can
	// preserve its existing redirect behavior.
	req := httptest.NewRequest(http.MethodPost, "http://admin.example/bot/admin", nil)
	rr := httptest.NewRecorder()
	called := false
	CSRFProtection(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true })).ServeHTTP(rr, req)
	if !called || rr.Code != http.StatusOK {
		t.Fatalf("unauthenticated request should remain available to auth middleware")
	}
}

func TestSessionCookieUsesSecureForForwardedHTTPS(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/bot/login", nil)
	req.RemoteAddr = "127.0.0.1:12345"
	req.Header.Set("X-Forwarded-Proto", "https")

	cookie := sessionCookie(req, "token", int((15 * time.Minute).Seconds()))
	if !cookie.Secure {
		t.Fatal("expected secure cookie for forwarded https requests from trusted proxy")
	}
	if cookie.SameSite != http.SameSiteLaxMode {
		t.Fatalf("expected lax same-site cookie, got %v", cookie.SameSite)
	}

	untrusted := httptest.NewRequest(http.MethodGet, "/bot/login", nil)
	untrusted.RemoteAddr = "198.51.100.10:12345"
	untrusted.Header.Set("X-Forwarded-Proto", "https")
	if sessionCookie(untrusted, "token", int((15 * time.Minute).Seconds())).Secure {
		t.Fatal("expected non-secure cookie when X-Forwarded-Proto comes from untrusted peer")
	}
}

func TestSecurityHeadersMiddleware(t *testing.T) {
	handler := SecurityHeaders(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true}`))
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<html><body>admin</body></html>`))
	}))

	for _, path := range []string{"/bot/admin", "/api/setup/status"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rr := httptest.NewRecorder()
		handler.ServeHTTP(rr, req)
		if got := rr.Header().Get("X-Frame-Options"); got != "DENY" {
			t.Fatalf("%s: X-Frame-Options=%q, want DENY", path, got)
		}
		if got := rr.Header().Get("X-Content-Type-Options"); got != "nosniff" {
			t.Fatalf("%s: X-Content-Type-Options=%q, want nosniff", path, got)
		}
		if got := rr.Header().Get("Referrer-Policy"); got != "same-origin" {
			t.Fatalf("%s: Referrer-Policy=%q, want same-origin", path, got)
		}
		wantCSP := "frame-ancestors 'none'; base-uri 'self'; form-action 'self'; script-src 'self' 'unsafe-inline'"
		if got := rr.Header().Get("Content-Security-Policy"); got != wantCSP {
			t.Fatalf("%s: Content-Security-Policy=%q, want %q", path, got, wantCSP)
		}
	}
}

func TestPersistentSessionSurvivesCacheClearWithinProcessWithoutPersistingKitsuToken(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "sessions.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	if err := db.AutoMigrate(&model.AdminSession{}); err != nil {
		t.Fatal(err)
	}
	ConfigureSessionStore(db)
	t.Cleanup(resetSessions)

	token := newSessionToken("manager@example.com", "short-lived-kitsu-token", "manager", "/bot/admin")
	sessionMu.Lock()
	sessions = map[string]sessionData{}
	sessionMu.Unlock()

	req := httptest.NewRequest(http.MethodGet, "/bot/admin", nil)
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: token})
	if !validSession(token) {
		t.Fatal("expected persisted session to remain valid after process cache reset")
	}
	session, ok := currentSessionData(req)
	if !ok || session.Email != "manager@example.com" || session.Role != "manager" {
		t.Fatalf("expected persisted identity to hydrate, got %+v, ok=%v", session, ok)
	}
	if session.KitsuToken != "" {
		t.Fatal("persistent session must not hydrate a Kitsu token")
	}

	logoutReq := httptest.NewRequest(http.MethodPost, "/bot/logout", nil)
	logoutReq.AddCookie(&http.Cookie{Name: sessionCookieName, Value: token})
	logoutRecorder := httptest.NewRecorder()
	LogoutHandler()(logoutRecorder, logoutReq)
	if logoutRecorder.Code != http.StatusSeeOther {
		t.Fatalf("persistent logout status = %d, want %d", logoutRecorder.Code, http.StatusSeeOther)
	}
	if validSession(token) {
		t.Fatal("logout must invalidate the persisted session")
	}
	var sessionCount int64
	if err := db.Model(&model.AdminSession{}).Where("token_hash = ?", sessionTokenHash(token)).Count(&sessionCount).Error; err != nil {
		t.Fatal(err)
	}
	if sessionCount != 0 {
		t.Fatalf("persistent logout left %d session rows", sessionCount)
	}
}

func TestProcessDigestKeyRotationInvalidatesPersistedSession(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "sessions.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	if err := db.AutoMigrate(&model.AdminSession{}); err != nil {
		t.Fatal(err)
	}
	ConfigureSessionStore(db)
	t.Cleanup(resetSessions)

	token, err := newSessionTokenChecked("manager@example.com", "", "manager", "/bot/admin")
	if err != nil {
		t.Fatal(err)
	}
	sessionMu.Lock()
	sessions = map[string]sessionData{}
	revokedSessions = map[string]time.Time{}
	sessionMu.Unlock()
	rotateSessionDigestKey(t)

	if validSession(token) {
		t.Fatal("persisted session became valid after process digest key rotation")
	}
}

func TestPersistentSessionLogoutReportsDeleteFailureAndFailsClosed(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "sessions.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&model.AdminSession{}); err != nil {
		t.Fatal(err)
	}
	ConfigureSessionStore(db)
	t.Cleanup(resetSessions)

	token, err := newSessionTokenChecked("manager@example.com", "", "manager", "/bot/admin")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("PRAGMA query_only=ON").Error; err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	prevOut := gookitslog.Std().Output
	gookitslog.Std().Output = &logs
	t.Cleanup(func() { gookitslog.Std().Output = prevOut })

	req := httptest.NewRequest(http.MethodPost, "/bot/logout", nil)
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: token})
	rr := httptest.NewRecorder()
	LogoutHandler()(rr, req)

	if rr.Code != http.StatusInternalServerError {
		t.Fatalf("logout status = %d, want %d", rr.Code, http.StatusInternalServerError)
	}
	logOut := logs.String()
	if !strings.Contains(logOut, "ERROR") || !strings.Contains(logOut, "admin session revocation failed") {
		t.Fatalf("expected ERROR log on logout delete failure, got:\n%s", logOut)
	}
	if strings.Contains(logOut, token) {
		t.Fatalf("logout failure log must not contain raw session token")
	}
	if validSession(token) {
		t.Fatal("session remained valid in the process after revocation failure")
	}
	var sessionCount int64
	if err := db.Model(&model.AdminSession{}).Where("token_hash = ?", sessionTokenHash(token)).Count(&sessionCount).Error; err != nil {
		t.Fatal(err)
	}
	if sessionCount != 1 {
		t.Fatalf("logout delete failure left %d persisted session rows, want 1", sessionCount)
	}
	sessionMu.Lock()
	sessions = map[string]sessionData{}
	revokedSessions = map[string]time.Time{}
	sessionMu.Unlock()
	rotateSessionDigestKey(t)
	if validSession(token) {
		t.Fatal("stale persisted session became valid after digest key rotation")
	}
	if cookie := rr.Header().Get("Set-Cookie"); !strings.Contains(cookie, "Max-Age=0") {
		t.Fatalf("logout failure did not clear the browser cookie: %q", cookie)
	}
}

func TestPersistentSessionCacheObservesDatabaseRevocation(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "sessions.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.AdminSession{}); err != nil {
		t.Fatal(err)
	}
	ConfigureSessionStore(db)
	t.Cleanup(resetSessions)

	token, err := newSessionTokenChecked("manager@example.com", "", "manager", "/bot/admin")
	if err != nil {
		t.Fatal(err)
	}
	if !validSession(token) {
		t.Fatal("new persistent session was not valid")
	}
	if err := db.Where("token_hash = ?", sessionTokenHash(token)).Delete(&model.AdminSession{}).Error; err != nil {
		t.Fatal(err)
	}
	if validSession(token) {
		t.Fatal("database-revoked session remained valid from cache")
	}
}

func TestDatabaseRevocationSurvivesSessionStoreTransition(t *testing.T) {
	firstDB, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "first.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	secondDB, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "second.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	for _, db := range []*gorm.DB{firstDB, secondDB} {
		if err := db.AutoMigrate(&model.AdminSession{}); err != nil {
			t.Fatal(err)
		}
	}
	ConfigureSessionStore(firstDB)
	t.Cleanup(resetSessions)

	token, err := newSessionTokenChecked("manager@example.com", "", "manager", "/bot/admin")
	if err != nil {
		t.Fatal(err)
	}
	var staleRow model.AdminSession
	if err := firstDB.Where("token_hash = ?", sessionTokenHash(token)).First(&staleRow).Error; err != nil {
		t.Fatal(err)
	}
	if err := secondDB.Create(&staleRow).Error; err != nil {
		t.Fatal(err)
	}
	if err := firstDB.Where("token_hash = ?", sessionTokenHash(token)).Delete(&model.AdminSession{}).Error; err != nil {
		t.Fatal(err)
	}
	if validSession(token) {
		t.Fatal("database-revoked session remained valid from cache")
	}

	ConfigureSessionStore(secondDB)
	if validSession(token) {
		t.Fatal("database-revoked session became valid after switching to stale store state")
	}
}

func TestPersistentSessionExpiryOverridesCachedSession(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "sessions.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.AdminSession{}); err != nil {
		t.Fatal(err)
	}
	ConfigureSessionStore(db)
	t.Cleanup(resetSessions)

	token, err := newSessionTokenChecked("manager@example.com", "", "manager", "/bot/admin")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&model.AdminSession{}).Where("token_hash = ?", sessionTokenHash(token)).Update("expiry", time.Now().Add(-time.Minute)).Error; err != nil {
		t.Fatal(err)
	}
	if validSession(token) {
		t.Fatal("persistently expired session remained valid from cache")
	}
}

func TestPersistentRevocationSurvivesCacheReset(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "sessions.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.AdminSession{}); err != nil {
		t.Fatal(err)
	}
	ConfigureSessionStore(db)
	t.Cleanup(resetSessions)

	token, err := newSessionTokenChecked("manager@example.com", "", "manager", "/bot/admin")
	if err != nil {
		t.Fatal(err)
	}
	if err := destroySession(token); err != nil {
		t.Fatal(err)
	}
	sessionMu.Lock()
	sessions = map[string]sessionData{}
	revokedSessions = map[string]time.Time{}
	sessionMu.Unlock()
	if validSession(token) {
		t.Fatal("revoked session became valid after process cache reset")
	}
}

func TestClassifySessionPersistenceError(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{"missing table", errors.New("no such table: admin_sessions"), "schema_table_missing"},
		{"incompatible schema", errors.New("table admin_sessions has no column named token_hash"), "schema_incompatible"},
		{"readonly", errors.New("attempt to write a readonly database"), "database_readonly"},
		{"busy", errors.New("database is locked"), "database_busy"},
		{"constraint", errors.New("UNIQUE constraint failed: admin_sessions.token_hash"), "constraint_failed"},
		{"other", errors.New("driver failure"), "persistence_failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := classifySessionPersistenceError(tc.err); got != tc.want {
				t.Fatalf("classification = %q, want %q", got, tc.want)
			}
		})
	}
}

func zouFixture(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/status" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"name":"Zou","database-up":true,"event-stream-up":true,"job-queue-up":true,"key-value-store-up":true,"version":"0.11.3"}`))
			return
		}
		next(w, r)
	}
}

func TestLoginReportsAuthenticatedButSessionPersistenceFailure(t *testing.T) {
	resetSessions()
	db := newSetupStateTestDB(t) // Deliberately has no admin_sessions table.
	ConfigureSessionStore(db)
	t.Cleanup(resetSessions)

	kitsu := httptest.NewServer(zouFixture(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/auth/login" {
			t.Fatalf("unexpected Kitsu path: %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"access_token":"browser-session-token","user":{"role":"admin"}}`)
	})))
	defer kitsu.Close()

	form := url.Values{"email": {"admin@example.com"}, "password": {"not-returned"}}
	req := httptest.NewRequest(http.MethodPost, "/bot/login?lang=en", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rr := httptest.NewRecorder()
	LoginHandler(kitsu.URL)(rr, req)

	if rr.Code != http.StatusInternalServerError {
		t.Fatalf("login status = %d, want %d", rr.Code, http.StatusInternalServerError)
	}
	body := rr.Body.String()
	if !strings.Contains(body, "Kitsu authentication succeeded, but KitsuSync could not save the admin session.") {
		t.Fatalf("missing safe post-auth persistence message: %s", body)
	}
	for _, secret := range []string{"not-returned", "browser-session-token"} {
		if strings.Contains(body, secret) {
			t.Fatalf("login response exposed secret-like test value %q", secret)
		}
	}
}

func TestLoginHandlerUsesConfiguredHostAndAcceptsAdmin(t *testing.T) {
	resetSessions()
	kitsu := httptest.NewServer(zouFixture(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"access_token":"browser-session-token","user":{"role":"admin"}}`)
	})))
	defer kitsu.Close()

	form := url.Values{"hostname": {"https://unexpected.example.invalid"}, "email": {"admin@example.com"}, "password": {"not-returned"}}
	req := httptest.NewRequest(http.MethodPost, "/bot/login", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rr := httptest.NewRecorder()
	LoginHandler(kitsu.URL)(rr, req)

	if rr.Code != http.StatusSeeOther || !strings.HasPrefix(rr.Header().Get("Location"), "/bot/admin") {
		t.Fatalf("expected admin redirect, got status=%d location=%s", rr.Code, rr.Header().Get("Location"))
	}
	if strings.Contains(rr.Body.String(), "not-returned") || strings.Contains(rr.Body.String(), "browser-session-token") {
		t.Fatal("login response exposed a credential")
	}
}

func TestLoginHandlerFirstRunRejectsNonAdmin(t *testing.T) {
	resetSessions()
	kitsu := httptest.NewServer(zouFixture(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"access_token":"browser-session-token","user":{"role":"user"}}`)
	})))
	defer kitsu.Close()

	called := false
	form := url.Values{"hostname": {kitsu.URL}, "email": {"user@example.com"}, "password": {"not-returned"}}
	req := httptest.NewRequest(http.MethodPost, "/bot/login", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rr := httptest.NewRecorder()
	LoginHandler(kitsu.URL)(rr, req)

	if rr.Code != http.StatusUnauthorized || called {
		t.Fatalf("non-admin must be rejected, status=%d callback=%v", rr.Code, called)
	}
}

func TestLoginHandlerAcceptsStudioManagerAndHigherRoles(t *testing.T) {
	for _, role := range []string{"manager", " ADMIN "} {
		t.Run(strings.TrimSpace(role), func(t *testing.T) {
			resetSessions()
			kitsu := httptest.NewServer(zouFixture(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				payload, err := json.Marshal(map[string]any{"access_token": "browser-session-token", "user": map[string]any{"role": role}})
				if err != nil {
					t.Fatal(err)
				}
				w.Write(payload)
			})))
			defer kitsu.Close()

			form := url.Values{"email": {"manager@example.com"}, "password": {"not-returned"}}
			req := httptest.NewRequest(http.MethodPost, "/bot/login", strings.NewReader(form.Encode()))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			rr := httptest.NewRecorder()
			LoginHandler(kitsu.URL)(rr, req)
			if rr.Code != http.StatusSeeOther {
				t.Fatalf("expected %s role to be accepted, got %d", role, rr.Code)
			}
		})
	}
}

func newCountingLoginKitsuServer(t *testing.T) (*httptest.Server, *int) {
	t.Helper()
	calls := 0
	fixture := zouFixture(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/auth/login" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		fmt.Fprint(w, `{"access_token":"browser-session-token","user":{"role":"manager"}}`)
	}))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		fixture(w, r)
	}))
	return server, &calls
}

func newLoginPersistenceKitsuServer(t *testing.T) *httptest.Server {
	t.Helper()
	server, _ := newCountingLoginKitsuServer(t)
	return server
}

func loginRequest(values url.Values) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/bot/login", strings.NewReader(values.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return req
}

func TestLoginHandlerConfiguredAuthorityIgnoresCallerSelectedEndpoints(t *testing.T) {
	resetSessions()
	trusted, trustedCalls := newCountingLoginKitsuServer(t)
	attacker, attackerCalls := newCountingLoginKitsuServer(t)
	defer trusted.Close()
	defer attacker.Close()

	form := url.Values{
		"hostname":          {attacker.URL},
		"internal_hostname": {attacker.URL},
		"api_base_url":      {attacker.URL},
		"email":             {"manager@example.com"},
		"password":          {"not-returned"},
	}
	rr := httptest.NewRecorder()
	LoginHandler(trusted.URL)(rr, loginRequest(form))
	if rr.Code != http.StatusSeeOther || len(rr.Result().Cookies()) == 0 {
		t.Fatalf("trusted login status=%d cookies=%d", rr.Code, len(rr.Result().Cookies()))
	}
	if *trustedCalls == 0 || *attackerCalls != 0 {
		t.Fatalf("trusted requests=%d attacker requests=%d", *trustedCalls, *attackerCalls)
	}
}

func TestLoginHandlerSetupRequiredRejectsCallerSelectedFakeZou(t *testing.T) {
	for _, field := range []string{"hostname", "internal_hostname", "api_base_url"} {
		t.Run(field, func(t *testing.T) {
			resetSessions()
			fake, fakeCalls := newCountingLoginKitsuServer(t)
			defer fake.Close()
			persisted := false
			form := url.Values{field: {fake.URL}, "email": {"manager@example.com"}, "password": {"not-returned"}}
			rr := httptest.NewRecorder()
			LoginHandlerWithTrustedAuthority(func() KitsuLoginAuthority {
				return KitsuLoginAuthority{}
			}, nil, func(_, _, _ string) { persisted = true })(rr, loginRequest(form))
			if rr.Code != http.StatusServiceUnavailable || persisted || len(rr.Result().Cookies()) != 0 {
				t.Fatalf("field=%s status=%d persisted=%v cookies=%d", field, rr.Code, persisted, len(rr.Result().Cookies()))
			}
			if *fakeCalls != 0 {
				t.Fatalf("field=%s contacted attacker authority %d times", field, *fakeCalls)
			}
		})
	}
}

func TestLoginHandlerRejectsStatusDiscoveredAuthorityWithoutOperatorTrust(t *testing.T) {
	resetSessions()
	fake, fakeCalls := newCountingLoginKitsuServer(t)
	defer fake.Close()
	rr := httptest.NewRecorder()
	LoginHandlerWithTrustedAuthority(func() KitsuLoginAuthority {
		return KitsuLoginAuthority{RuntimeHost: fake.URL, Source: "local-discovered"}
	}, nil, nil)(rr, loginRequest(url.Values{"email": {"manager@example.com"}, "password": {"not-returned"}}))
	if rr.Code != http.StatusServiceUnavailable || len(rr.Result().Cookies()) != 0 {
		t.Fatalf("status=%d cookies=%d", rr.Code, len(rr.Result().Cookies()))
	}
	if *fakeCalls != 0 {
		t.Fatalf("status discovery contacted untrusted authority %d times", *fakeCalls)
	}
}

func TestLoginHandlerAcceptsOperatorEstablishedPrivateAndTailscaleAuthority(t *testing.T) {
	if got := classifyKitsuIP(netip.MustParseAddr("100.64.0.10")); got != "vpn/shared" {
		t.Fatalf("Tailscale address scope=%q", got)
	}
	resetSessions()
	private := newLoginPersistenceKitsuServer(t)
	defer private.Close()
	rr := httptest.NewRecorder()
	LoginHandlerWithTrustedAuthority(func() KitsuLoginAuthority {
		return KitsuLoginAuthority{RuntimeHost: private.URL, Source: "explicit"}
	}, nil, nil)(rr, loginRequest(url.Values{"email": {"manager@example.com"}, "password": {"not-returned"}}))
	if rr.Code != http.StatusSeeOther || len(rr.Result().Cookies()) == 0 {
		t.Fatalf("private authority status=%d cookies=%d", rr.Code, len(rr.Result().Cookies()))
	}
}

func TestLoginHandlerUsesOperatorEstablishedAPIOverride(t *testing.T) {
	resetSessions()
	trustedAPI, trustedCalls := newCountingLoginKitsuServer(t)
	attacker, attackerCalls := newCountingLoginKitsuServer(t)
	defer trustedAPI.Close()
	defer attacker.Close()
	const display = "https://public.kitsu.example.test/studio"
	var savedDisplay, savedRuntime, savedAPI string
	rr := httptest.NewRecorder()
	LoginHandlerWithTrustedAuthority(func() KitsuLoginAuthority {
		return KitsuLoginAuthority{RuntimeHost: display, APIBaseURL: trustedAPI.URL, Source: "persisted"}
	}, func() string { return display }, func(gotDisplay, gotRuntime, gotAPI string) {
		savedDisplay, savedRuntime, savedAPI = gotDisplay, gotRuntime, gotAPI
	})(rr, loginRequest(url.Values{
		"internal_hostname": {attacker.URL},
		"api_base_url":      {attacker.URL},
		"email":             {"manager@example.com"},
		"password":          {"not-returned"},
	}))
	if rr.Code != http.StatusSeeOther {
		t.Fatalf("login status=%d: %s", rr.Code, rr.Body.String())
	}
	if strings.TrimRight(savedDisplay, "/") != display || savedRuntime != display || savedAPI != trustedAPI.URL {
		t.Fatalf("persisted display=%q runtime=%q api=%q", savedDisplay, savedRuntime, savedAPI)
	}
	if *trustedCalls == 0 || *attackerCalls != 0 {
		t.Fatalf("trusted API requests=%d attacker requests=%d", *trustedCalls, *attackerCalls)
	}
}

func TestLoginHandlerWithDiscoveryRejectsInvalidOrPlaceholderManualHost(t *testing.T) {
	for _, hostname := range []string{"http://YOUR_KITSU_HOST/", "not a URL"} {
		t.Run(hostname, func(t *testing.T) {
			resetSessions()
			form := url.Values{"hostname": {hostname}, "email": {"manager@example.com"}, "password": {"not-returned"}}
			req := httptest.NewRequest(http.MethodPost, "/bot/login", strings.NewReader(form.Encode()))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			rr := httptest.NewRecorder()
			LoginHandlerWithDiscovery(func() (string, string) { return "", "" }, nil)(rr, req)
			if rr.Code != http.StatusServiceUnavailable {
				t.Fatalf("expected invalid manual endpoint to fail closed, got %d", rr.Code)
			}
		})
	}
}

func TestLoginPageNeverOffersAuthorityOverride(t *testing.T) {
	fresh := loginPageHTML("en", "", "", true, nil)
	configured := loginPageHTML("en", "", "", false, nil)
	for _, body := range []string{fresh, configured} {
		for _, field := range []string{`name="hostname"`, `name="internal_hostname"`, `name="api_base_url"`} {
			if strings.Contains(body, field) {
				t.Fatalf("login page exposed authority field %s", field)
			}
		}
	}
}

func TestLoginHandlerWithDiscoveryHidesManualHostWhenEndpointIsAvailable(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/bot/login", nil)
	rr := httptest.NewRecorder()
	LoginHandlerWithDiscovery(func() (string, string) { return "http://verified-kitsu/", "persisted" }, nil)(rr, req)
	if strings.Contains(rr.Body.String(), `name="hostname"`) {
		t.Fatal("verified discovered endpoint should not require manual URL input")
	}
}

func TestLoginPageShowsKitsuUnreachableStateOnlyWhenDiscoveryEmpty(t *testing.T) {
	db := newSetupStateTestDB(t)
	handler := LoginHandlerWithTrustedAuthority(func() KitsuLoginAuthority {
		result := DiscoverKitsuHost(db)
		return KitsuLoginAuthority{RuntimeHost: result.RuntimeHost, Source: result.Source}
	}, nil, nil)

	t.Setenv("KITSU_HOSTNAME", "")
	emptyReq := httptest.NewRequest(http.MethodGet, "/bot/login?lang=en", nil)
	emptyRR := httptest.NewRecorder()
	handler(emptyRR, emptyReq)
	emptyBody := emptyRR.Body.String()
	wantState := tr("en", "auth.kitsu_unreachable_check_config")
	if !strings.Contains(emptyBody, wantState) {
		t.Fatalf("expected login page to contain unreachable state %q when discovery is empty", wantState)
	}
	for _, field := range []string{`name="hostname"`, `name="internal_hostname"`, `name="api_base_url"`} {
		if strings.Contains(emptyBody, field) {
			t.Fatalf("login page exposed authority field %s", field)
		}
	}

	// Configured-but-dead endpoint also surfaces the unreachable state without exposing authority fields.
	dead := httptest.NewServer(kitsuProbeHandler())
	dead.Close()
	t.Setenv("KITSU_HOSTNAME", dead.URL)
	deadReq := httptest.NewRequest(http.MethodGet, "/bot/login?lang=en", nil)
	deadRR := httptest.NewRecorder()
	handler(deadRR, deadReq)
	deadBody := deadRR.Body.String()
	if !strings.Contains(deadBody, wantState) {
		t.Fatalf("expected login page to contain unreachable state %q when configured endpoint is dead", wantState)
	}
	for _, field := range []string{`name="hostname"`, `name="internal_hostname"`, `name="api_base_url"`} {
		if strings.Contains(deadBody, field) {
			t.Fatalf("login page exposed authority field %s on dead endpoint", field)
		}
	}

	kitsu := httptest.NewServer(kitsuProbeHandler())
	defer kitsu.Close()
	t.Setenv("KITSU_HOSTNAME", kitsu.URL)
	reachableReq := httptest.NewRequest(http.MethodGet, "/bot/login?lang=en", nil)
	reachableRR := httptest.NewRecorder()
	handler(reachableRR, reachableReq)
	if strings.Contains(reachableRR.Body.String(), wantState) {
		t.Fatalf("expected login page to hide unreachable state %q when Kitsu is reachable", wantState)
	}
}

func TestLoginHandlerRejectsMissingOrBelowManagerRole(t *testing.T) {
	for _, role := range []any{"supervisor", "user", "", nil} {
		t.Run(fmt.Sprintf("%v", role), func(t *testing.T) {
			resetSessions()
			kitsu := httptest.NewServer(zouFixture(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				payload, err := json.Marshal(map[string]any{"access_token": "browser-session-token", "user": map[string]any{"role": role}})
				if err != nil {
					t.Fatal(err)
				}
				w.Write(payload)
			})))
			defer kitsu.Close()

			form := url.Values{"email": {"user@example.com"}, "password": {"not-returned"}}
			req := httptest.NewRequest(http.MethodPost, "/bot/login", strings.NewReader(form.Encode()))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			rr := httptest.NewRecorder()
			LoginHandler(kitsu.URL)(rr, req)
			if rr.Code != http.StatusUnauthorized {
				t.Fatalf("expected role %v to be rejected, got %d", role, rr.Code)
			}
		})
	}
}

func TestNewSessionTokenRecentAuthRequiresExactBotEditURL(t *testing.T) {
	resetSessions()
	t.Cleanup(resetSessions)

	for _, tc := range []struct {
		name      string
		next      string
		wantGrant bool
	}{
		{"exact path and edit=1", "/bot/admin/bot?edit=1", true},
		{"exact path with extra query", "/bot/admin/bot?edit=1&lang=en", true},
		{"path suffix trick", "/bot/admin/botx?edit=1", false},
		{"nested next query trick", "/bot/x?next=/bot/admin/bot&edit=1", false},
		{"external host with matching path", "https://evil.example/bot/admin/bot?edit=1", false},
		{"protocol relative host with matching path", "//evil.example/bot/admin/bot?edit=1", false},
		{"wrong edit value", "/bot/admin/bot?edit=10", false},
		{"missing edit param", "/bot/admin/bot", false},
		{"unparseable next", "://invalid", false},
		{"empty next", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			token, err := newSessionTokenChecked("manager@example.com", "", "manager", tc.next)
			if err != nil {
				t.Fatalf("newSessionTokenChecked failed: %v", err)
			}
			sessionMu.Lock()
			session := sessions[token]
			sessionMu.Unlock()
			gotGrant := !session.BotEditUntil.IsZero()
			if gotGrant != tc.wantGrant {
				t.Fatalf("next=%q: granted=%v, want %v", tc.next, gotGrant, tc.wantGrant)
			}
		})
	}
}

func TestCSRFProtectionAllowsConfiguredExternalURLThroughNonLoopbackProxy(t *testing.T) {
	newTestDB := func(t *testing.T) *gorm.DB {
		t.Helper()
		db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "csrf.db")), &gorm.Config{})
		if err != nil {
			t.Fatalf("open db: %v", err)
		}
		if err := db.AutoMigrate(&model.Setting{}, &model.AdminSession{}); err != nil {
			t.Fatalf("migrate db: %v", err)
		}
		ConfigureSessionStore(db)
		t.Cleanup(resetSessions)
		return db
	}

	t.Run("configured external_url allows matching origin from bridge gateway", func(t *testing.T) {
		db := newTestDB(t)
		if err := model.SetSettingWithError(db, AppExternalURLSettingKey, "https://kitsusync.rigoo.jp/"); err != nil {
			t.Fatalf("set external url: %v", err)
		}
		req := httptest.NewRequest(http.MethodPost, "http://kitsusync.rigoo.jp/bot/login", strings.NewReader("email=a&password=b"))
		req.RemoteAddr = "172.17.0.1:40000"
		req.Host = "kitsusync.rigoo.jp"
		req.Header.Set("X-Forwarded-Proto", "https")
		req.Header.Set("Origin", "https://kitsusync.rigoo.jp")

		rr := httptest.NewRecorder()
		called := false
		CSRFProtection(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			called = true
			w.WriteHeader(http.StatusOK)
		})).ServeHTTP(rr, req)
		if rr.Code != http.StatusOK || !called {
			t.Fatalf("expected configured public origin to pass CSRF, status=%d called=%v body=%q", rr.Code, called, rr.Body.String())
		}
	})

	t.Run("evil origin still rejected when external_url is configured", func(t *testing.T) {
		db := newTestDB(t)
		if err := model.SetSettingWithError(db, AppExternalURLSettingKey, "https://kitsusync.rigoo.jp"); err != nil {
			t.Fatalf("set external url: %v", err)
		}
		req := httptest.NewRequest(http.MethodPost, "http://kitsusync.rigoo.jp/bot/login", strings.NewReader("email=a&password=b"))
		req.RemoteAddr = "172.17.0.1:40000"
		req.Host = "kitsusync.rigoo.jp"
		req.Header.Set("X-Forwarded-Proto", "https")
		req.Header.Set("Origin", "https://evil.example")

		rr := httptest.NewRecorder()
		called := false
		CSRFProtection(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			called = true
			w.WriteHeader(http.StatusOK)
		})).ServeHTTP(rr, req)
		if rr.Code != http.StatusForbidden || called {
			t.Fatalf("expected evil origin to return 403, status=%d called=%v", rr.Code, called)
		}
	})

	t.Run("configured external_url allows matching referer fallback", func(t *testing.T) {
		db := newTestDB(t)
		if err := model.SetSettingWithError(db, AppExternalURLSettingKey, "https://kitsusync.rigoo.jp"); err != nil {
			t.Fatalf("set external url: %v", err)
		}
		req := httptest.NewRequest(http.MethodPost, "http://kitsusync.rigoo.jp/bot/login", strings.NewReader("email=a&password=b"))
		req.RemoteAddr = "172.17.0.1:40000"
		req.Host = "kitsusync.rigoo.jp"
		req.Header.Set("X-Forwarded-Proto", "https")
		req.Header.Set("Referer", "https://kitsusync.rigoo.jp/bot/login")

		rr := httptest.NewRecorder()
		called := false
		CSRFProtection(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			called = true
			w.WriteHeader(http.StatusOK)
		})).ServeHTTP(rr, req)
		if rr.Code != http.StatusOK || !called {
			t.Fatalf("expected matching referer to pass CSRF, status=%d called=%v", rr.Code, called)
		}
	})

	t.Run("falls back to observed_public_url when external_url is unset", func(t *testing.T) {
		db := newTestDB(t)
		if err := model.SetSettingWithError(db, AppObservedPublicURLSettingKey, "https://kitsusync.rigoo.jp"); err != nil {
			t.Fatalf("set observed url: %v", err)
		}
		req := httptest.NewRequest(http.MethodPost, "http://kitsusync.rigoo.jp/bot/login", strings.NewReader("email=a&password=b"))
		req.RemoteAddr = "172.17.0.1:40000"
		req.Host = "kitsusync.rigoo.jp"
		req.Header.Set("X-Forwarded-Proto", "https")
		req.Header.Set("Origin", "https://kitsusync.rigoo.jp")

		rr := httptest.NewRecorder()
		called := false
		CSRFProtection(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			called = true
			w.WriteHeader(http.StatusOK)
		})).ServeHTTP(rr, req)
		if rr.Code != http.StatusOK || !called {
			t.Fatalf("expected observed_public_url fallback to pass CSRF, status=%d called=%v", rr.Code, called)
		}
	})
}

func TestSessionCookieUsesSecureForConfiguredPublicHTTPSOrigin(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "cookie.db")), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&model.Setting{}, &model.AdminSession{}); err != nil {
		t.Fatalf("migrate db: %v", err)
	}
	ConfigureSessionStore(db)
	t.Cleanup(resetSessions)

	if err := model.SetSettingWithError(db, AppExternalURLSettingKey, "https://kitsusync.rigoo.jp/"); err != nil {
		t.Fatalf("set external url: %v", err)
	}

	publicReq := httptest.NewRequest(http.MethodPost, "http://kitsusync.rigoo.jp/bot/login", nil)
	publicReq.RemoteAddr = "172.17.0.1:40000"
	publicReq.Host = "kitsusync.rigoo.jp"
	publicReq.Header.Set("X-Forwarded-Proto", "https")
	if !sessionCookie(publicReq, "token", int((15 * time.Minute).Seconds())).Secure {
		t.Fatal("expected Secure cookie when Host matches configured https public origin")
	}

	localReq := httptest.NewRequest(http.MethodPost, "http://localhost:8090/bot/login", nil)
	localReq.RemoteAddr = "172.17.0.1:40000"
	localReq.Host = "localhost:8090"
	if sessionCookie(localReq, "token", int((15 * time.Minute).Seconds())).Secure {
		t.Fatal("expected non-Secure cookie for local HTTP Host even when external_url is https")
	}
}

func TestSessionDigestKeyPersistsAcrossLoadsAndRestarts(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(RuntimeSecretKeyFileEnv, filepath.Join(dir, "runtime-secret.key"))

	previousKey := sessionDigestKey
	t.Cleanup(func() {
		sessionDigestKey = previousKey
		resetSessions()
	})

	first := loadOrCreateSessionDigestKey()
	if len(first) != sha256.Size {
		t.Fatalf("first key length = %d, want %d", len(first), sha256.Size)
	}
	second := loadOrCreateSessionDigestKey()
	if !bytes.Equal(first, second) {
		t.Fatal("two successive loadOrCreateSessionDigestKey calls returned different keys")
	}

	db, err := gorm.Open(sqlite.Open(filepath.Join(dir, "sessions.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	if err := db.AutoMigrate(&model.AdminSession{}); err != nil {
		t.Fatal(err)
	}

	ConfigureSessionStore(db)
	token, err := newSessionTokenChecked("manager@example.com", "", "manager", "/bot/admin")
	if err != nil {
		t.Fatal(err)
	}

	// Simulate a process restart: clear in-memory caches and reconfigure the store.
	resetSessions()
	sessionDigestKey = newSessionDigestKey()
	ConfigureSessionStore(db)
	if !validSession(token) {
		t.Fatal("persisted session failed validation after simulated restart with persisted digest key")
	}
}

func TestSessionDigestKeyCreatedWithOwnerOnlyPermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix file mode bits are not available on Windows")
	}
	dir := t.TempDir()
	t.Setenv(RuntimeSecretKeyFileEnv, filepath.Join(dir, "runtime-secret.key"))

	key := loadOrCreateSessionDigestKey()
	if len(key) != sha256.Size {
		t.Fatalf("key length = %d, want %d", len(key), sha256.Size)
	}
	info, err := os.Stat(filepath.Join(dir, sessionDigestKeyFile))
	if err != nil {
		t.Fatalf("stat session-digest.key: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0600 {
		t.Fatalf("session-digest.key permissions = %04o, want 0600", perm)
	}
}

func TestSessionDigestKeyFallsBackOnWrongLengthOrUnreadableFile(t *testing.T) {
	t.Run("wrong length quarantines corrupt file and creates fresh key", func(t *testing.T) {
		dir := t.TempDir()
		t.Setenv(RuntimeSecretKeyFileEnv, filepath.Join(dir, "runtime-secret.key"))
		keyPath := filepath.Join(dir, sessionDigestKeyFile)
		corrupt := []byte("too-short")
		if err := os.WriteFile(keyPath, corrupt, 0600); err != nil {
			t.Fatal(err)
		}

		key := loadOrCreateSessionDigestKey()
		if len(key) != sha256.Size {
			t.Fatalf("healed key length = %d, want %d", len(key), sha256.Size)
		}
		quarantined, err := os.ReadFile(keyPath + ".corrupt")
		if err != nil {
			t.Fatalf("expected quarantined corrupt file: %v", err)
		}
		if !bytes.Equal(quarantined, corrupt) {
			t.Fatalf("quarantined corrupt file = %q, want %q", quarantined, corrupt)
		}
		persisted, err := os.ReadFile(keyPath)
		if err != nil {
			t.Fatalf("expected fresh session digest key file: %v", err)
		}
		if !bytes.Equal(persisted, key) {
			t.Fatalf("persisted key does not match returned key")
		}
		again := loadOrCreateSessionDigestKey()
		if !bytes.Equal(again, key) {
			t.Fatalf("subsequent loadOrCreateSessionDigestKey did not reuse healed key")
		}
	})

	t.Run("unreadable path falls back without error", func(t *testing.T) {
		dir := t.TempDir()
		t.Setenv(RuntimeSecretKeyFileEnv, filepath.Join(dir, "runtime-secret.key"))
		keyPath := filepath.Join(dir, sessionDigestKeyFile)
		if err := os.Mkdir(keyPath, 0700); err != nil {
			t.Fatal(err)
		}

		key := loadOrCreateSessionDigestKey()
		if len(key) != sha256.Size {
			t.Fatalf("fallback key length = %d, want %d", len(key), sha256.Size)
		}
	})
}
