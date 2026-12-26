package settings

import (
	"context"
	"errors"
	"io"
	"net/http"
	"path"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

type backupTransport func(*http.Request) (*http.Response, error)

func (f backupTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestS3EncryptedUploadFailureAndDeletion(t *testing.T) {
	b, store := testBackups(t)
	ctx := context.Background()
	store.policy.S3 = S3Config{Enabled: true, Endpoint: "https://storage.example.com", Region: "us-east-1", Bucket: "panel-backups", Prefix: "panel-a", AccessKey: "access-id", SecretKey: "secret-value", PathStyle: true}
	old := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = old })
	failed := false
	puts, deletes := 0, 0
	http.DefaultTransport = backupTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "storage.example.com" || !strings.HasPrefix(r.URL.Path, "/panel-backups/panel-a/") {
			t.Errorf("wrong destination %s", r.URL)
		}
		if !strings.Contains(r.Header.Get("Authorization"), "Credential=access-id/") {
			t.Error("missing signature")
		}
		status := 200
		deadline, ok := r.Context().Deadline()
		if !ok {
			t.Errorf("missing %s timeout", r.Method)
		}
		switch r.Method {
		case "PUT":
			if time.Until(deadline) < 7*time.Minute {
				t.Error("large upload used deletion timeout")
			}
			puts++
			data, err := io.ReadAll(r.Body)
			if err != nil || len(data) == 0 || strings.Contains(string(data), "snapshot") {
				t.Error("not encrypted", err)
			}
			if failed {
				status = 403
			}
		case "DELETE":
			if time.Until(deadline) > 15*time.Second {
				t.Error("remote deletion used upload timeout")
			}
			deletes++
		default:
			t.Errorf("unexpected method %s", r.Method)
		}
		return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
	})
	v, err := b.Create(ctx, "manual")
	if err != nil || v.Status != "succeeded" || puts != 1 {
		t.Fatal(v, err, puts)
	}
	failed = true
	bad, err := b.Create(ctx, "manual")
	if err != nil || bad.Status != "succeeded" || bad.RemoteStatus != "failed" || bad.ErrorDetail == "" {
		t.Fatal(bad, err)
	}
	// Changing destination must not send the new secret to the old endpoint.
	store.policy.S3.Endpoint = "https://new.example.com"
	store.policy.S3.AccessKey = "new-access"
	store.policy.S3.SecretKey = "new-secret"
	if err = b.Delete(ctx, "manual", v.ID); err != nil || deletes != 1 {
		t.Fatal(err, deletes)
	}
	file, err := b.Download(bad.ID)
	if err != nil {
		t.Fatal("lost local backup after upload failure", err)
	}
	file.Close()
}

func TestS3RetentionKeepsLastConfirmedUpload(t *testing.T) {
	ctx := context.Background()
	b, store := testBackups(t)
	store.policy.MaxCopies = 1
	oldTransport := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = oldTransport })
	objects := make(map[string]bool)
	rejectUploads := false
	http.DefaultTransport = backupTransport(func(r *http.Request) (*http.Response, error) {
		name := path.Base(r.URL.Path)
		status := http.StatusOK
		switch r.Method {
		case http.MethodPut:
			if rejectUploads {
				status = http.StatusForbidden
			} else {
				objects[name] = true
			}
		case http.MethodDelete:
			delete(objects, name)
		default:
			t.Errorf("unexpected method %s", r.Method)
		}
		return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
	})
	create := func() Backup {
		t.Helper()
		v, err := b.Create(ctx, "manual")
		if err != nil || v.Status != "succeeded" {
			t.Fatalf("create local backup: status %q, error %v", v.Status, err)
		}
		return v
	}
	store.policy.S3 = S3Config{Enabled: true, Endpoint: "https://storage.example.com", Region: "us-east-1", Bucket: "panel-backups", AccessKey: "access-id", SecretKey: "secret-value", PathStyle: true}
	confirmed := create()
	if confirmed.RemoteStatus != "succeeded" || !objects[confirmed.Filename] {
		t.Fatal("initial upload failed", confirmed.ID)
	}
	// Legacy S3 records carried only the overall success status.
	confirmed.RemoteStatus = ""
	if err := b.record(confirmed); err != nil {
		t.Fatal(err)
	}
	store.policy.S3.Enabled = false
	unconfigured := create()
	list, err := b.List()
	if err != nil || len(list) != 2 || list[0].ID != unconfigured.ID || list[0].RemoteStatus != "" || list[1].ID != confirmed.ID || list[1].RemoteStatus != "succeeded" {
		t.Fatal("wrong local-only or legacy S3 status", list, err)
	}
	store.policy.S3.Enabled = true
	rejectUploads = true
	failed := create()
	list, err = b.List()
	if err != nil || len(list) != 2 || list[0].ID != failed.ID || list[0].RemoteStatus != "failed" || list[1].ID != confirmed.ID || !objects[confirmed.Filename] {
		t.Fatal("failed upload displaced the last confirmed remote copy", list, err)
	}
	file, err := b.Download(failed.ID)
	if err != nil {
		t.Fatal("latest local backup unavailable", err)
	}
	file.Close()
	rejectUploads = false
	replacement := create()
	list, err = b.List()
	if err != nil || len(list) != 1 || list[0].ID != replacement.ID || !objects[replacement.Filename] || len(objects) != 1 {
		t.Fatal("new confirmed upload did not replace older copies", list, err)
	}
}

func TestBackupPruneBoundsSlowRemoteDeletions(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b, store := testBackups(t)
		store.policy.MaxCopies = 0
		store.policy.S3 = S3Config{Enabled: true, Endpoint: "https://storage.example.com", Region: "us-east-1", Bucket: "panel-backups", AccessKey: "test", SecretKey: "test", PathStyle: true}
		old := http.DefaultTransport
		defer func() { http.DefaultTransport = old }()
		deletes := 0
		http.DefaultTransport = backupTransport(func(r *http.Request) (*http.Response, error) {
			if r.Method == http.MethodDelete {
				deletes++
				<-r.Context().Done()
				return nil, r.Context().Err()
			}
			return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: http.NoBody, Request: r}, nil
		})
		for range 4 {
			if v, err := b.Create(t.Context(), "admin"); err != nil || v.RemoteStatus != "succeeded" {
				t.Fatal(v.RemoteStatus, err)
			}
		}
		store.policy.MaxCopies = 1
		checkPrune := func(ctx context.Context, wantElapsed time.Duration, wantDeletes int) {
			t.Helper()
			deletes = 0
			start := time.Now()
			if err := b.prune(ctx, store.policy); !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("expected retention deadline, got %v", err)
			}
			if elapsed := time.Since(start); elapsed != wantElapsed || deletes != wantDeletes {
				t.Fatalf("retention took %v and attempted %d deletions, want %v and %d", elapsed, deletes, wantElapsed, wantDeletes)
			}
		}
		checkPrune(t.Context(), 30*time.Second, 2)
		// A shorter caller deadline can coincide with the first delete timeout.
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()
		checkPrune(ctx, 15*time.Second, 1)
		if copies, err := b.List(); err != nil || len(copies) != 4 {
			t.Fatal("lost local copies after remote timeout", len(copies), err)
		}
		v, err := b.Create(t.Context(), "admin")
		if err != nil || v.Status != "succeeded" || v.RemoteStatus != "succeeded" || !strings.Contains(v.CleanupWarning, "旧备份清理未完成") {
			t.Fatal("manual result should distinguish successful creation from failed retention", v.Status, v.RemoteStatus, v.CleanupWarning, err)
		}
		if saved, err := b.readRecord(v.ID); err != nil || saved.ErrorDetail != "" || saved.CleanupWarning != v.CleanupWarning {
			t.Fatal("cleanup warning must be available independently on refresh", err)
		}
		if v, err = b.Create(t.Context(), ""); err == nil || v.Status != "succeeded" {
			t.Fatal("scheduler must still report retention errors", v.Status, err)
		}
	})
}
