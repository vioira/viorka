package httpapi

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/settings"
	"github.com/vioira/viorka/internal/storage"
)

func enableSettings(t *testing.T, f *fixture) {
	t.Helper()
	enableSettingsWithExpansion(t, f, storage.ExpandPackedSnapshot)
}

func enableSettingsWithExpansion(t *testing.T, f *fixture, expand func(context.Context, string) error) {
	t.Helper()
	if e := f.store.InitSettings(context.Background(), f.server.URL); e != nil {
		t.Fatal(e)
	}
	backups, e := settings.NewVersionedBackups(filepath.Join(t.TempDir(), "panel.db"), f.store, storage.ValidateBackupSnapshot, expand, true)
	if e != nil {
		t.Fatal(e)
	}
	done := backups.Start(t.Context())
	t.Cleanup(func() { <-done })
	f.server.Config.Handler = NewRouter(Dependencies{Auth: f.users, Agents: f.agents, Nodes: f.store, History: f.store, Gateway: f.gate, Origin: f.server.URL, Shutdown: context.Background(), Settings: settings.New(f.store), Backups: backups})
}
func decodeResponse[T any](t *testing.T, res *http.Response, want int) T {
	t.Helper()
	defer res.Body.Close()
	if res.StatusCode != want {
		t.Fatalf("status %d want %d: %s", res.StatusCode, want, read(res))
	}
	var v T
	if e := json.NewDecoder(res.Body).Decode(&v); e != nil {
		t.Fatal(e)
	}
	return v
}
func expectStatus(t *testing.T, res *http.Response, want int) {
	t.Helper()
	if res.StatusCode != want {
		t.Fatalf("status %d want %d: %s", res.StatusCode, want, read(res))
	}
	res.Body.Close()
}

func TestProbeConcurrencySettingsAPI(t *testing.T) {
	f := setup(t, "admin")
	enableSettings(t, f)
	const path = "/api/v1/settings"
	get := func() map[string]any {
		t.Helper()
		return decodeResponse[struct {
			Settings map[string]any `json:"settings"`
		}](t, f.request("GET", path, nil, true), 200).Settings
	}
	const normal, low = "tcp_probe_concurrency", "tcp_probe_low_resource_concurrency"
	body := get()
	if body[normal] != float64(8) || body[low] != float64(2) {
		t.Fatalf("unexpected defaults: %v", body)
	}
	for _, field := range []string{normal, low} {
		for _, invalid := range []any{nil, 0, -1, 31, 1.5, "3"} {
			body[field] = invalid
			expectStatus(t, f.request("PUT", path, body, true), 400)
		}
		body[field] = 1
	}
	body[normal] = 30
	expectStatus(t, f.request("PUT", path, body, true), 200)
	body = get()
	if body[normal] != float64(30) || body[low] != float64(1) {
		t.Fatalf("limits did not persist: %v", body)
	}
	delete(body, normal)
	delete(body, low)
	body["panel_name"] = "Older client"
	saved := decodeResponse[SettingsResponse](t, f.request("PUT", path, body, true), 200)
	if saved.Settings.TCPProbeConcurrency != 30 || saved.Settings.TCPProbeLowResourceConcurrency != 1 {
		t.Fatalf("legacy client reset limits: %+v", saved.Settings)
	}
	body = get()
	delete(body, normal)
	body[low] = 3
	saved = decodeResponse[SettingsResponse](t, f.request("PUT", path, body, true), 200)
	if saved.Settings.TCPProbeConcurrency != 30 || saved.Settings.TCPProbeLowResourceConcurrency != 3 {
		t.Fatalf("partial update reset limits: %+v", saved.Settings)
	}
}

func TestSettingsPersistConflictAndPermissions(t *testing.T) {
	f := setup(t, "admin")
	enableSettings(t, f)
	value := decodeResponse[SettingsResponse](t, f.request("GET", "/api/v1/settings", nil, true), 200)
	if !value.Settings.RealtimeUpdates || value.Settings.HeartbeatTimeoutSeconds != 60 {
		t.Fatal(value)
	}
	for _, seconds := range []int{0, 59, 3601} {
		invalid := value.Settings
		invalid.HeartbeatTimeoutSeconds = seconds
		expectStatus(t, f.request("PUT", "/api/v1/settings", invalid, true), 400)
	}
	if value.Settings.OfflineAlertMinutes != 5 {
		t.Fatal(value.Settings)
	}
	for _, delay := range []int{-1, 1, 4, 11, 61} {
		invalid := value.Settings
		invalid.OfflineAlertMinutes = delay
		expectStatus(t, f.request("PUT", "/api/v1/settings", invalid, true), 400)
	}
	legacy := map[string]any{}
	raw, _ := json.Marshal(value.Settings)
	if err := json.Unmarshal(raw, &legacy); err != nil {
		t.Fatal(err)
	}
	legacy["theme"] = "dark"
	expectStatus(t, f.request("PUT", "/api/v1/settings", legacy, true), 400)
	value.Settings.PanelName = "My Panel"
	value.Settings.HeartbeatTimeoutSeconds = 600
	saved := decodeResponse[SettingsResponse](t, f.request("PUT", "/api/v1/settings", value.Settings, true), 200)
	if saved.Settings.Revision != 2 || saved.Settings.PanelName != "My Panel" || saved.Settings.HeartbeatTimeoutSeconds != 600 {
		t.Fatal(saved)
	}
	expectStatus(t, f.request("PUT", "/api/v1/settings", value.Settings, true), 409)
	saved.Settings.PublicOrigin = "https://example.com/path"
	expectStatus(t, f.request("PUT", "/api/v1/settings", saved.Settings, true), 400)
	expectStatus(t, f.request("GET", "/api/v1/settings", nil, false), 401)
	for _, role := range []string{"viewer", "operator"} {
		t.Run(role, func(t *testing.T) {
			f := setup(t, role)
			enableSettings(t, f)
			expectStatus(t, f.request("PUT", "/api/v1/settings", value.Settings, true), 403)
			expectStatus(t, f.request("POST", "/api/v1/backups", nil, true), 403)
			expectStatus(t, f.request("GET", "/api/v1/users", nil, true), 403)
		})
	}
}

// Both TLS addresses serve the same running handler and database.
func switchPublicOrigin(t *testing.T, old *fixture) *fixture {
	t.Helper()
	enableSettings(t, old)
	next := *old
	next.server = httptest.NewTLSServer(old.server.Config.Handler)
	t.Cleanup(next.server.Close)
	initial := decodeResponse[SettingsResponse](t, old.request("GET", "/api/v1/settings", nil, true), 200)
	change := initial.Settings
	change.PublicOrigin = strings.Replace(next.server.URL, "127.0.0.1:", "127.0.0.1.:", 1)
	saved := decodeResponse[SettingsResponse](t, old.request("PUT", "/api/v1/settings", change, true), 200)
	if saved.ActiveOrigin != next.server.URL || saved.Settings.PublicOrigin != saved.ActiveOrigin {
		t.Fatalf("saved origin mismatch: %+v", saved)
	}
	expectStatus(t, old.request("GET", "/api/v1/settings", nil, true), 403)
	return &next
}

func TestSavedOriginAppliesToNewAgent(t *testing.T) {
	f := switchPublicOrigin(t, setup(t, "admin"))
	current := decodeResponse[SettingsResponse](t, f.request("GET", "/api/v1/settings", nil, true), 200)
	if current.ActiveOrigin != f.server.URL {
		t.Fatal(current.ActiveOrigin)
	}
	stale := current.Settings
	stale.Revision--
	stale.PublicOrigin = "https://stale.example.com"
	expectStatus(t, f.request("PUT", "/api/v1/settings", stale, true), 409)
	insecure := current.Settings
	insecure.PublicOrigin = "http://localhost"
	expectStatus(t, f.request("PUT", "/api/v1/settings", insecure, true), 400)
	enrollment := decodeResponse[auth.Enrollment](t, f.request("POST", "/api/v1/nodes", EnrollmentRequest{Name: "origin-test", Kind: "nat"}, true), 201)
	pub, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	node := decodeResponse[EnrollResponse](t, f.request("POST", "/api/v1/agents/enroll", EnrollRequest{Token: enrollment.Token, PublicKey: base64.StdEncoding.EncodeToString(pub), ProtocolVersion: "1.0"}, false), 201)
	ch := decodeResponse[auth.Challenge](t, f.request("POST", "/api/v1/agents/challenge", ChallengeRequest{node.NodeID}, false), 200)
	expected := fmt.Sprintf("viorka-agent-session-v1\n%s\n%s\n%s\n%s", f.server.URL, node.NodeID, ch.ID, ch.ExpiresAt.Format(time.RFC3339Nano))
	if ch.Message != expected {
		t.Fatal("challenge is not bound to the new address")
	}
	req := AgentSessionRequest{ch.ID, base64.StdEncoding.EncodeToString(ed25519.Sign(key, []byte(expected)))}
	session := decodeResponse[auth.AgentSession](t, f.request("POST", "/api/v1/agents/session", req, false), 200)
	if len(session.Token) != 64 {
		t.Fatal("missing agent session")
	}
	expectStatus(t, f.request("POST", "/api/v1/agents/session", req, false), 401)
}
func TestPasswordChangeAndLogoutAll(t *testing.T) {
	f := setup(t, "admin")
	expectStatus(t, f.request("POST", "/api/v1/auth/password", PasswordRequest{"wrong", "new-password-123"}, true), 400)
	expectStatus(t, f.request("POST", "/api/v1/auth/password", PasswordRequest{"test-password-123", "short"}, true), 400)
	expectStatus(t, f.request("POST", "/api/v1/auth/password", PasswordRequest{"test-password-123", "new-password-123"}, true), 204)
	expectStatus(t, f.request("GET", "/api/v1/auth/session", nil, true), 200)
	expectStatus(t, f.request("POST", "/api/v1/auth/login", LoginRequest{Username: "admin", Password: "test-password-123"}, false), 401)
	expectStatus(t, f.request("POST", "/api/v1/auth/logout-all", nil, true), 204)
	expectStatus(t, f.request("GET", "/api/v1/auth/session", nil, true), 401)
	expectStatus(t, f.request("POST", "/api/v1/auth/login", LoginRequest{Username: "admin", Password: "new-password-123"}, false), 200)
}
func TestInvitationAcceptanceAndAdminProtection(t *testing.T) {
	f := setup(t, "admin")
	expectStatus(t, f.request("DELETE", "/api/v1/users/user", nil, true), 409)
	expectStatus(t, f.request("PUT", "/api/v1/users/user/role", RoleRequest{"viewer"}, true), 409)
	expectStatus(t, f.request("POST", "/api/v1/users/invitations", InviteRequest{"lin", "invalid", "viewer"}, true), 400)
	inv := decodeResponse[auth.Invitation](t, f.request("POST", "/api/v1/users/invitations", InviteRequest{"lin", "lin@example.com", "operator"}, true), 201)
	expectStatus(t, f.request("POST", "/api/v1/users/invitations", InviteRequest{"lin", "lin@example.com", "operator"}, true), 409)
	expectStatus(t, f.request("POST", "/api/v1/auth/accept-invitation", AcceptInvitationRequest{inv.Token, "lin-password-123"}, false), 204)
	expectStatus(t, f.request("POST", "/api/v1/auth/accept-invitation", AcceptInvitationRequest{inv.Token, "lin-password-123"}, false), 401)
	accounts := decodeResponse[AccountsResponse](t, f.request("GET", "/api/v1/users", nil, true), 200)
	if len(accounts.Items) != 2 {
		t.Fatal(accounts)
	}
	var id string
	for _, a := range accounts.Items {
		if a.Username == "lin" {
			id = a.ID
		}
	}
	expectStatus(t, f.request("POST", "/api/v1/auth/login", LoginRequest{Username: "lin", Password: "lin-password-123"}, false), 200)
	expectStatus(t, f.request("DELETE", "/api/v1/users/"+id, nil, true), 204)
	expectStatus(t, f.request("POST", "/api/v1/auth/login", LoginRequest{Username: "lin", Password: "lin-password-123"}, false), 401)
	expectStatus(t, f.request("GET", "/api/v1/users?pageSize=101", nil, true), 400)
}
func TestBackupCreationAndRestorePlanning(t *testing.T) {
	f := setup(t, "admin")
	enableSettings(t, f)
	backup := createAndWaitForBackup(t, f)
	list := decodeResponse[BackupResponse](t, f.request("GET", "/api/v1/backups", nil, true), 200)
	if len(list.Items) != 1 || list.Items[0].ID != backup.ID {
		t.Fatal(list)
	}
	expectStatus(t, f.request("POST", "/api/v1/backups/restore", RestoreRequest{backup.ID, "wrong"}, true), 400)
	result := decodeResponse[RestoreResponse](t, f.request("POST", "/api/v1/backups/restore", RestoreRequest{backup.ID, "test-password-123"}, true), 202)
	if result.State != "pending_restart" {
		t.Fatal(result)
	}
	expectStatus(t, f.request("DELETE", "/api/v1/backups/restore", nil, true), 204)
	list = decodeResponse[BackupResponse](t, f.request("GET", "/api/v1/backups", nil, true), 200)
	if list.PendingRestore != "" {
		t.Fatal(list)
	}
	expectStatus(t, f.request("POST", "/api/v1/backups/restore", RestoreRequest{"../../etc/passwd", "test-password-123"}, true), 400)
}

func TestSettingsCSRFAndNodeCreation(t *testing.T) {
	f := setup(t, "admin")
	enableSettings(t, f)
	v := decodeResponse[SettingsResponse](t, f.request("GET", "/api/v1/settings", nil, true), 200)
	csrf := f.session.CSRF
	f.session.CSRF = "wrong"
	expectStatus(t, f.request("PUT", "/api/v1/settings", v.Settings, true), 403)
	f.session.CSRF = csrf
	enrollment := decodeResponse[auth.Enrollment](t, f.request("POST", "/api/v1/nodes", EnrollmentRequest{Name: "node", Kind: "nat"}, true), 201)
	list := decodeResponse[NodesResponse](t, f.request("GET", "/api/v1/nodes", nil, true), 200)
	if len(list.Items) != 1 || list.Items[0].ID != enrollment.ID || list.Items[0].State != "pending" {
		t.Fatal(list)
	}
	expectStatus(t, f.request("DELETE", "/api/v1/nodes/"+enrollment.ID+"/enrollment-token", nil, true), 204)
	v.Settings.RealtimeUpdates = false
	decodeResponse[SettingsResponse](t, f.request("PUT", "/api/v1/settings", v.Settings, true), 200)
	saved := decodeResponse[SettingsResponse](t, f.request("GET", "/api/v1/settings", nil, true), 200)
	if saved.Settings.RealtimeUpdates {
		t.Fatal("real-time switch was not persisted")
	}
}

func TestPublicOriginContract(t *testing.T) {
	raw, err := os.ReadFile("../../api/agent/v1/panel-origins.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases [][2]string
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	const path = "/api/v1/settings"
	f := setup(t, "admin")
	enableSettings(t, f)
	initial := decodeResponse[SettingsResponse](t, f.request("GET", path, nil, true), 200)
	for _, tc := range cases {
		got, ok := settings.NormalizeOrigin(tc[0])
		if got != tc[1] || ok != (tc[1] != "") {
			t.Errorf("normalize %q = %q, %t, want %q", tc[0], got, ok, tc[1])
		}
		if tc[1] != "" {
			continue
		}
		change := initial.Settings
		change.PublicOrigin = tc[0]
		expectStatus(t, f.request("PUT", path, change, true), 400)
	}
	current := decodeResponse[SettingsResponse](t, f.request("GET", path, nil, true), 200)
	if current.Settings.Revision != initial.Settings.Revision || current.Settings.PublicOrigin != initial.ActiveOrigin || current.ActiveOrigin != initial.ActiveOrigin {
		t.Fatal("invalid origin changed settings or active address")
	}
	current.Settings.PublicOrigin = "https://面板.测试.:443"
	saved := decodeResponse[SettingsResponse](t, f.request("PUT", path, current.Settings, true), 200)
	stored, err := f.store.Settings(t.Context())
	if err != nil || saved.ActiveOrigin != "https://xn--msvw97h.xn--0zwm56d" || saved.Settings.PublicOrigin != saved.ActiveOrigin || stored.PublicOrigin != saved.ActiveOrigin {
		t.Fatal("origin must be canonical before persistence and activation", saved, err)
	}
}
