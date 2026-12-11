package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"

	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/realtime"
	"github.com/vioira/viorka/internal/settings"
)

func readCleanupStatus(ctx context.Context, q engineQuery, scope string) (settings.CleanupStatus, error) {
	var status settings.CleanupStatus
	p := &status.Policy
	var kinds, states string
	var next, last int64
	err := q.QueryRowContext(ctx, `SELECT revision,enabled,retention_days,keep_count,frequency,hour_utc,kinds_json,states_json,next_run,last_run,last_result,last_deleted
FROM history_cleanup_policies WHERE scope=?`, scope).Scan(&p.Revision, &p.Enabled, &p.RetentionDays, &p.KeepCount, &p.Frequency, &p.HourUTC, &kinds, &states, &next, &last, &status.LastResult, &status.LastDeleted)
	if errors.Is(err, sql.ErrNoRows) {
		return status, auth.ErrNotFound
	}
	if err != nil {
		return status, err
	}
	if err = json.Unmarshal([]byte(kinds), &p.Kinds); err != nil {
		return status, err
	}
	if err = json.Unmarshal([]byte(states), &p.States); err != nil {
		return status, err
	}
	if next > 0 {
		v := time.Unix(next, 0).UTC()
		status.NextRun = &v
	}
	if last > 0 {
		v := time.Unix(last, 0).UTC()
		status.LastRun = &v
	}
	return status, p.Validate(scope)
}

func (s *Store) CleanupStatus(ctx context.Context, scope string) (settings.CleanupStatus, error) {
	return readCleanupStatus(ctx, s.reader(), scope)
}

func (s *Store) SaveCleanupPolicy(ctx context.Context, actor, scope string, p settings.CleanupPolicy) (settings.CleanupStatus, error) {
	var saved settings.CleanupStatus
	if err := p.Validate(scope); err != nil {
		return saved, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return saved, err
	}
	defer tx.Rollback()
	if err = activeAdmin(ctx, tx, actor); err != nil {
		return saved, err
	}
	old, err := readCleanupStatus(ctx, tx, scope)
	if err != nil {
		return saved, err
	}
	kinds, err := json.Marshal(p.Kinds)
	if err != nil {
		return saved, err
	}
	states, err := json.Marshal(p.States)
	if err != nil {
		return saved, err
	}
	result, err := tx.ExecContext(ctx, `UPDATE history_cleanup_policies SET revision=revision+1,enabled=?,retention_days=?,keep_count=?,frequency=?,hour_utc=?,kinds_json=?,states_json=?,next_run=? WHERE scope=? AND revision=?`, p.Enabled, p.RetentionDays, p.KeepCount, p.Frequency, p.HourUTC, string(kinds), string(states), p.Next(time.Now()), scope, p.Revision)
	if err != nil {
		return saved, err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return saved, err
	}
	if n != 1 {
		return saved, auth.ErrConflict
	}
	saved, err = readCleanupStatus(ctx, tx, scope)
	if err != nil {
		return saved, err
	}
	if err = audit(ctx, tx, actor, "settings.cleanup.update", "settings", scope, map[string]any{"before": old.Policy, "after": saved.Policy}); err != nil {
		return saved, err
	}
	return saved, s.commitChanges(tx, realtime.Change{Kind: "settings"})
}

// Both preview and execution use this exact relation. The count floor keeps the
// newest eligible records in the whole selection, including unexpired records.
// Protected records never contribute to the floor.
func cleanupSelection(scope string, p settings.CleanupPolicy, cutoff time.Time) (string, []any) {
	var args []any
	source := "SELECT id,created_at AS record_time FROM audit_logs"
	if scope == settings.TaskHistory {
		source = `SELECT t.id,t.updated_at AS record_time FROM tasks t
WHERE t.state IN ('succeeded','failed','cancelled','rolled_back') AND t.task_type IN ('node.inspect','traffic.calibrate','agent.update')
AND (t.task_type!='agent.update' OR (coalesce(t.last_error,'')!='update_result_unknown' AND EXISTS (
  SELECT 1 FROM tasks u WHERE u.node_id=t.node_id AND u.task_type='agent.update' AND (u.created_at,u.id)>(t.created_at,t.id))))
AND t.task_type IN (` + placeholders(len(p.Kinds)) + `) AND t.state IN (` + placeholders(len(p.States)) + `)`
		for _, k := range p.Kinds {
			args = append(args, k)
		}
		for _, v := range p.States {
			args = append(args, v)
		}
	} else if len(p.Kinds) == 1 {
		if p.Kinds[0] == "system" {
			source += " WHERE actor_id IS NULL"
		} else {
			source += " WHERE actor_id IS NOT NULL"
		}
	}
	query := `WITH candidates AS NOT MATERIALIZED (` + source + `),
expired AS NOT MATERIALIZED (SELECT * FROM candidates WHERE record_time<?),
removable AS (SELECT * FROM expired`
	args = append(args, at(cutoff))
	if p.KeepCount > 0 {
		query += ` WHERE (record_time,id)<(SELECT record_time,id FROM candidates ORDER BY record_time DESC,id DESC LIMIT 1 OFFSET ?)`
		args = append(args, p.KeepCount-1)
	}
	return query + ") ", args
}

func (s *Store) PreviewCleanup(ctx context.Context, scope string, p settings.CleanupPolicy) (settings.CleanupPreview, error) {
	return s.previewCleanupAt(ctx, scope, p, time.Now())
}
func (s *Store) previewCleanupAt(ctx context.Context, scope string, p settings.CleanupPolicy, t time.Time) (settings.CleanupPreview, error) {
	v := settings.CleanupPreview{Cutoff: t.UTC().AddDate(0, 0, -p.RetentionDays)}
	if err := p.Validate(scope); err != nil {
		return v, err
	}
	query, args := cleanupSelection(scope, p, v.Cutoff)
	if p.KeepCount == 0 {
		err := s.reader().QueryRowContext(ctx, query+"SELECT count(*) FROM removable", args...).Scan(&v.Eligible)
		v.Expired = v.Eligible
		return v, err
	}
	err := s.reader().QueryRowContext(ctx, query+"SELECT (SELECT count(*) FROM expired),(SELECT count(*) FROM removable)", args...).Scan(&v.Expired, &v.Eligible)
	return v, err
}

// Claim the persisted schedule and delete in one short transaction. A save,
// a concurrent tick or a retry cannot execute a stale or already claimed slot.
func (s *Store) cleanupBatch(ctx context.Context, scope string, status settings.CleanupStatus, t time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	p := status.Policy
	result, err := tx.ExecContext(ctx, `UPDATE history_cleanup_policies SET next_run=?,last_run=?,last_result='succeeded',last_deleted=0 WHERE scope=? AND revision=? AND next_run=?`, p.Next(t), t.Unix(), scope, p.Revision, status.NextRun.Unix())
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil || n == 0 {
		return err
	}
	cutoff := t.UTC().AddDate(0, 0, -p.RetentionDays)
	query, args := cleanupSelection(scope, p, cutoff)
	table := "audit_logs"
	if scope == settings.TaskHistory {
		table = "tasks"
	}
	result, err = tx.ExecContext(ctx, query+"DELETE FROM "+table+" WHERE id IN (SELECT id FROM removable ORDER BY record_time,id LIMIT 512)", args...)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		return tx.Commit()
	}
	if _, err = tx.ExecContext(ctx, `UPDATE history_cleanup_policies SET last_deleted=? WHERE scope=?`, count, scope); err != nil {
		return err
	}
	if err = audit(ctx, tx, "", "settings.cleanup.run", "settings", scope, map[string]any{"policy": p, "cutoff": at(cutoff), "deleted": count}); err != nil {
		return err
	}
	kind := "settings"
	if scope == settings.TaskHistory {
		kind = "tasks"
	}
	return s.commitChanges(tx, realtime.Change{Kind: kind})
}

func (s *Store) runDueCleanup(ctx context.Context, scope string, t time.Time) error {
	read, cancel := context.WithTimeout(ctx, 5*time.Second)
	status, err := s.CleanupStatus(read, scope)
	cancel()
	if err != nil || status.NextRun == nil || status.NextRun.After(t) {
		return err
	}
	work, stop := context.WithTimeout(ctx, 5*time.Second)
	err = s.cleanupBatch(work, scope, status, t)
	stop()
	if err == nil || ctx.Err() != nil {
		return err
	}
	// All changes rolled back. Record failure only if this slot is still current.
	report, finish := context.WithTimeout(ctx, 5*time.Second)
	defer finish()
	_, recordErr := s.db.ExecContext(report, `UPDATE history_cleanup_policies SET next_run=?,last_run=?,last_result='failed',last_deleted=0 WHERE scope=? AND revision=? AND next_run=?`, status.Policy.Next(t), t.Unix(), scope, status.Policy.Revision, status.NextRun.Unix())
	return errors.Join(err, recordErr)
}

func (s *Store) RunHistoryCleanup(ctx context.Context) {
	for ctx.Err() == nil {
		for _, scope := range []string{settings.TaskHistory, settings.AuditHistory} {
			if err := s.runDueCleanup(ctx, scope, time.Now()); err != nil && ctx.Err() == nil {
				slog.Error("history cleanup failed", "scope", scope, "error", err)
			}
		}
		timer := time.NewTimer(time.Until(time.Now().Truncate(time.Minute).Add(time.Minute)))
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

func validateSnapshotCleanup(ctx context.Context, db *sql.DB) error {
	for _, scope := range []string{settings.TaskHistory, settings.AuditHistory} {
		status, err := readCleanupStatus(ctx, db, scope)
		if err != nil {
			return fmt.Errorf("validate %s cleanup policy: %w", scope, err)
		}
		if status.Policy.Enabled != (status.NextRun != nil) || (status.LastRun == nil) != (status.LastResult == "never") || (status.LastResult != "succeeded" && status.LastDeleted != 0) {
			return fmt.Errorf("invalid %s cleanup schedule", scope)
		}
	}
	return nil
}
