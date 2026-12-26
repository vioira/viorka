package httpapi

import (
	"context"
	"encoding/base64"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"golang.org/x/net/http/httpguts"
)

const (
	agentSourceBurst    = 120
	agentGlobalBurst    = 600
	maxAgentAuthLookups = 64
)

type agentHandshakeLimits struct {
	mu              sync.Mutex
	sources, global rateBucketGroup
	lookups         int
}

// Charge attempts before parsing credentials or accessing the session store.
// No bearer or node identifiers are used as keys.
func (l *agentHandshakeLimits) acquire(source string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.sources.take(source, now, agentSourceBurst, 600) || !l.global.take("", now, agentGlobalBurst, 3600) || l.lookups >= maxAgentAuthLookups {
		return false
	}
	l.lookups++
	return true
}

func (l *agentHandshakeLimits) release() {
	l.mu.Lock()
	l.lookups--
	l.mu.Unlock()
}

func (a *api) agentRequest(w http.ResponseWriter, r *http.Request) bool {
	if r.URL.RawQuery != "" || r.URL.ForceQuery || len(r.Header.Values("Origin")) != 0 || len(r.Header.Values("Cookie")) != 0 {
		fail(w, 403, "forbidden", "Agent 接口不接受浏览器凭据或查询参数")
		return false
	}
	return a.checkAgentUserAgent(w, r)
}

func (a *api) agentWebSocket(w http.ResponseWriter, r *http.Request) {
	headers := r.Header.Values("Authorization")
	r.Header.Del("Authorization")
	if !a.agentHandshakes.acquire(a.requestIP(r), time.Now()) {
		w.Header().Set("Retry-After", "1")
		fail(w, 429, "rate_limited", "握手请求过于频繁，请稍后重试")
		return
	}
	// Release the lookup slot before entering the long-lived Gateway.
	token, node, expires := a.authenticateUpgrade(w, r, headers)
	if token != "" {
		a.Gateway.Serve(w, r, token, node, expires)
	}
}

func (a *api) authenticateUpgrade(w http.ResponseWriter, r *http.Request, headers []string) (string, string, time.Time) {
	defer a.agentHandshakes.release()
	if !a.agentRequest(w, r) {
		return "", "", time.Time{}
	}
	var token string
	if len(headers) == 1 {
		scheme, value, ok := strings.Cut(headers[0], " ")
		if ok && strings.EqualFold(scheme, "Bearer") && len(value) == 64 && strings.Trim(value, "0123456789abcdef") == "" {
			token = value
		}
	}
	if token == "" {
		problem(w, auth.ErrUnauthorized)
		return "", "", time.Time{}
	}
	// Reject malformed upgrades locally. The WebSocket library can otherwise
	// include client-supplied header values in its HTTP error response.
	if !validAgentUpgrade(r) {
		fail(w, 400, "invalid_request", "无效的 WebSocket 握手")
		return "", "", time.Time{}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	node, expires, err := a.Agents.Authenticate(ctx, token)
	if err != nil {
		problem(w, err)
		return "", "", time.Time{}
	}
	return token, node, expires
}

func validAgentUpgrade(r *http.Request) bool {
	if r.Method != http.MethodGet || !r.ProtoAtLeast(1, 1) || r.ContentLength != 0 || len(r.TransferEncoding) != 0 ||
		!httpguts.HeaderValuesContainsToken(r.Header.Values("Connection"), "Upgrade") ||
		!httpguts.HeaderValuesContainsToken(r.Header.Values("Upgrade"), "websocket") ||
		len(r.Header.Values("Sec-WebSocket-Version")) != 1 || r.Header.Get("Sec-WebSocket-Version") != "13" {
		return false
	}
	keys := r.Header.Values("Sec-WebSocket-Key")
	if len(keys) != 1 || len(keys[0]) != 24 {
		return false
	}
	key, err := base64.StdEncoding.Strict().DecodeString(keys[0])
	return err == nil && len(key) == 16
}
