package setup

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"app/src/model"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func trustedProxyTestDB(t *testing.T, cidrs string) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "proxy.db")), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&model.Setting{}, &model.AdminSession{}); err != nil {
		t.Fatalf("migrate db: %v", err)
	}
	if cidrs != "" {
		if err := model.SetSettingWithError(db, AppTrustedProxyCIDRsSettingKey, cidrs); err != nil {
			t.Fatalf("set cidrs: %v", err)
		}
	}
	ConfigureSessionStore(db)
	t.Cleanup(resetSessions)
	return db
}

func forwardedRequest(remoteAddr string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "http://kitsusync.example/bot/login", nil)
	req.RemoteAddr = remoteAddr
	req.Host = "kitsusync.example"
	req.Header.Set("X-Real-IP", "203.0.113.7")
	req.Header.Set("X-Forwarded-Proto", "https")
	return req
}

func TestTrustedProxyCIDRsTrustedAndUntrustedPeers(t *testing.T) {
	trustedProxyTestDB(t, "172.17.0.0/16, 10.1.2.3 ,not-a-cidr")

	for _, tc := range []struct {
		name       string
		remoteAddr string
		wantSource string
		wantKey    string
		wantHTTPS  bool
	}{
		{name: "loopback", remoteAddr: "127.0.0.1:5000", wantSource: peerSourceLoopback, wantKey: "forwarded:203.0.113.7", wantHTTPS: true},
		{name: "inside configured CIDR", remoteAddr: "172.17.0.1:40000", wantSource: peerSourceTrustedProxy, wantKey: "forwarded:203.0.113.7", wantHTTPS: true},
		{name: "single host entry", remoteAddr: "10.1.2.3:40000", wantSource: peerSourceTrustedProxy, wantKey: "forwarded:203.0.113.7", wantHTTPS: true},
		{name: "outside every CIDR", remoteAddr: "172.18.0.1:40000", wantSource: peerSourceDirect, wantKey: "direct:172.18.0.1"},
		{name: "public peer", remoteAddr: "198.51.100.10:40000", wantSource: peerSourceDirect, wantKey: "direct:198.51.100.10"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := forwardedRequest(tc.remoteAddr)
			if got := classifyPeerSource(req); got != tc.wantSource {
				t.Fatalf("source = %q, want %q", got, tc.wantSource)
			}
			if got := loginPeerKey(req); got != tc.wantKey {
				t.Fatalf("login key = %q, want %q", got, tc.wantKey)
			}
			if got := isHTTPSRequest(req); got != tc.wantHTTPS {
				t.Fatalf("https = %v, want %v", got, tc.wantHTTPS)
			}
		})
	}
}

// With the setting empty the behavior is exactly the old one: loopback only.
func TestTrustedProxyCIDRsEmptyKeepsLoopbackOnly(t *testing.T) {
	trustedProxyTestDB(t, "")

	if got := classifyPeerSource(forwardedRequest("172.17.0.1:40000")); got != peerSourceDirect {
		t.Fatalf("bridge peer source = %q, want direct", got)
	}
	if got := classifyPeerSource(forwardedRequest("127.0.0.1:40000")); got != peerSourceLoopback {
		t.Fatalf("loopback peer source = %q, want loopback", got)
	}
	if got := loginPeerKey(forwardedRequest("172.17.0.1:40000")); got != "direct:172.17.0.1" {
		t.Fatalf("login key = %q", got)
	}
}

func TestTrustedProxyCIDRsAreSharedLoginBudgetSeparatedByForwardedClient(t *testing.T) {
	trustedProxyTestDB(t, "172.17.0.0/16")

	first := forwardedRequest("172.17.0.1:40000")
	second := forwardedRequest("172.17.0.1:40001")
	second.Header.Set("X-Real-IP", "203.0.113.8")
	if loginPeerKey(first) == loginPeerKey(second) {
		t.Fatal("two clients behind a trusted proxy must not share one login budget")
	}
}

func TestAppTrustedProxyCIDRsParsing(t *testing.T) {
	db := trustedProxyTestDB(t, " 192.168.0.5/24 , ::1 ,, bogus, 10.0.0.1")
	got := AppTrustedProxyCIDRs(db)
	var rendered []string
	for _, prefix := range got {
		rendered = append(rendered, prefix.String())
	}
	if want := "192.168.0.0/24,::1/128,10.0.0.1/32"; strings.Join(rendered, ",") != want {
		t.Fatalf("prefixes = %v, want %s", rendered, want)
	}
	if len(AppTrustedProxyCIDRs(nil)) != 0 {
		t.Fatal("nil db must yield no CIDRs")
	}
}
