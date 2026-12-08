package settings

import (
	"context"
	"io"
	"net/http"
	"path"
	"strings"
	"testing"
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
		switch r.Method {
		case "PUT":
			puts++
			data, err := io.ReadAll(r.Body)
			if err != nil || len(data) == 0 || strings.Contains(string(data), "snapshot") {
				t.Error("not encrypted", err)
			}
			if failed {
				status = 403
			}
		case "DELETE":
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
