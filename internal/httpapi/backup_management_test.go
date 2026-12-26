package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/settings"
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
	backup := decodeResponse[settings.Backup](t, f.request("POST", "/api/v1/backups", nil, true), 201)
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
	second := decodeResponse[settings.Backup](t, f.request("POST", "/api/v1/backups", nil, true), 201)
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
		{"POST", "/api/v1/backups", "", 30 * time.Minute},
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

func TestBackupConflictAndClientDisconnect(t *testing.T) {
	f := setup(t, "admin")
	entered, stopped := make(chan struct{}), make(chan error, 1)
	enableSettingsWithExpansion(t, f, func(ctx context.Context, _ string) error {
		close(entered)
		select {
		case <-ctx.Done():
			stopped <- ctx.Err()
			return ctx.Err()
		case <-t.Context().Done():
			return t.Context().Err()
		}
	})
	// Unlike fixture.request, send a genuinely empty POST, as the Web app does.
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, f.server.URL+"/api/v1/backups", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Origin", f.server.URL)
	req.AddCookie(f.cookie)
	req.Header.Set("X-CSRF-Token", f.session.CSRF)
	result := make(chan error, 1)
	go func() {
		res, err := f.server.Client().Do(req)
		if res != nil {
			res.Body.Close()
		}
		result <- err
	}()
	select {
	case <-entered:
	case err := <-result:
		t.Fatal("creation returned before verification", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	conflict := decodeResponse[ErrorResponse](t, f.request("DELETE", "/api/v1/backups/restore", nil, true), http.StatusConflict)
	if conflict.Code != "backup_busy" {
		t.Fatal(conflict)
	}
	cancel()
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatal("client did not cancel creation", err)
	}
	select {
	case err := <-stopped:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("verification outlived the client connection")
	}
}
