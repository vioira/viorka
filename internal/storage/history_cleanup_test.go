package storage

import (
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/settings"
)

func TestHistoryCleanup(t *testing.T) {
	s := engineFixture(t)
	ctx := t.Context()
	status := func(scope string) settings.CleanupStatus {
		t.Helper()
		v, err := s.CleanupStatus(ctx, scope)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	tasks, logs := status(settings.TaskHistory), status(settings.AuditHistory)
	if !tasks.Policy.Enabled || tasks.Policy.RetentionDays != 90 || tasks.Policy.Frequency != "hourly" || tasks.Policy.KeepCount != 0 || tasks.NextRun == nil ||
		!logs.Policy.Enabled || logs.Policy.RetentionDays != 180 || logs.NextRun == nil || logs.NextRun.Hour() != 3 || logs.Policy.Kinds[0] != "system" {
		t.Fatal(tasks, logs)
	}
	// The database template may predate the hour in which the policy is
	// saved. Always preview in an earlier slot to exercise that rollover.
	previewTime := tasks.NextRun.Add(-time.Hour)
	cutoff := previewTime.AddDate(0, 0, -tasks.Policy.RetentionDays)
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := s.db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	count := func(q string, want int) {
		t.Helper()
		var got int
		if err := s.db.QueryRow(q).Scan(&got); err != nil || got != want {
			t.Fatalf("%s: got %d want %d: %v", q, got, want, err)
		}
	}
	insert := func(id, kind, state, reason string, when time.Time) {
		t.Helper()
		exec(`INSERT INTO tasks(id,node_id,task_type,idempotency_key,state,created_at,updated_at,last_error) VALUES(?,'node',?,?,?,?,?,?)`, id, kind, id, state, at(when), at(when), reason)
	}
	old := cutoff.Add(-time.Hour)
	insert("inspect-a", "node.inspect", "succeeded", "", old)
	insert("inspect-b", "node.inspect", "succeeded", "", old)
	insert("inspect-preview-boundary", "node.inspect", "succeeded", "", cutoff)
	insert("inspect-live", "node.inspect", "running", "", old)
	insert("old-update", "agent.update", "failed", "update_failed", old)
	insert("unknown-update", "agent.update", "failed", "update_result_unknown", old.Add(time.Minute))
	insert("latest-update", "agent.update", "succeeded", "", old.Add(2*time.Minute))
	insert("engine", "engine.apply", "succeeded", "", old)
	insert("calibration", "traffic.calibrate", "cancelled", "", old)
	p := tasks.Policy
	preview := func(scope string, p settings.CleanupPolicy, when time.Time, expired, eligible int64) {
		t.Helper()
		v, err := s.previewCleanupAt(ctx, scope, p, when)
		if err != nil || v.Expired != expired || v.Eligible != eligible || !v.Cutoff.Equal(when.AddDate(0, 0, -p.RetentionDays)) {
			t.Fatalf("preview %+v, want %d/%d: %v", v, expired, eligible, err)
		}
	}
	preview(settings.TaskHistory, p, previewTime, 4, 4)
	p.Kinds = []string{"node.inspect"}
	p.States = []string{"succeeded"}
	for _, c := range []struct {
		floor int
		want  int64
	}{{0, 2}, {1, 2}, {2, 1}, {3, 0}, {512, 0}} {
		p.KeepCount = c.floor
		preview(settings.TaskHistory, p, previewTime, 2, c.want)
	}
	count("SELECT count(*) FROM tasks", 9)
	p.KeepCount = 2
	saved, err := s.SaveCleanupPolicy(ctx, "admin", settings.TaskHistory, p)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.SaveCleanupPolicy(ctx, "admin", settings.TaskHistory, p); !errors.Is(err, auth.ErrConflict) {
		t.Fatal(err)
	}
	if err = s.cleanupBatch(ctx, settings.TaskHistory, tasks, *tasks.NextRun); err != nil {
		t.Fatal(err)
	}
	count("SELECT count(*) FROM tasks", 9)
	// Identical slots and stale revisions must not run twice.
	nowTime := *saved.NextRun
	var group sync.WaitGroup
	for range 2 {
		group.Go(func() {
			if err := s.runDueCleanup(ctx, settings.TaskHistory, nowTime); err != nil {
				t.Error(err)
			}
		})
	}
	group.Wait()
	count("SELECT count(*) FROM tasks WHERE id='inspect-a'", 0)
	count("SELECT count(*) FROM tasks", 8)
	count("SELECT count(*) FROM audit_logs WHERE action='settings.cleanup.run' AND resource_id='tasks'", 1)
	if got := status(settings.TaskHistory); got.LastDeleted != 1 || got.LastResult != "succeeded" || !got.LastRun.Equal(nowTime) {
		t.Fatal(got)
	}
	// Delete the remaining eligible defaults while preserving protected evidence.
	p = tasks.Policy
	p.Revision = saved.Policy.Revision
	saved, err = s.SaveCleanupPolicy(ctx, "admin", settings.TaskHistory, p)
	if err != nil {
		t.Fatal(err)
	}
	// The preview boundary has expired, but the execution boundary must survive.
	insert("inspect-boundary", "node.inspect", "succeeded", "", saved.NextRun.AddDate(0, 0, -saved.Policy.RetentionDays))
	preview(settings.TaskHistory, saved.Policy, *saved.NextRun, 4, 4)
	if err = s.runDueCleanup(ctx, settings.TaskHistory, *saved.NextRun); err != nil {
		t.Fatal(err)
	}
	count("SELECT count(*) FROM tasks WHERE id='inspect-preview-boundary'", 0)
	count("SELECT count(*) FROM tasks WHERE id IN ('engine','inspect-boundary','inspect-live','latest-update','unknown-update')", 5)
	count("SELECT count(*) FROM tasks", 5)

	// Both sources selected share one count floor; protected user logs do not
	// satisfy the floor when the scope is system-only.
	logTime := *logs.NextRun
	oldAudit := at(logTime.AddDate(0, 0, -181))
	for i := range 520 {
		exec(`INSERT INTO audit_logs(id,action,resource_type,created_at) VALUES(?,'old.system','node',?)`, fmt.Sprintf("event-%03d", i), oldAudit)
	}
	exec(`INSERT INTO audit_logs(id,actor_id,action,resource_type,created_at) VALUES('user-event','admin','old.user','settings',?)`, oldAudit)
	p = logs.Policy
	p.KeepCount = 512
	// Two fresh task-cleanup audits also count toward this scope's floor.
	preview(settings.AuditHistory, p, logTime, 520, 10)
	p.Kinds = []string{"user"}
	preview(settings.AuditHistory, p, logTime, 1, 0)
	p.Kinds = []string{"system", "user"}
	p.KeepCount = 0
	preview(settings.AuditHistory, p, logTime, 521, 521)
	if err = s.runDueCleanup(ctx, settings.AuditHistory, logTime); err != nil {
		t.Fatal(err)
	}
	count("SELECT count(*) FROM audit_logs WHERE action='old.system'", 8)
	count("SELECT count(*) FROM audit_logs WHERE id='event-512' OR id='user-event'", 2)
	if v := status(settings.AuditHistory); v.LastDeleted != 512 || v.Policy.Revision != 1 {
		t.Fatal(v)
	}
	// Eight old records remain. The two task cleanup summaries and one audit
	// cleanup summary are newer system records. Keep the newest ten of eleven.
	p = status(settings.AuditHistory).Policy
	p.KeepCount = 10
	saved, err = s.SaveCleanupPolicy(ctx, "admin", settings.AuditHistory, p)
	if err != nil {
		t.Fatal(err)
	}
	preview(settings.AuditHistory, p, *saved.NextRun, 8, 1)
	if err = s.runDueCleanup(ctx, settings.AuditHistory, *saved.NextRun); err != nil {
		t.Fatal(err)
	}
	count("SELECT count(*) FROM audit_logs WHERE id='event-512'", 0)
	count("SELECT count(*) FROM audit_logs WHERE action='old.system'", 7)
	p = status(settings.AuditHistory).Policy
	p.Enabled = false
	saved, err = s.SaveCleanupPolicy(ctx, "admin", settings.AuditHistory, p)
	if err != nil || saved.NextRun != nil {
		t.Fatal(saved, err)
	}
	if err = s.runDueCleanup(ctx, settings.AuditHistory, logTime.AddDate(0, 0, 10)); err != nil {
		t.Fatal(err)
	}
	count("SELECT count(*) FROM audit_logs WHERE action='old.system'", 7)
}

func TestCleanupSnapshotAndRollback(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	scope := settings.AuditHistory
	v, err := s.CleanupStatus(ctx, scope)
	if err != nil {
		t.Fatal(err)
	}
	v.Policy.KeepCount = 512
	v, err = s.SaveCleanupPolicy(ctx, "admin", scope, v.Policy)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "snapshot.db")
	if err = s.Backup(ctx, path); err != nil {
		t.Fatal(err)
	}
	if err = ValidateBackupSnapshot(ctx, path); err != nil {
		t.Fatal(err)
	}
	if err = PrepareRestoredSnapshot(ctx, path); err != nil {
		t.Fatal(err)
	}
	db, err := snapshotDB(path, false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	got, err := readCleanupStatus(ctx, db, scope)
	if err != nil || got.Policy.KeepCount != 512 || !got.Policy.Enabled {
		t.Fatal(got, err)
	}
	if _, err = db.Exec("UPDATE history_cleanup_policies SET kinds_json='[]' WHERE scope='audit-logs'"); err != nil {
		t.Fatal(err)
	}
	if err = ValidateSnapshot(ctx, path); err == nil {
		t.Fatal("accepted an empty audit scope")
	}

	// SQLite failure injection ensures deletion, audit and successful slot
	// accounting roll back together. PostgreSQL uses the same transaction.
	if s.DriverName() != "sqlite" {
		return
	}
	v.Policy.KeepCount = 0
	v, err = s.SaveCleanupPolicy(ctx, "admin", scope, v.Policy)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`INSERT INTO audit_logs(id,action,resource_type,created_at) VALUES('old','test','node','2000-01-01');
CREATE TRIGGER fail_cleanup BEFORE INSERT ON audit_logs WHEN NEW.action='settings.cleanup.run' BEGIN SELECT RAISE(ABORT,'test'); END`); err != nil {
		t.Fatal(err)
	}
	if err = s.runDueCleanup(ctx, scope, *v.NextRun); err == nil {
		t.Fatal("expected rollback")
	}
	got, err = s.CleanupStatus(ctx, scope)
	if err != nil || got.LastResult != "failed" || got.LastDeleted != 0 {
		t.Fatal(got, err)
	}
	var n int
	if err = s.db.QueryRow("SELECT count(*) FROM audit_logs WHERE id='old'").Scan(&n); err != nil || n != 1 {
		t.Fatal(n, err)
	}
}
