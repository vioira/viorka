package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/auth"
)

type agentHandshakeRepo struct {
	auth.AgentRepository
	reads int
	hash  string
}

func (s *agentHandshakeRepo) AgentSession(ctx context.Context, hash string) (string, time.Time, error) {
	if _, ok := ctx.Deadline(); !ok {
		panic("unbounded session lookup")
	}
	s.reads++
	s.hash = hash
	return "", time.Time{}, auth.ErrUnauthorized
}

func agentUpgradeRequest(token string) *http.Request {
	r := httptest.NewRequest("GET", "/api/v1/agents/ws", nil)
	r.Header.Set("Connection", "keep-alive, Upgrade")
	r.Header.Set("Upgrade", "websocket")
	r.Header.Set("Sec-WebSocket-Version", "13")
	r.Header.Set("Sec-WebSocket-Key", "dGhlIHNhbXBsZSBub25jZQ==")
	r.Header.Set("Authorization", "Bearer "+token)
	return r
}

func TestAgentHandshakeBoundary(t *testing.T) {
	token := auth.Random()
	repo := new(agentHandshakeRepo)
	a := &api{Dependencies: Dependencies{Agents: auth.NewAgents(repo)}}
	for _, tc := range []struct {
		name   string
		change func(*http.Request)
		status int
	}{
		{"missing", func(r *http.Request) { r.Header.Del("Authorization") }, 401},
		{"bare", func(r *http.Request) { r.Header.Set("Authorization", token) }, 401},
		{"duplicate", func(r *http.Request) { r.Header.Add("Authorization", "Bearer "+token) }, 401},
		{"scheme", func(r *http.Request) { r.Header.Set("Authorization", "Basic "+token) }, 401},
		{"whitespace", func(r *http.Request) { r.Header.Set("Authorization", "Bearer  "+token) }, 401},
		{"nonhex", func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+strings.Repeat("g", 64)) }, 401},
		{"cookie", func(r *http.Request) { r.Header.Set("Cookie", "session="+token) }, 403},
		{"origin", func(r *http.Request) { r.Header["Origin"] = []string{"", "https://example.org"} }, 403},
		{"query", func(r *http.Request) { r.URL.RawQuery = "token=" + token }, 403},
		{"empty query", func(r *http.Request) { r.URL.ForceQuery = true }, 403},
		{"body", func(r *http.Request) { r.ContentLength = 1 }, 400},
		{"chunked", func(r *http.Request) { r.TransferEncoding = []string{"chunked"} }, 400},
		{"key", func(r *http.Request) { r.Header.Set("Sec-WebSocket-Key", token) }, 400},
		{"version", func(r *http.Request) { r.Header.Set("Sec-WebSocket-Version", token) }, 400},
		{"upgrade", func(r *http.Request) { r.Header.Del("Upgrade") }, 400},
		{"head", func(r *http.Request) { r.Method = "HEAD" }, 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := agentUpgradeRequest(token)
			tc.change(r)
			w := httptest.NewRecorder()
			a.agentWebSocket(w, r)
			if w.Code != tc.status || repo.reads != 0 || a.agentHandshakes.lookups != 0 {
				t.Fatalf("status=%d reads=%d in flight=%d", w.Code, repo.reads, a.agentHandshakes.lookups)
			}
			if r.Header.Get("Authorization") != "" || strings.Contains(w.Body.String()+fmt.Sprint(w.Header()), token) {
				t.Fatal("credential retained or echoed")
			}
		})
	}
	r := agentUpgradeRequest(token)
	r.Header.Set("Authorization", "bearer "+token)
	w := httptest.NewRecorder()
	a.agentWebSocket(w, r)
	if w.Code != 401 || repo.reads != 1 || repo.hash != auth.Hash(token) || a.agentHandshakes.lookups != 0 {
		t.Fatal("valid header must reach exactly one bounded session lookup")
	}
}

func TestAgentBootstrapRejectsBrowserAndQuery(t *testing.T) {
	h := NewRouter(Dependencies{})
	for _, path := range []string{"register", "enroll", "challenge", "session"} {
		for _, field := range []string{"Origin", "Cookie", "query"} {
			r := httptest.NewRequest("POST", "/api/v1/agents/"+path, nil)
			if field == "query" {
				r.URL.RawQuery = "token=secret"
			} else {
				r.Header.Set(field, "secret")
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != 403 || strings.Contains(w.Body.String(), "secret") || w.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("%s %s status=%d", path, field, w.Code)
			}
		}
	}
}

func TestAgentHandshakeBudgets(t *testing.T) {
	var l agentHandshakeLimits
	now := time.Now()
	take := func(ip string, at time.Time) bool {
		if !l.acquire(ip, at) {
			return false
		}
		l.release()
		return true
	}
	for i := range agentGlobalBurst {
		if !take(fmt.Sprint(i/agentSourceBurst), now) {
			t.Fatalf("early rejection %d", i)
		}
		if i == agentSourceBurst-1 && take("0", now) {
			t.Fatal("source burst exceeded")
		}
	}
	if take("another", now) || !take("0", now.Add(time.Second)) {
		t.Fatal("global limit or refill failed")
	}
	// Distinct sources must stay bounded even while global admission is exhausted.
	for i := range maxRateIdentities + 10 {
		if l.acquire(fmt.Sprint(i), now.Add(time.Second)) {
			l.release()
		}
	}
	if len(l.sources.buckets) != maxRateIdentities {
		t.Fatal("source capacity", len(l.sources.buckets))
	}
	if !take("fresh", now.Add(2*time.Minute)) || len(l.sources.buckets) != 1 {
		t.Fatal("inactive sources were retained")
	}
}

func TestAgentHandshakeConcurrentAdmission(t *testing.T) {
	var l agentHandshakeLimits
	var accepted atomic.Int32
	var wg sync.WaitGroup
	now := time.Now()
	for range maxAgentAuthLookups + 10 {
		wg.Go(func() {
			if l.acquire("source", now) {
				accepted.Add(1)
			}
		})
	}
	wg.Wait()
	if accepted.Load() != maxAgentAuthLookups {
		t.Fatal("concurrent lookup limit", accepted.Load())
	}
	l.release()
	if !l.acquire("source", now) {
		t.Fatal("slot not reusable")
	}
}

func TestAgentHandshakeTrustedSourceAndRetry(t *testing.T) {
	a := &api{Dependencies: Dependencies{TrustedProxies: []netip.Prefix{netip.MustParsePrefix("192.0.2.0/24")}}}
	// Freeze the bucket's refill time to avoid relying on machine speed.
	now := time.Now().Add(time.Minute)
	for range agentSourceBurst {
		if !a.agentHandshakes.acquire("198.51.100.5", now) {
			t.Fatal("early rejection")
		}
		a.agentHandshakes.release()
	}
	for _, tc := range []struct {
		remote, forwarded string
		status            int
	}{
		{"192.0.2.1:80", "198.51.100.5", 429},
		{"192.0.2.1:80", "198.51.100.6", 401},
		{"198.51.100.5:80", "198.51.100.6", 429},
	} {
		r := agentUpgradeRequest("bad")
		r.RemoteAddr = tc.remote
		r.Header.Set("X-Forwarded-For", tc.forwarded)
		w := httptest.NewRecorder()
		a.agentWebSocket(w, r)
		if w.Code != tc.status || tc.status == 429 && w.Header().Get("Retry-After") != "1" {
			t.Fatal("unexpected admission", w.Code)
		}
	}
}
