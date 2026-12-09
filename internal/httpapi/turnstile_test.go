package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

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

	for _, policy := range []struct{ enabled, login bool }{{false, false}, {false, true}, {true, false}, {true, true}} {
		t.Run(fmt.Sprintf("global=%t/login=%t", policy.enabled, policy.login), func(t *testing.T) {
			save(policy.enabled, policy.login)
			siteKey, status := "", 200
			if policy.enabled && policy.login {
				siteKey, status = "public-key", 403
			}
			w := request("GET", "login/options", nil)
			if w.Code != 200 || strings.TrimSpace(w.Body.String()) != fmt.Sprintf(`{"turnstile_site_key":%q}`, siteKey) {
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
