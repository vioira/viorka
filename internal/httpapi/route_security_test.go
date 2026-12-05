package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/danielgtaylor/huma/v2"
)

func TestRouteSecurity(t *testing.T) {
	admin := setup(t, "admin")
	viewer := setup(t, "viewer")
	operator := setup(t, "operator")
	node, key := admin.enroll()
	agentToken := admin.token(node, key)
	pathVariable := regexp.MustCompile(`\{[^}]+\}`)
	publicOperations := []string{
		"health", "ready", "version", "login", "acceptInvitation", "beginPasskeyLogin", "finishPasskeyLogin",
		"enrollAgent", "agentChallenge", "agentSession", "registerAgent", "downloadSubscription",
		"publicStatus", "publicStatusDirectory", "publicStatusEvents", "publicStatusHistory",
	}
	for path, item := range OpenAPIDocument().Paths {
		operations := []*huma.Operation{item.Get, item.Head, item.Put, item.Post, item.Delete, item.Options, item.Patch, item.Trace}
		for _, op := range operations {
			if op == nil {
				continue
			}
			t.Run(op.OperationID, func(t *testing.T) {
				target := pathVariable.ReplaceAllString(path, "missing")
				if strings.HasPrefix(path, "/api/v1/agents/") {
					request := httptest.NewRequest(http.MethodOptions, target, nil)
					request.Header.Set("Origin", admin.server.URL)
					request.Header.Set("Access-Control-Request-Method", op.Method)
					response := httptest.NewRecorder()
					admin.server.Config.Handler.ServeHTTP(response, request)
					if response.Header().Get("Access-Control-Allow-Origin") != "" {
						t.Error("Agent route must not allow browser CORS")
					}
				}
				if slices.Contains(publicOperations, op.OperationID) {
					if len(op.Security) != 0 {
						t.Fatal("public exception is stale")
					}
					return
				}
				if len(op.Security) != 1 || len(op.Security[0]) != 1 {
					t.Fatal("route must declare one supported authentication scheme")
				}
				if _, agent := op.Security[0]["agentBearer"]; agent {
					bearer := "Bearer " + agentToken
					for _, tc := range []struct {
						name, query string
						headers     http.Header
						status      int
					}{
						{"missing bearer", "", nil, http.StatusUnauthorized},
						{"missing scheme", "", http.Header{"Authorization": {agentToken}}, http.StatusUnauthorized},
						{"duplicate bearer", "", http.Header{"Authorization": {bearer, bearer}}, http.StatusUnauthorized},
						{"browser origin", "", http.Header{"Origin": {admin.server.URL}}, http.StatusForbidden},
						{"empty Origin header", "", http.Header{"Origin": {""}, "Authorization": {bearer}}, http.StatusForbidden},
						{"query parameter", "?unexpected=value", nil, http.StatusForbidden},
						{"empty query", "?", nil, http.StatusForbidden},
					} {
						request := httptest.NewRequest(op.Method, target+tc.query, nil)
						request.Header = tc.headers
						response := httptest.NewRecorder()
						admin.server.Config.Handler.ServeHTTP(response, request)
						if response.Code != tc.status {
							t.Errorf("%s: got %d, want %d", tc.name, response.Code, tc.status)
						}
					}
					return
				}
				if _, cookie := op.Security[0]["cookieAuth"]; !cookie {
					t.Fatal("unrecognized authentication scheme")
				}
				response := httptest.NewRecorder()
				admin.server.Config.Handler.ServeHTTP(response, httptest.NewRequest(op.Method, target, nil))
				if response.Code != http.StatusUnauthorized {
					t.Errorf("cookie-free request: got %d, want 401", response.Code)
				}
				role, ok := op.Extensions[minimumRoleExtension].(string)
				if !ok || !slices.Contains([]string{"viewer", "operator", "admin"}, role) {
					t.Fatal("missing minimum role in contract")
				}
				if role == "admin" || role == "operator" {
					lessPrivileged := viewer
					if role == "admin" {
						lessPrivileged = operator
					}
					result := lessPrivileged.request(op.Method, target, nil, true)
					if body := read(result); result.StatusCode != http.StatusForbidden {
						t.Errorf("insufficient role: got %d %s, want 403", result.StatusCode, body)
					}
				}
				if op.Method != http.MethodGet && op.Method != http.MethodHead {
					for _, tc := range []struct{ origin, csrf string }{
						{admin.server.URL, "wrong"},
						{"", admin.session.CSRF},
					} {
						request := httptest.NewRequest(op.Method, target, nil)
						request.AddCookie(admin.cookie)
						request.Header.Set("X-CSRF-Token", tc.csrf)
						if tc.origin != "" {
							request.Header.Set("Origin", tc.origin)
						}
						response := httptest.NewRecorder()
						admin.server.Config.Handler.ServeHTTP(response, request)
						var failure ErrorResponse
						if err := json.Unmarshal(response.Body.Bytes(), &failure); err != nil || response.Code != http.StatusForbidden || failure.Code != "csrf_rejected" {
							t.Errorf("CSRF rejection with origin=%q: got %d %s", tc.origin, response.Code, response.Body.String())
						}
					}
				}
			})
		}
	}
}
