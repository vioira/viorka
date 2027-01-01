package settings

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/auth"
)

type backupTestStore struct {
	policy BackupPolicy
	fail   bool
	calls  int
}

func (s *backupTestStore) Backup(_ context.Context, path string) error {
	s.calls++
	if s.fail {
		return errors.New("snapshot unavailable")
	}
	return os.WriteFile(path, []byte("snapshot"), 0600)
}
func (*backupTestStore) AuditSystem(context.Context, string, string, string) error { return nil }
func (s *backupTestStore) BackupPolicy(context.Context) (BackupPolicy, error)      { return s.policy, nil }
func (s *backupTestStore) SaveBackupPolicy(_ context.Context, _ string, p BackupPolicy) error {
	if p.Revision != s.policy.Revision {
		return auth.ErrConflict
	}
	p.Revision++
	s.policy = p
	return nil
}
func testBackups(t *testing.T) (*Backups, *backupTestStore) {
	t.Helper()
	s := &backupTestStore{policy: BackupPolicy{Revision: 1, Enabled: true, Cron: "* * * * *", RetentionDays: 14, MaxCopies: 2}}
	b, err := NewBackups(filepath.Join(t.TempDir(), "db"), s, func(context.Context, string) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	return b, s
}
func TestBackupCronValidation(t *testing.T) {
	p := BackupPolicy{Revision: 1, Cron: "0 2 * * *"}
	for _, expression := range []string{"0 2 * * *", "*/15 1-4 * * 1,3,5", "0 0 1 * MON"} {
		p.Cron = expression
		if err := ValidateBackupPolicy(p); err != nil {
			t.Fatal(expression, err)
		}
	}
	for _, expression := range []string{"@daily", "0 0 2 * * *", "60 2 * * *", "0 25 * * *", "CRON_TZ=Asia/Taipei 0 2 * * *"} {
		p.Cron = expression
		if ValidateBackupPolicy(p) == nil {
			t.Fatal("accepted", expression)
		}
	}
	p.Cron = "0 2 * * *"
	p.S3 = S3Config{Enabled: true, Endpoint: "http://example.com", Bucket: "backups", Region: "region", AccessKey: "key", SecretKey: "secret"}
	if ValidateBackupPolicy(p) == nil {
		t.Fatal("insecure endpoint accepted")
	}
}
func TestBackupScheduleRetentionAndPendingProtection(t *testing.T) {
	b, s := testBackups(t)
	ctx := context.Background()
	now := time.Now().UTC()
	if err := b.scheduled(ctx, now, true, &backupScheduleCursor{}); err != nil {
		t.Fatal(err)
	}
	if err := b.scheduled(ctx, now, true, &backupScheduleCursor{}); err != nil {
		t.Fatal(err)
	}
	if s.calls != 1 {
		t.Fatal("duplicate scheduled run", s.calls)
	}
	list, _ := b.List()
	first := list[0]
	if first.Trigger != "scheduled" || first.Status != "succeeded" || first.ExpiresAt == nil {
		t.Fatal(first)
	}
	if err := b.PrepareRestore(ctx, "", first.ID); err != nil {
		t.Fatal(err)
	}
	if err := b.Delete(ctx, "", first.ID); !errors.Is(err, auth.ErrConflict) {
		t.Fatal("deleted restore target", err)
	}
	s.policy.MaxCopies = 1
	second, err := b.Create(ctx, "manual")
	if err != nil {
		t.Fatal(err)
	}
	list, _ = b.List()
	if len(list) != 2 {
		t.Fatal("pending record pruned", list)
	}
	if err = b.CancelRestore(ctx, ""); err != nil {
		t.Fatal(err)
	}
	// Explicit expiry also applies while automatic creation is disabled.
	first.CreatedAt = time.Now().Add(-15 * 24 * time.Hour)
	if err = b.record(first); err != nil {
		t.Fatal(err)
	}
	s.policy.Enabled = false
	if err = b.scheduled(ctx, now, true, &backupScheduleCursor{}); err != nil {
		t.Fatal(err)
	}
	list, _ = b.List()
	if len(list) != 1 || list[0].ID != second.ID {
		t.Fatal(list)
	}
	if err = b.Delete(ctx, "", second.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = b.Download(second.ID); !errors.Is(err, auth.ErrNotFound) {
		t.Fatal(err)
	}
}
func TestBackupFailureUnlimitedAndRecovery(t *testing.T) {
	b, s := testBackups(t)
	ctx := context.Background()
	s.policy.RetentionDays = 0
	s.policy.MaxCopies = 0
	for range 3 {
		v, err := b.Create(ctx, "manual")
		if err != nil || v.ExpiresAt != nil {
			t.Fatal(v, err)
		}
	}
	s.fail = true
	v, err := b.Create(ctx, "manual")
	if err == nil || v.Status != "failed" {
		t.Fatal(v, err)
	}
	list, _ := b.List()
	if len(list) != 4 {
		t.Fatal(list)
	}
	if _, err = b.Download(v.ID); !errors.Is(err, auth.ErrConflict) {
		t.Fatal(err)
	}
	v.Status = "running"
	if err = b.record(v); err != nil {
		t.Fatal(err)
	}
	restarted, err := NewBackups(b.dir[:len(b.dir)-8], s, b.validate)
	if err != nil {
		t.Fatal(err)
	}
	recovered, err := restarted.readRecord(v.ID)
	if err != nil || recovered.Status != "failed" || recovered.Phase != "failed" || recovered.ErrorCode != "service_interrupted" {
		t.Fatal(recovered, err)
	}
}
func TestBackupPolicySecretPreservationAndRecordEncryption(t *testing.T) {
	b, s := testBackups(t)
	ctx := context.Background()
	p := s.policy
	p.S3.SecretKey = "sensitive-secret"
	p.S3.AccessKey = "access-key"
	saved, err := b.SavePolicy(ctx, "", p)
	if err != nil {
		t.Fatal(err)
	}
	public := saved.Public()
	if public.S3.SecretKey != "" || !public.S3.SecretConfigured {
		t.Fatal("secret exposed")
	}
	if _, err = b.SavePolicy(ctx, "", p); !errors.Is(err, auth.ErrConflict) {
		t.Fatal(err)
	}
	saved, err = b.SavePolicy(ctx, "", public)
	if err != nil || saved.S3.SecretKey != "sensitive-secret" {
		t.Fatal(saved, err)
	}
	v, err := b.Create(ctx, "manual")
	if err != nil {
		t.Fatal(err)
	}
	v.Remote = &saved.S3
	if err = b.record(v); err != nil {
		t.Fatal(err)
	}
	recovered, err := b.readRecord(v.ID)
	if err != nil || recovered.Remote.SecretKey != "sensitive-secret" {
		t.Fatal(recovered, err)
	}
	data, err := os.ReadFile(filepath.Join(b.dir, v.ID+".record"))
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"sensitive-secret", "access-key"} {
		if strings.Contains(string(data), secret) {
			t.Fatal("plaintext secret in record")
		}
	}
}

func TestUnreadableBackupRecordIsIsolated(t *testing.T) {
	b, store := testBackups(t)
	ctx := t.Context()
	store.policy.MaxCopies = 1
	first, err := b.Create(ctx, "manual")
	if err != nil {
		t.Fatal(err)
	}
	damaged := time.Now().Add(-time.Hour).UTC().Format("20060102T150405Z") + "-" + strings.Repeat("a", 64)
	if err = os.WriteFile(filepath.Join(b.dir, damaged+".record"), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	restarted, err := NewBackups(strings.TrimSuffix(b.dir, ".backups"), store, b.validate)
	if err != nil {
		t.Fatal("startup blocked", err)
	}
	list, err := restarted.List()
	if err != nil || len(list) != 2 || list[1].Status != "unreadable" || list[1].ID != damaged {
		t.Fatal(list, err)
	}
	f, err := restarted.Download(first.ID)
	if err != nil {
		t.Fatal("healthy archive unavailable", err)
	}
	f.Close()
	if _, err = restarted.Download(damaged); err == nil {
		t.Fatal("damaged record enabled download")
	}
	second, err := restarted.Create(ctx, "manual")
	if err != nil {
		t.Fatal("damaged record blocked new backup", err)
	}
	if _, err = restarted.Download(first.ID); !errors.Is(err, auth.ErrNotFound) {
		t.Fatal("retention blocked", err)
	}
	f, err = restarted.Download(second.ID)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	if _, err = os.Stat(filepath.Join(b.dir, damaged+".record")); err != nil {
		t.Fatal("retention removed unreadable record", err)
	}
}

func TestBackupKeyCannotBeReplacedOverCiphertext(t *testing.T) {
	for _, table := range []string{"archive", "remote_record"} {
		t.Run(table, func(t *testing.T) {
			b, store := testBackups(t)
			ctx := t.Context()
			v, err := b.Create(ctx, "manual")
			if err != nil {
				t.Fatal(err)
			}
			if table == "remote_record" {
				v.Remote = &S3Config{Bucket: "archive", SecretKey: "test-secret"}
				if err = b.record(v); err != nil {
					t.Fatal(err)
				}
				if err = os.Remove(filepath.Join(b.dir, v.ID+".backup")); err != nil {
					t.Fatal(err)
				}
			}
			path := filepath.Join(b.dir, "encryption.key")
			key, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if err = os.Remove(path); err != nil {
				t.Fatal(err)
			}
			restarted, err := NewBackups(strings.TrimSuffix(b.dir, ".backups"), store, b.validate)
			if err != nil {
				t.Fatal("unable to start with backup key missing", err)
			}
			if _, err = restarted.Create(ctx, "manual"); !errors.Is(err, errMissingBackupKey) {
				t.Fatal("expected missing key", err)
			}
			if err = restarted.Prune(); !errors.Is(err, errMissingBackupKey) {
				t.Fatal("expected missing key", err)
			}
			if _, err = os.Stat(path); !os.IsNotExist(err) {
				t.Fatal("created replacement key", err)
			}
			if err = os.WriteFile(path, key, 0600); err != nil {
				t.Fatal(err)
			}
			if table == "archive" {
				if err = restarted.PrepareRestore(ctx, "manual", v.ID); err != nil {
					t.Fatal("original key could not restore archive", err)
				}
			} else if r, err := restarted.readRecord(v.ID); err != nil || r.Remote.SecretKey != "test-secret" {
				t.Fatal("original key could not recover remote record", err)
			}
		})
	}
}

func TestBackupBusyOperationsPreservePendingRestore(t *testing.T) {
	b, s := testBackups(t)
	ctx := t.Context()
	v, err := b.Create(ctx, "admin")
	if err != nil {
		t.Fatal(err)
	}
	if err = b.PrepareRestore(ctx, "admin", v.ID); err != nil {
		t.Fatal(err)
	}
	s.policy.Enabled = false
	for _, tc := range []struct {
		name string
		fn   func() error
		want error
	}{
		{"cancel", func() error { return b.CancelRestore(ctx, "admin") }, auth.ErrConflict},
		{"prune", b.Prune, auth.ErrConflict},
		{"schedule", func() error { return b.scheduled(ctx, time.Now(), true, &backupScheduleCursor{}) }, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b.mu.Lock()
			done := make(chan error, 1)
			go func() { done <- tc.fn() }()
			select {
			case err := <-done:
				b.mu.Unlock()
				if !errors.Is(err, tc.want) {
					t.Fatalf("got %v, want %v", err, tc.want)
				}
			case <-time.After(2 * time.Second):
				b.mu.Unlock()
				<-done
				t.Fatal("operation queued behind active backup")
			}
		})
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if records, err := b.ListContext(cancelled); records != nil || !errors.Is(err, context.Canceled) {
		t.Fatal("cancelled list returned partial results", err)
	}
	if err = b.CancelRestore(cancelled, "admin"); !errors.Is(err, context.Canceled) {
		t.Fatal("expired request cancelled the plan", err)
	}
	if id, err := b.Pending(); err != nil || id != v.ID {
		t.Fatal("lost restore plan", id, err)
	}
	if err := b.CancelRestore(ctx, "admin"); err != nil {
		t.Fatal(err)
	}
}
