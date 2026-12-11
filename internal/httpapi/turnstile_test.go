package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/vioira/viorka/internal/settings"
)

type siteverifyTransport func(*http.Request) (*http.Response, error)

func (fn siteverifyTransport) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }

func TestTurnstileLoginPolicy(t *testing.T) {
	f := setup(t, "admin")
	service := settings.New(f.store)
	const origin = "https://panel.example.com"
	const successful = `{"success":true,"action":"login","hostname":"panel.example.com"}`
	body := successful
	calls := 0
	client := newTurnstileClient()
	client.Transport = siteverifyTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.Method != http.MethodPost || r.URL.String() != "https://challenges.cloudflare.com/turnstile/v0/siteverify" ||
			r.PostFormValue("secret") != "server-secret" || r.PostFormValue("response") != "widget-token" || r.PostFormValue("remoteip") != "192.0.2.1" {
			t.Fatal("unexpected verification request")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	a := &api{Dependencies: Dependencies{Auth: f.users, Origin: origin}, turnstileClient: client}
	mux := http.NewServeMux()
	registerRoutes(a, mux, newOpenAPI())

	revision := 1
	save := func(enabled, login bool) {
		t.Helper()
		c, err := service.SaveTurnstile(t.Context(), f.session.User.ID, settings.TurnstileEdit{
			Revision: revision, Enabled: &enabled, LoginEnabled: &login, SiteKey: "public-key", SecretKey: "server-secret",
		})
		if err != nil {
			t.Fatal(err)
		}
		revision = c.Revision
	}
	request := func(method, path string, input map[string]string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
		t.Helper()
		b, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest(method, origin+"/api/v1/auth/"+path, strings.NewReader(string(b)))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", origin)
		for _, cookie := range cookies {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	login := map[string]string{"username": "admin", "password": "test-password-123"}
	// A challenge issued before Turnstile is enabled must not complete a protected login.
	begin := request("POST", "passkeys/login/begin", map[string]string{})
	if begin.Code != 200 || len(begin.Result().Cookies()) != 1 {
		t.Fatalf("begin login: status %d", begin.Code)
	}
	unprotectedCeremony := begin.Result().Cookies()[0]

	for _, policy := range []struct{ enabled, login bool }{{false, false}, {true, false}, {true, true}, {false, true}} {
		t.Run(fmt.Sprintf("global=%t/login=%t", policy.enabled, policy.login), func(t *testing.T) {
			save(policy.enabled, policy.login)
			siteKey, status := "", 200
			if policy.login {
				siteKey, status = "public-key", 403
			}
			w := request("GET", "login/options", nil)
			if policy.enabled {
				if w.Code != 403 || !strings.Contains(w.Body.String(), "turnstile_access_required") {
					t.Fatalf("missing clearance: %d", w.Code)
				}
				status = 403
			} else if w.Code != 200 || strings.TrimSpace(w.Body.String()) != fmt.Sprintf(`{"turnstile_site_key":%q}`, siteKey) {
				t.Fatalf("login options %d %s", w.Code, w.Body)
			}
			for path, payload := range map[string]map[string]string{"login": login, "passkeys/login/begin": {}} {
				w = request("POST", path, payload)
				if w.Code != status || (status == 403 && w.Header().Get("Set-Cookie") != "") || calls != 0 {
					t.Fatalf("missing token on %s: status %d, calls %d", path, w.Code, calls)
				}
			}
		})
	}
	if w := request("POST", "passkeys/login/finish", map[string]string{}, unprotectedCeremony); w.Code != 401 {
		t.Fatalf("unprotected ceremony under protected policy: status %d", w.Code)
	}
	login["turnstile_token"] = strings.Repeat("x", 2049)
	if w := request("POST", "login", login); w.Code != 403 || calls != 0 {
		t.Fatalf("oversize token: status %d, calls %d", w.Code, calls)
	}
	login["turnstile_token"] = "widget-token"
	for _, tc := range []struct {
		name, response string
		status         int
	}{
		{"expired", `{"success":false,"error-codes":["timeout-or-duplicate"]}`, 403},
		{"wrong action", `{"success":true,"action":"other","hostname":"panel.example.com"}`, 403},
		{"wrong hostname", `{"success":true,"action":"login","hostname":"other.example.com"}`, 403},
		{"invalid secret", `{"success":false,"error-codes":["invalid-input-secret"]}`, 503},
		{"invalid response", `{}`, 503},
		{"oversize response", successful + strings.Repeat(" ", 16<<10), 503},
		{"valid", successful, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body = tc.response
			for path, payload := range map[string]map[string]string{"login": login, "passkeys/login/begin": {"turnstile_token": "widget-token"}} {
				before := calls
				w := request("POST", path, payload)
				if calls != before+1 || w.Code != tc.status || (w.Header().Get("Set-Cookie") != "") != (w.Code == 200) {
					t.Fatalf("%s: status %d, verification calls %d", path, w.Code, calls-before)
				}
			}
		})
	}
	client.Transport = siteverifyTransport(func(*http.Request) (*http.Response, error) {
		return nil, context.DeadlineExceeded
	})
	if w := request("POST", "login", login); w.Code != 503 || w.Header().Get("Set-Cookie") != "" {
		t.Fatal("siteverify timeout allowed login")
	}
	if err := f.store.Close(); err != nil {
		t.Fatal(err)
	}
	if w := request("POST", "login", login); w.Code != 503 || w.Header().Get("Set-Cookie") != "" {
		t.Fatal("settings failure allowed login")
	}
	if w := request("GET", "login/options", nil); w.Code != 503 {
		t.Fatal("settings failure reported valid options")
	}
}

func TestTurnstileAccessClearance(t *testing.T) {
	f := setup(t, "admin")
	const origin = "https://panel.example.com"
	a := &api{Dependencies: Dependencies{Auth: f.users, Agents: f.agents, Nodes: f.store, Origin: origin, Events: f.store.Events(), Web: fstest.MapFS{"index.html": {Data: []byte("access bootstrap")}}}, turnstileClient: newTurnstileClient()}
	mux := http.NewServeMux()
	registerRoutes(a, mux, newOpenAPI())
	request := func(method, path, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, origin+path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", origin)
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	rev := 1
	on := true
	for _, login := range []bool{false, true} {
		c, err := settings.New(f.store).SaveTurnstile(t.Context(), f.session.User.ID, settings.TurnstileEdit{Revision: rev, Enabled: &on, LoginEnabled: &login, SiteKey: "site", SecretKey: "secret"})
		if err != nil {
			t.Fatal(err)
		}
		rev = c.Revision
		const verify = "/api/v1/auth/access/verify"
		for _, path := range []string{"/api/v1/version", "/api/v1/status", "/api/v1/status/events", "/api/v1/ws", "/api/v1/subscription-links/test/portal", "/api/v1/subscription-links/test/grants/e/s/connection"} {
			if w := request("GET", path, "", nil); w.Code != 403 || !strings.Contains(w.Body.String(), "turnstile_access_required") {
				t.Fatalf("unverified %s: %d", path, w.Code)
			}
		}
		if w := request("GET", "/docs", "", nil); w.Code != 200 || !strings.Contains(w.Body.String(), "access bootstrap") {
			t.Fatal("unverified documentation")
		}
		if w := request("GET", "/healthz", "", nil); w.Code != 200 {
			t.Fatal("health affected")
		}
		for _, path := range []string{"/api/v1/agents/challenge", "/api/v1/certificates/scanner/trigger", "/api/v1/subscription-links/test"} {
			method := "POST"
			if strings.Contains(path, "subscription-links") {
				method = "GET"
			}
			if w := request(method, path, "{}", nil); strings.Contains(w.Body.String(), "turnstile_access_required") {
				t.Fatalf("machine route gated: %s", path)
			}
		}
		if w := request("GET", "/api/v1/auth/access/options", "", nil); w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"turnstile_site_key":"site"}` {
			t.Fatal("access options")
		}
		calls := 0
		action := "login"
		a.turnstileClient.Transport = siteverifyTransport(func(r *http.Request) (*http.Response, error) {
			calls++
			if r.PostFormValue("secret") != "secret" || r.PostFormValue("response") != "token" {
				t.Fatal("unexpected verification")
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(fmt.Sprintf(`{"success":true,"hostname":"panel.example.com","action":"%s"}`, action)))}, nil
		})
		if w := request("POST", verify, `{"turnstile_token":"token"}`, nil); w.Code != 403 || len(w.Result().Cookies()) != 0 {
			t.Fatal("login token granted access")
		}
		action = "access"
		w := request("POST", verify, `{"turnstile_token":"token"}`, nil)
		cookies := w.Result().Cookies()
		if w.Code != 204 || len(cookies) != 1 {
			t.Fatalf("access result %d", w.Code)
		}
		cookie := cookies[0]
		if cookie.Name != accessCookie || !cookie.HttpOnly || !cookie.Secure || cookie.Path != "/" || cookie.Domain != "" || cookie.MaxAge != 0 || !cookie.Expires.IsZero() || cookie.SameSite != http.SameSiteStrictMode {
			t.Fatal("invalid clearance cookie")
		}
		if w = request("GET", "/docs", "", cookie); w.Code != 200 || !strings.Contains(w.Body.String(), "spec-url=") {
			t.Fatal("documentation unavailable")
		}
		if w = request("GET", "/api/v1/auth/access/options", "", cookie); w.Code != 200 || !strings.Contains(w.Body.String(), `"turnstile_site_key":""`) || !strings.Contains(w.Body.String(), "valid_for_ms") {
			t.Fatal("access not recognized")
		}
		if w = request("GET", "/api/v1/auth/session", "", cookie); w.Code != 401 {
			t.Fatal("clearance granted session")
		}
		if w = request("GET", "/api/v1/auth/login/options", "", cookie); w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"turnstile_site_key":""}` {
			t.Fatal("duplicate login challenge")
		}
		for path, body := range map[string]string{"/api/v1/auth/login": `{"username":"admin","password":"test-password-123"}`, "/api/v1/auth/passkeys/login/begin": "{}"} {
			if w = request("POST", path, body, cookie); w.Code != 200 || calls != 2 {
				t.Fatalf("duplicate verification %s: %d, calls %d", path, w.Code, calls)
			}
		}
		p, err := f.users.TurnstilePolicy(t.Context(), false)
		if err != nil {
			t.Fatal(err)
		}
		payload := strconv.FormatInt(time.Now().Add(-time.Second).Unix(), 10) + "-old"
		for _, value := range []string{cookie.Value + "x", payload + "." + accessSignature(p.AccessSigningKey, "panel.example.com", payload)} {
			if w = request("GET", "/api/v1/version", "", &http.Cookie{Name: accessCookie, Value: value}); w.Code != 403 {
				t.Fatal("accepted expired or altered clearance")
			}
		}
		c, err = settings.New(f.store).SaveTurnstile(t.Context(), f.session.User.ID, settings.TurnstileEdit{Revision: rev, Enabled: &on, LoginEnabled: &login, SiteKey: "site", SecretKey: "replacement"})
		if err != nil {
			t.Fatal(err)
		}
		rev = c.Revision
		if w = request("GET", "/api/v1/version", "", cookie); w.Code != 403 {
			t.Fatal("old clearance survived key rotation")
		}
	}
}

func TestTurnstilePolicyChangeEndsOpenStream(t *testing.T) {
	f := setup(t, "admin")
	a := &api{Dependencies: Dependencies{Auth: f.users, Events: f.store.Events()}}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	r := httptest.NewRequestWithContext(ctx, "GET", "https://panel.example.com/api/v1/status/events", nil)
	started, finished := make(chan struct{}), make(chan struct{})
	handler := a.requireBrowserAccess(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
	}, true)
	go func() { defer close(finished); handler(httptest.NewRecorder(), r) }()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("unprotected stream did not open")
	}
	on, off := true, false
	_, err := settings.New(f.store).SaveTurnstile(ctx, f.session.User.ID, settings.TurnstileEdit{Revision: 1, Enabled: &on, LoginEnabled: &off, SiteKey: "site", SecretKey: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-finished:
		if ctx.Err() != nil {
			t.Fatal("stream expired before policy update took effect")
		}
	case <-ctx.Done():
		t.Fatal("unverified stream stayed open")
	}
}
