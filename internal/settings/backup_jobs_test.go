package settings

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/vioira/viorka/internal/audit"
	"github.com/vioira/viorka/internal/auth"
)

type delayedBackupStore struct {
	backupTestStore
	release                       chan struct{}
	actor, source, action, target string
}

func (s *delayedBackupStore) Backup(ctx context.Context, path string) error {
	s.calls++
	select {
	case <-s.release:
		return os.WriteFile(path, []byte("snapshot"), 0600)
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *delayedBackupStore) AuditSystem(ctx context.Context, actor, action, id string) error {
	s.actor, s.source, s.action, s.target = actor, audit.SourceIP(ctx), action, id
	return ctx.Err()
}

func delayedBackups(t *testing.T) (*Backups, *delayedBackupStore) {
	t.Helper()
	s := &delayedBackupStore{release: make(chan struct{})}
	s.policy = BackupPolicy{Revision: 1, Cron: "0 0 * * *"}
	b, err := NewBackups(filepath.Join(t.TempDir(), "panel"), s, func(context.Context, string) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	return b, s
}

func TestBackupConcurrentAdmissionAndReplay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b, s := delayedBackups(t)
		ctx, stop := context.WithCancel(t.Context())
		defer stop()
		req, disconnect := context.WithCancel(audit.WithSourceIP(t.Context(), "192.0.2.42"))
		defer disconnect()
		if _, err := b.Submit(req, "admin", "retry"); !errors.Is(err, ErrBackupsStopped) {
			t.Fatal("unowned work accepted", err)
		}
		done := b.Start(ctx)
		if b.Start(ctx) != done {
			t.Fatal("started multiple workers")
		}
		synctest.Wait()
		const clients = 12
		var submissions [clients]Backup
		var wg sync.WaitGroup
		for i := range clients {
			wg.Go(func() {
				v, err := b.Submit(req, "admin", "retry")
				if err != nil {
					t.Error(err)
				}
				submissions[i] = v
			})
		}
		wg.Wait()
		disconnect()
		synctest.Wait()
		id := b.ActiveID()
		for _, v := range submissions {
			if id == "" || v.ID != id || v.Phase != "exporting" || v.Status != "running" {
				t.Fatal("duplicate or missing submission", v)
			}
		}
		if _, err := b.Submit(ctx, "other-admin", "retry"); !errors.Is(err, auth.ErrConflict) {
			t.Fatal("idempotency key leaked across users", err)
		}
		for _, run := range []func() error{
			func() error { _, err := b.Create(ctx, ""); return err },
			func() error { _, err := b.SavePolicy(ctx, "admin", s.policy); return err },
			func() error { return b.PrepareRestore(ctx, "admin", id) },
			func() error { return b.CancelRestore(ctx, "admin") },
			func() error { return b.Delete(ctx, "admin", id) },
			b.Prune,
		} {
			if err := run(); !errors.Is(err, auth.ErrConflict) {
				t.Fatal("operation ran during a backup", err)
			}
		}
		time.Sleep(61 * time.Second)
		synctest.Wait()
		if b.ActiveID() != id || s.calls != 1 {
			t.Fatal("export stopped or duplicated", s.calls)
		}
		close(s.release)
		synctest.Wait()
		if b.ActiveID() != "" || s.action != "backup.create" || s.actor != "admin" || s.source != "192.0.2.42" || s.target != id {
			t.Fatal("lost terminal audit context", s.action, s.source, s.target)
		}
		stop()
		<-done
		restarted, err := NewBackups(strings.TrimSuffix(b.dir, ".backups"), s, b.validate)
		if err != nil {
			t.Fatal(err)
		}
		next, shutdown := context.WithCancel(t.Context())
		defer shutdown()
		done = restarted.Start(next)
		synctest.Wait()
		v, err := restarted.Submit(next, "admin", "retry")
		if err != nil || v.ID != id || v.Phase != "completed" || s.calls != 1 {
			t.Fatal("replay after restart", v, err)
		}
		shutdown()
		<-done
	})
}

func TestBackupWorkerDeadlineAndShutdown(t *testing.T) {
	for _, code := range []string{"export_timeout", "service_interrupted"} {
		t.Run(code, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				b, s := delayedBackups(t)
				ctx, stop := context.WithCancel(t.Context())
				defer stop()
				done := b.Start(ctx)
				synctest.Wait()
				canceled, cancel := context.WithCancel(t.Context())
				cancel()
				if _, err := b.Submit(canceled, "admin", "canceled"); !errors.Is(err, context.Canceled) {
					t.Fatal(err)
				}
				v, err := b.Submit(t.Context(), "admin", "job")
				if err != nil {
					t.Fatal(err)
				}
				synctest.Wait()
				if code == "export_timeout" {
					time.Sleep(backupTimeout)
					synctest.Wait()
					if b.ActiveID() != "" {
						t.Fatal("export outlived deadline")
					}
				}
				stop()
				<-done
				if _, err := b.Submit(t.Context(), "admin", "next"); !errors.Is(err, ErrBackupsStopped) {
					t.Fatal(err)
				}
				items, err := b.List()
				if err != nil || len(items) != 1 || items[0].ID != v.ID || items[0].Status != "failed" || items[0].Phase != "failed" || items[0].ErrorCode != code || s.action != "backup.manual.failed" || s.calls != 1 {
					t.Fatal(items, s.action, s.calls, err)
				}
			})
		})
	}
}

func TestBackupInterruptedUploadKeepsLocalCopy(t *testing.T) {
	b, s := testBackups(t)
	s.policy.Enabled = false
	s.policy.S3 = S3Config{Enabled: true, Endpoint: "https://storage.example.com", Region: "us-east-1", Bucket: "panel-backups", AccessKey: "id", SecretKey: "test-secret"}
	old := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = old })
	entered := make(chan struct{})
	http.DefaultTransport = backupTransport(func(req *http.Request) (*http.Response, error) {
		if _, err := io.Copy(io.Discard, req.Body); err != nil {
			return nil, err
		}
		close(entered)
		<-req.Context().Done()
		return nil, req.Context().Err()
	})
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	done := b.Start(ctx)
	t.Cleanup(func() { <-done })
	v, err := b.Submit(t.Context(), "admin", "upload")
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("upload did not start")
	}
	uploading, err := b.readRecord(v.ID)
	if err != nil || uploading.Status != "succeeded" || uploading.Phase != "uploading" || uploading.RemoteStatus != "uploading" || b.ActiveID() != v.ID {
		t.Fatal("wrong state while uploading", err)
	}
	stop()
	<-done
	check := func(b *Backups) {
		t.Helper()
		result, err := b.readRecord(v.ID)
		if err != nil || result.Status != "succeeded" || result.RemoteStatus != "unknown" || result.ErrorCode != "service_interrupted" || result.Phase != "completed" {
			t.Fatal("unexpected interrupted upload state", err)
		}
		f, err := b.Download(v.ID)
		if err != nil {
			t.Fatal(err)
		}
		f.Close()
	}
	check(b)
	// Also simulate a crash before the worker could persist the interruption.
	if err := b.record(uploading); err != nil {
		t.Fatal(err)
	}
	restarted, err := NewBackups(strings.TrimSuffix(b.dir, ".backups"), s, b.validate)
	if err != nil {
		t.Fatal(err)
	}
	check(restarted)
}

type statementTimeout struct{}

func (statementTimeout) Error() string    { return "sensitive driver message" }
func (statementTimeout) SQLState() string { return "57014" }

func TestBackupFailureDetailsAreSafe(t *testing.T) {
	for _, tc := range []struct {
		err         error
		phase, code string
	}{
		{statementTimeout{}, "exporting", "export_timeout"},
		{syscall.ENOSPC, "encrypting", "insufficient_space"},
		{ErrSnapshotTooLarge, "exporting", "snapshot_too_large"},
		{auth.ErrInvalid, "verifying", "verification_failed"},
		{auth.ErrInvalid, "encrypting", "encryption_failed"},
		{context.DeadlineExceeded, "verifying", "backup_timeout"},
		{errors.New("sensitive error"), "exporting", "export_failed"},
	} {
		code, detail := backupFailure(fmt.Errorf("sensitive query: %w", tc.err), tc.phase)
		if code != tc.code || detail == "" || strings.Contains(detail, "sensitive") {
			t.Fatal(code, detail)
		}
	}
}

func TestBackupIncompleteRecordDoesNotStayActive(t *testing.T) {
	b, _ := testBackups(t)
	v, err := b.Create(t.Context(), "admin")
	if err != nil {
		t.Fatal(err)
	}
	// Model a failed terminal metadata write leaving only the last published
	// in-flight phase. The restart reader still needs the untouched record.
	for _, tc := range []struct {
		status, phase, remote, wantStatus, wantRemote string
	}{
		{"running", "verifying", "", "unreadable", ""},
		{"succeeded", "uploading", "uploading", "succeeded", "unknown"},
	} {
		v.Status, v.Phase, v.RemoteStatus = tc.status, tc.phase, tc.remote
		if err = b.record(v); err != nil {
			t.Fatal(err)
		}
		items, err := b.List()
		if err != nil || len(items) != 1 || items[0].Status != tc.wantStatus || items[0].RemoteStatus != tc.wantRemote || items[0].ErrorCode != "record_incomplete" {
			t.Fatal(items, err)
		}
		stored, err := b.readRecord(v.ID)
		if err != nil || stored.Phase != tc.phase {
			t.Fatal("list changed durable recovery state", err)
		}
	}
}

func TestScheduledBackupCoalescesMissedMinutes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b, s := delayedBackups(t)
		s.policy.Enabled = true
		s.policy.Cron = "1,2 0 * * *"
		ctx, stop := context.WithCancel(t.Context())
		done := b.Start(ctx)
		defer func() { stop(); <-done }()
		synctest.Wait()
		if _, err := b.Submit(ctx, "admin", "overlap"); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		time.Sleep(185 * time.Second)
		close(s.release)
		synctest.Wait()
		time.Sleep(time.Minute)
		synctest.Wait()
		list, err := b.List()
		if err != nil || len(list) != 2 {
			t.Fatalf("backups = %v, %v", list, err)
		}
		var scheduled int
		for _, v := range list {
			if v.Trigger == "scheduled" && v.Status == "succeeded" {
				scheduled++
			}
		}
		if scheduled != 1 {
			t.Fatalf("scheduled backups = %d", scheduled)
		}
	})
}

func TestScheduleCursorScope(t *testing.T) {
	for _, change := range []string{"restart", "disabled", "revised", "new_cron", "busy"} {
		t.Run(change, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				b, s := delayedBackups(t)
				close(s.release)
				s.policy.Enabled = change != "disabled"
				s.policy.Cron = "1 0 * * *"
				var c backupScheduleCursor
				check := func() {
					t.Helper()
					if err := b.scheduled(t.Context(), time.Now(), false, &c); err != nil {
						t.Fatal(err)
					}
				}
				check()
				time.Sleep(time.Minute)
				switch change {
				case "busy":
					b.mu.Lock()
					check()
					b.mu.Unlock()
				case "restart":
					c = backupScheduleCursor{}
				case "disabled":
					s.policy.Enabled = true
				case "revised":
					s.policy.Revision++
				case "new_cron":
					s.policy.Cron = "1 * * * *"
				}
				time.Sleep(time.Minute)
				check()
				check()
				want := 0
				if change == "busy" {
					want = 1
				}
				if s.calls != want {
					t.Fatalf("scheduled backups = %d, want %d", s.calls, want)
				}
			})
		})
	}
}
