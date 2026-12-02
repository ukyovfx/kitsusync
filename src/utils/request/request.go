package request

import (
	"app/src/utils/debug"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gookit/slog"
)

type VerifiedOrigin struct {
	BaseURL   string
	PinnedIPs []netip.Addr
}

var verifiedOrigin = struct {
	sync.RWMutex
	origin VerifiedOrigin
}{}

// ConfigureVerifiedOrigin installs the authority already verified by setup.
// Credential-bearing polling fails closed when its target leaves this origin.
const responseSizeWarnPercent = 70

var (
	lastResponseBodyBytes        atomic.Int64
	maxResponseBodyBytesRecorded atomic.Int64
	responseSizeWarnMu           sync.RWMutex
	responseSizeWarnHook         func(url string, bytes, limit int64)
)

// LastResponseBodyBytes returns the byte length of the most recent HTTP
// response body read by DoWithError.
func LastResponseBodyBytes() int64 {
	return lastResponseBodyBytes.Load()
}

// MaxResponseBodyBytes returns the largest HTTP response body byte length
// observed by DoWithError since process start.
func MaxResponseBodyBytes() int64 {
	return maxResponseBodyBytesRecorded.Load()
}

func recordResponseSize(n int64) {
	lastResponseBodyBytes.Store(n)
	for {
		cur := maxResponseBodyBytesRecorded.Load()
		if n <= cur {
			return
		}
		if maxResponseBodyBytesRecorded.CompareAndSwap(cur, n) {
			return
		}
	}
}

func ConfigureVerifiedOrigin(origin VerifiedOrigin) error {
	u, err := url.Parse(strings.TrimSpace(origin.BaseURL))
	if err != nil || u.Scheme == "" || u.Hostname() == "" || len(origin.PinnedIPs) == 0 {
		return fmt.Errorf("verified Kitsu origin is invalid")
	}
	verifiedOrigin.Lock()
	verifiedOrigin.origin = VerifiedOrigin{BaseURL: u.Scheme + "://" + u.Host, PinnedIPs: append([]netip.Addr(nil), origin.PinnedIPs...)}
	verifiedOrigin.Unlock()
	return nil
}

func configuredVerifiedOrigin() VerifiedOrigin {
	verifiedOrigin.RLock()
	defer verifiedOrigin.RUnlock()
	return VerifiedOrigin{BaseURL: verifiedOrigin.origin.BaseURL, PinnedIPs: append([]netip.Addr(nil), verifiedOrigin.origin.PinnedIPs...)}
}

// Do は JWT 付き HTTP リクエストを実行し、レスポンスボディを文字列で返す。
//
// 失敗時は slog.Error を出してから空文字列を返す（slog.Fatal は使わない）。
// 一時的なネットワーク障害・5xx・429 に対してはリトライ＋指数バックオフを行う。
// 4xx（429 を除く）は永続的エラーとみなし即座に返る。
// リトライするのは冪等なメソッド（GET/HEAD）だけで、POST/PUT/PATCH/DELETE は
// 書き込みの重複を避けるため 1 回だけ送信する。
func Do(token, method, url string, payload, unmarshal interface{}) string {
	body, _ := DoWithError(context.Background(), token, method, url, payload, unmarshal)
	return body
}

// DoWithError executes the same bounded-retry request as Do, while preserving
// the failure outcome for callers that must distinguish an empty response from
// an unsuccessful request.
func DoWithError(ctx context.Context, token, method, url string, payload, unmarshal interface{}) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	maxAttempts := 3
	if !isIdempotentMethod(method) {
		maxAttempts = 1
	}

	// payload の JSON 化は一度だけ行う（ループ内で bytes.NewBuffer でコピーして再利用）
	var payloadBytes []byte
	if payload != nil {
		var err error
		payloadBytes, err = json.Marshal(payload)
		if err != nil {
			slog.Error("request.Do: marshal payload failed", "err", err, "url", redactURL(url))
			return "", fmt.Errorf("marshal payload: %w", err)
		}
	}

	var lastErr error
	for attempt := 0; attempt < maxAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if attempt > 0 {
			delay := retryDelays[attempt-1]
			slog.Warn("request.Do: transient failure — retrying",
				"attempt", attempt+1,
				"maxAttempts", maxAttempts,
				"delay", delay,
				"url", redactURL(url))
			// A shutdown must not wait out the backoff.
			select {
			case <-ctx.Done():
				return "", ctx.Err()
			case <-time.After(delay):
			}
		}

		// body は試行ごとに新しい Reader を作成する（io.Reader は一度読むと使い切り）
		var body *bytes.Buffer
		if payloadBytes != nil {
			body = bytes.NewBuffer(payloadBytes)
		}

		result := attemptOnce(ctx, token, method, url, body, unmarshal)
		switch result.status {
		case statusSuccess:
			return result.body, nil
		case statusPermanent:
			// 4xx 等の永続エラーはリトライ不要
			return "", result.err
		case statusTransient:
			// 次のループでリトライ
			lastErr = result.err
			continue
		}
	}

	slog.Error("request.Do: all attempts exhausted", "url", redactURL(url), "maxAttempts", maxAttempts)
	return "", fmt.Errorf("request failed after %d attempts: %w", maxAttempts, lastErr)
}

// retryDelays は試行間の待機時間（2s → 6s）。テストから短縮できるよう var にしている。
var retryDelays = []time.Duration{2 * time.Second, 6 * time.Second}

// DefaultMaxResponseBodyBytes はレスポンス本文の既定上限（64 MiB）。
// 大規模プロジェクトでは全エンティティ/全タスクの JSON が 4 MiB を超えるため、
// 旧来の 4 MiB 固定値では切り捨てられた JSON が decode エラーになっていた（F1）。
const DefaultMaxResponseBodyBytes int64 = 64 << 20

var maxResponseBodyBytes = DefaultMaxResponseBodyBytes

// ConfigureMaxResponseBodyLimit はレスポンス本文の上限（バイト）を上書きする。
// conf.toml の kitsu.maxResponseMB（MiB 単位）を main から反映するためのもの。
// 非正の値は拒否し、既定値のままにする。
func ConfigureMaxResponseBodyLimit(maxBytes int64) error {
	if maxBytes <= 0 {
		return fmt.Errorf("response body limit must be positive, got %d", maxBytes)
	}
	maxResponseBodyBytes = maxBytes
	return nil
}

// isIdempotentMethod は自動リトライしても書き込みが重複しないメソッドかを返す。
func isIdempotentMethod(method string) bool {
	switch strings.ToUpper(method) {
	case http.MethodGet, http.MethodHead:
		return true
	}
	return false
}

// redactURL はログ出力用に URL からクエリ・フラグメント・userinfo を除く。
func redactURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "(invalid url)"
	}
	u.RawQuery = ""
	u.Fragment = ""
	u.User = nil
	return u.String()
}

// redactErr は *url.Error に埋め込まれた URL からクエリ等を除く（ログ・戻り値の漏洩防止）。
func redactErr(err error) error {
	var uerr *url.Error
	if errors.As(err, &uerr) {
		return &url.Error{Op: uerr.Op, URL: redactURL(uerr.URL), Err: uerr.Err}
	}
	return err
}

// pinnedTransportIdleTimeout bounds how long a reused keep-alive connection may
// sit idle before it is closed.
const pinnedTransportIdleTimeout = 90 * time.Second

var pinnedTransportCache struct {
	sync.Mutex
	key       string
	transport *http.Transport
}

// pinnedTransport returns a shared Transport dialing only the verified IPs, so
// connections are reused across requests. The cache is keyed by the pinned IP
// list: when the verified origin changes, a new Transport replaces the old one
// and the old one's idle connections are closed.
func pinnedTransport(ips []netip.Addr) *http.Transport {
	parts := make([]string, len(ips))
	for i, ip := range ips {
		parts[i] = ip.String()
	}
	key := strings.Join(parts, ",")

	pinnedTransportCache.Lock()
	defer pinnedTransportCache.Unlock()
	if pinnedTransportCache.transport != nil && pinnedTransportCache.key == key {
		return pinnedTransportCache.transport
	}
	if pinnedTransportCache.transport != nil {
		pinnedTransportCache.transport.CloseIdleConnections()
	}
	pinnedTransportCache.key = key
	pinnedTransportCache.transport = &http.Transport{
		Proxy:           nil,
		TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12},
		DialContext:     pinnedDialer(ips),
		IdleConnTimeout: pinnedTransportIdleTimeout,
	}
	return pinnedTransportCache.transport
}

type attemptStatus int

const (
	statusSuccess   attemptStatus = iota
	statusTransient               // リトライすべき一時エラー
	statusPermanent               // リトライ不要な永続エラー
)

type attemptResult struct {
	status attemptStatus
	body   string
	err    error
}

func attemptOnce(ctx context.Context, token, method, url string, body *bytes.Buffer, unmarshal interface{}) attemptResult {
	origin := configuredVerifiedOrigin()
	target, err := urlpkgParse(url)
	if err != nil {
		return attemptResult{status: statusPermanent, err: fmt.Errorf("create request: invalid URL")}
	}
	if token != "" && (origin.BaseURL == "" || !sameOrigin(origin.BaseURL, target)) {
		return attemptResult{status: statusPermanent, err: fmt.Errorf("verified Kitsu origin required")}
	}
	client := &http.Client{
		Timeout:   30 * time.Second,
		Transport: pinnedTransport(origin.PinnedIPs),
		// Legacy Kitsu callers must never replay bearer credentials to a
		// redirect target. Callers receive the original 3xx as a failure.
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse },
	}

	var req *http.Request
	if body != nil {
		req, err = http.NewRequestWithContext(ctx, method, url, body)
	} else {
		req, err = http.NewRequestWithContext(ctx, method, url, nil)
	}
	if err != nil {
		err = redactErr(err)
		slog.Error("request.Do: NewRequest failed", "err", err, "url", redactURL(url))
		return attemptResult{status: statusPermanent, err: fmt.Errorf("create request: %w", err)}
	}

	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	resp, err := client.Do(req)
	if err != nil {
		err = redactErr(err)
		// A cancelled shutdown is not a transient network failure.
		if ctxErr := ctx.Err(); ctxErr != nil {
			return attemptResult{status: statusPermanent, err: ctxErr}
		}
		slog.Error("request.Do: client.Do failed", "err", err, "method", method, "url", redactURL(url))
		return attemptResult{status: statusTransient, err: fmt.Errorf("send request: %w", err)}
	}
	defer resp.Body.Close()

	limit := maxResponseBodyBytes
	respBody, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		slog.Error("request.Do: read body failed", "err", err, "url", redactURL(url))
		return attemptResult{status: statusTransient, err: fmt.Errorf("read response: %w", err)}
	}
	if int64(len(respBody)) > limit {
		// 上限超過は同じ URL では再試行しても無駄なので永続エラー扱いにする。
		// 旧来は黙って切り捨てて decode エラーになっていた（F1）。
		slog.Error("request.Do: response too large",
			"error_class", "response_too_large",
			"limit", limit,
			"url", redactURL(url))
		return attemptResult{status: statusPermanent, err: fmt.Errorf("response too large (limit=%d bytes)", limit)}
	}
	bodySize := int64(len(respBody))
	recordResponseSize(bodySize)
	if limit > 0 && bodySize*100 > limit*responseSizeWarnPercent {
		redacted := redactURL(url)
		slog.Warn("request.Do: response size approaching limit",
			"error_class", "response_size_high",
			"bytes", bodySize,
			"limit", limit,
			"percent", bodySize*100/limit,
			"url", redacted)
		responseSizeWarnMu.RLock()
		hook := responseSizeWarnHook
		responseSizeWarnMu.RUnlock()
		if hook != nil {
			hook(redacted, bodySize, limit)
		}
	}

	if os.Getenv("Debug") == "true" {
		debug.Info(resp, respBody)
	}

	// 429 Too Many Requests — 一時的なレート制限
	if resp.StatusCode == 429 {
		slog.Warn("request.Do: rate limited (429)",
			"url", redactURL(url),
			"retryAfter", resp.Header.Get("Retry-After"))
		return attemptResult{status: statusTransient, err: fmt.Errorf("HTTP status %d", resp.StatusCode)}
	}

	// 5xx — サーバーサイドの一時障害
	if resp.StatusCode >= 500 {
		slog.Error("request.Do: 5xx response",
			"status", resp.StatusCode,
			"method", method,
			"url", redactURL(url))
		return attemptResult{status: statusTransient, err: fmt.Errorf("HTTP status %d", resp.StatusCode)}
	}

	// その他の非 2xx（4xx 等）— 永続エラー
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		slog.Error("request.Do: non-2xx response",
			"status", resp.StatusCode,
			"method", method,
			"url", redactURL(url))
		return attemptResult{status: statusPermanent, err: fmt.Errorf("HTTP status %d", resp.StatusCode)}
	}

	// 成功
	if unmarshal != nil {
		if err := json.Unmarshal(respBody, &unmarshal); err != nil {
			slog.Error("request.Do: unmarshal failed", "err", err, "url", redactURL(url))
			return attemptResult{status: statusPermanent, err: fmt.Errorf("decode response: %w", err)}
		}
	}

	return attemptResult{status: statusSuccess, body: string(respBody)}
}

func urlpkgParse(raw string) (*url.URL, error) { return url.Parse(raw) }

func sameOrigin(raw string, target *url.URL) bool {
	origin, err := url.Parse(raw)
	return err == nil && origin.Scheme == target.Scheme && strings.EqualFold(origin.Host, target.Host)
}

func pinnedDialer(ips []netip.Addr) func(context.Context, string, string) (net.Conn, error) {
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		if len(ips) == 0 {
			return nil, fmt.Errorf("verified Kitsu origin required")
		}
		_, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		return (&net.Dialer{Timeout: 2 * time.Second}).DialContext(ctx, network, net.JoinHostPort(ips[0].String(), port))
	}
}
