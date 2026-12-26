package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/vioira/viorka/internal/realtime"
	"github.com/vioira/viorka/internal/settings"
	"github.com/vioira/viorka/internal/storage"
)

func TestBackupPolicyAndFileEndpoints(t *testing.T) {
	f := setup(t, "admin")
	enableSettings(t, f)
	p := decodeResponse[settings.BackupPolicy](t, f.request("GET", "/api/v1/backups/policy", nil, true), 200)
	p.Cron = "0 2 * * *"
	p.RetentionDays = 0
	p.MaxCopies = 0
	p.S3.SecretKey = "test-backup-secret"
	saved := decodeResponse[settings.BackupPolicy](t, f.request("PUT", "/api/v1/backups/policy", p, true), 200)
	raw, _ := json.Marshal(saved)
	if strings.Contains(string(raw), p.S3.SecretKey) || !saved.S3.SecretConfigured {
		t.Fatal("secret disclosure")
	}
	expectStatus(t, f.request("PUT", "/api/v1/backups/policy", p, true), 409)
	saved.Cron = "@daily"
	expectStatus(t, f.request("PUT", "/api/v1/backups/policy", saved, true), 400)
	backup := createAndWaitForBackup(t, f)
	if backup.Status != "succeeded" || backup.Trigger != "manual" || backup.ExpiresAt != nil {
		t.Fatal(backup)
	}
	downloadPath := "/api/v1/backups/" + backup.ID + "/download"
	request := func(method, byteRange string) *http.Response {
		t.Helper()
		req, err := http.NewRequest(method, f.server.URL+downloadPath, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.AddCookie(f.cookie)
		if byteRange != "" {
			req.Header.Set("Range", byteRange)
		}
		res, err := f.server.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	head := request(http.MethodHead, "")
	if body := read(head); head.StatusCode != 200 || body != "" || head.ContentLength != backup.Size ||
		head.Header.Get("Content-Type") != "application/octet-stream" || head.Header.Get("Content-Disposition") != `attachment; filename="`+backup.Filename+`"` {
		t.Fatalf("invalid download metadata: %d %v", head.StatusCode, head.Header)
	}
	response := request(http.MethodGet, "")
	if response.StatusCode != 200 || response.Header.Get("Content-Type") != "application/octet-stream" {
		t.Fatal(response.StatusCode, response.Header)
	}
	payload, err := io.ReadAll(response.Body)
	response.Body.Close()
	if err != nil || int64(len(payload)) != backup.Size || strings.Contains(string(payload), "SQLite format") {
		t.Fatal("invalid download", err)
	}
	part := request(http.MethodGet, "bytes=2-9")
	if data := read(part); part.StatusCode != http.StatusPartialContent || data != string(payload[2:10]) {
		t.Fatal("unexpected backup range response", part.StatusCode)
	}
	for _, query := range []string{"?pageSize=0", "?pageSize=101", "?unknown=value", "?pageSize=1&pageSize=2", "?after=missing"} {
		expectStatus(t, f.request("GET", "/api/v1/backups"+query, nil, true), 400)
	}
	second := createAndWaitForBackup(t, f)
	page := decodeResponse[BackupResponse](t, f.request("GET", "/api/v1/backups?pageSize=1", nil, true), 200)
	if len(page.Items) != 1 || page.Items[0].ID != second.ID || page.Total < 2 {
		t.Fatal(page)
	}
	next := decodeResponse[BackupResponse](t, f.request("GET", "/api/v1/backups?pageSize=1&pageIndex=2", nil, true), 200)
	if len(next.Items) != 1 || next.Items[0].ID != backup.ID || next.Total != 2 {
		t.Fatal(next)
	}
	expectStatus(t, f.request("DELETE", "/api/v1/backups/"+backup.ID, nil, true), 204)
	expectStatus(t, request(http.MethodHead, ""), 404)
	expectStatus(t, request(http.MethodGet, ""), 404)
	expectStatus(t, f.request("GET", "/api/v1/backups/policy", nil, false), 401)
	expectStatus(t, f.request("HEAD", downloadPath, nil, false), 401)
	for _, role := range []string{"viewer", "operator"} {
		t.Run(role, func(t *testing.T) {
			f := setup(t, role)
			enableSettings(t, f)
			for _, path := range []string{"/api/v1/backups/policy", "/api/v1/backups/" + backup.ID + "/download"} {
				expectStatus(t, f.request("GET", path, nil, true), 403)
			}
			expectStatus(t, f.request("HEAD", downloadPath, nil, true), 403)
			expectStatus(t, f.request("PUT", "/api/v1/backups/policy", p, true), 403)
			expectStatus(t, f.request("DELETE", "/api/v1/backups/"+backup.ID, nil, true), 403)
		})
	}
}

// A bodyless HTTP/1.1 POST already has a net/http background read. Keep its
// connection read deadline unset so the handler can use its full budget.
type backupDeadlineRecorder struct {
	*httptest.ResponseRecorder
	read, write time.Time
}

func (w *backupDeadlineRecorder) SetReadDeadline(d time.Time) error  { w.read = d; return nil }
func (w *backupDeadlineRecorder) SetWriteDeadline(d time.Time) error { w.write = d; return nil }
func TestBackupRequestDeadlines(t *testing.T) {
	for _, tc := range []struct {
		method, path, body string
		budget             time.Duration
	}{
		{"POST", "/api/v1/backups", "", 10 * time.Second},
		{"POST", "/api/v1/backups/restore", "{}", 30 * time.Minute},
		{"GET", "/api/v1/backups/id/download", "", 15 * time.Minute},
		{"DELETE", "/api/v1/backups/restore", "", 3 * time.Minute},
		{"PUT", "/api/v1/backups/policy", "{}", 10 * time.Second},
	} {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			var body io.Reader
			if tc.body != "" {
				body = strings.NewReader(tc.body)
			}
			req := httptest.NewRequest(tc.method, tc.path, body)
			req.Header.Set("Content-Type", "application/json")
			w := &backupDeadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
			start := time.Now()
			check := func(label string, deadline time.Time, want time.Duration) {
				if deadline.Before(start.Add(want)) || deadline.After(time.Now().Add(want)) {
					t.Errorf("%s: deadline %v, want %v", label, deadline.Sub(start), want)
				}
			}
			secureHandler(http.HandlerFunc(func(writer http.ResponseWriter, r *http.Request) {
				deadline, _ := r.Context().Deadline()
				check("context", deadline, tc.budget)
				check("write", w.write, tc.budget+5*time.Second)
				if tc.body != "" {
					check("read", w.read, 10*time.Second)
					if !decode(writer, r, &struct{}{}) || !w.read.IsZero() {
						t.Error("body read deadline still set after EOF")
					}
				} else if !w.read.IsZero() {
					t.Error("bodyless request has a read deadline")
				}
			})).ServeHTTP(w, req)
		})
	}
}

func createAndWaitForBackup(t *testing.T, f *fixture) settings.Backup {
	t.Helper()
	sub := f.store.Events().Subscribe(func(c realtime.Change) bool { return c.Kind == "backup.updated" })
	defer sub.Close()
	accepted := decodeResponse[settings.Backup](t, f.request("POST", "/api/v1/backups", nil, true), 202)
	if accepted.ID == "" || accepted.Status != "running" || accepted.Phase != "exporting" {
		t.Fatalf("unexpected admission %+v", accepted)
	}
	timeout := time.After(15 * time.Second)
	for {
		list := decodeResponse[BackupResponse](t, f.request("GET", "/api/v1/backups", nil, true), 200)
		if list.ActiveID == "" {
			for _, v := range list.Items {
				if v.ID == accepted.ID && v.Status == "succeeded" && v.Phase == "completed" {
					return v
				}
			}
			t.Fatal("missing completed backup", list)
		}
		select {
		case <-sub.Wake:
			sub.Drain()
		case <-timeout:
			t.Fatal("backup did not finish")
		}
	}
}

func backupRequest(t *testing.T, f *fixture, ctx context.Context, keys ...string) *http.Response {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, f.server.URL+"/api/v1/backups", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Origin", f.server.URL)
	req.AddCookie(f.cookie)
	req.Header.Set("X-CSRF-Token", f.session.CSRF)
	for _, key := range keys {
		req.Header.Add("Idempotency-Key", key)
	}
	req.Close = true
	res, err := f.server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func subscribeBackups(t *testing.T, f *fixture) *websocket.Conn {
	t.Helper()
	conn := browserTestSocket(t, f)
	browserSend(t, conn, browserMessage{Type: "subscribe", Enabled: true, Changes: []browserChangeSubscription{{Kind: "backup.updated", All: true}}})
	browserReceive(t, conn, "updates", "")
	return conn
}

func readBackupChange(t *testing.T, conn *websocket.Conn) {
	t.Helper()
	var data map[string]any
	decodeBrowserData(t, browserReceiveWithin(t, conn, "change", "", 10*time.Second), &data)
	if len(data) != 1 || data["kind"] != "backup.updated" {
		t.Fatalf("unexpected backup change %+v", data)
	}
}

func TestBackupConflictAndClientDisconnect(t *testing.T) {
	f := setup(t, "admin")
	entered, release := make(chan struct{}), make(chan struct{})
	enableSettingsWithExpansion(t, f, func(ctx context.Context, path string) error {
		close(entered)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-release:
			return storage.ExpandPackedSnapshot(ctx, path)
		}
	})
	conn := subscribeBackups(t, f)
	readBackupChange(t, conn) // refresh after installing the subscription
	for _, keys := range [][]string{{""}, {"bad key"}, {"a", "b"}, {strings.Repeat("x", 129)}} {
		expectStatus(t, backupRequest(t, f, t.Context(), keys...), 400)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	const key = "manual-backup-1"
	accepted := decodeResponse[settings.Backup](t, backupRequest(t, f, ctx, key), 202)
	cancel()
	if accepted.ID == "" || accepted.Status != "running" || accepted.Size != 0 {
		t.Fatal(accepted)
	}
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("backup never reached verification after the POST connection closed")
	}
	readBackupChange(t, conn)
	conn.CloseNow()
	list := decodeResponse[BackupResponse](t, f.request("GET", "/api/v1/backups", nil, true), 200)
	if len(list.Items) != 1 || list.ActiveID != accepted.ID || list.Items[0].Phase != "verifying" {
		t.Fatal(list)
	}
	replayed := decodeResponse[settings.Backup](t, backupRequest(t, f, t.Context(), key), 202)
	if replayed.ID != accepted.ID || replayed.Phase != "verifying" {
		t.Fatal(replayed)
	}
	for _, res := range []*http.Response{
		backupRequest(t, f, t.Context(), "another"),
		f.request("DELETE", "/api/v1/backups/restore", nil, true),
	} {
		if conflict := decodeResponse[ErrorResponse](t, res, 409); conflict.Code != "backup_busy" {
			t.Fatal(conflict)
		}
	}
	expectStatus(t, f.request("DELETE", "/api/v1/backups/"+accepted.ID, nil, true), 409)
	expectStatus(t, f.request("GET", "/api/v1/backups/"+accepted.ID+"/download", nil, true), 409)
	conn = subscribeBackups(t, f)
	readBackupChange(t, conn)
	close(release)
	readBackupChange(t, conn)
	list = decodeResponse[BackupResponse](t, f.request("GET", "/api/v1/backups", nil, true), 200)
	if len(list.Items) != 1 || list.ActiveID != "" || list.Items[0].Status != "succeeded" || list.Items[0].Size == 0 {
		t.Fatal(list)
	}
	replayed = decodeResponse[settings.Backup](t, backupRequest(t, f, t.Context(), key), 202)
	if replayed.ID != accepted.ID || replayed.Status != "succeeded" {
		t.Fatal(replayed)
	}
}

func TestBackupChangeIsAdministratorOnly(t *testing.T) {
	if validBrowserChanges([]browserChangeSubscription{{Kind: "backup.updated", NodeID: "x"}}) {
		t.Fatal("accepted node-scoped backup subscription")
	}
	for _, role := range []string{"viewer", "operator"} {
		t.Run(role, func(t *testing.T) {
			f := setup(t, role)
			enableSettings(t, f)
			conn := subscribeBackups(t, f)
			f.store.Events().Publish(realtime.Change{Kind: "backup.updated"})
			ctx, cancel := context.WithTimeout(t.Context(), 250*time.Millisecond)
			defer cancel()
			for {
				_, data, err := conn.Read(ctx)
				if ctx.Err() == context.DeadlineExceeded {
					break
				}
				if err != nil {
					t.Fatal(err)
				}
				if strings.Contains(string(data), "backup.updated") {
					t.Fatal("backup invalidation leaked to", role)
				}
			}
		})
	}
}
