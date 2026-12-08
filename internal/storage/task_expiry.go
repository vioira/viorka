package storage

import (
	"context"
	"database/sql"
	"log/slog"
	"time"

	"github.com/vioira/viorka/internal/realtime"
)

const activeTask = "state IN ('queued','dispatched','accepted','running')"

// Scope claim-side cleanup to the locked node. Deadline-side cleanup also
// covers active operation records left by an earlier panel version.
func settleFailedEngineTasks(ctx context.Context, tx *sql.Tx, node string) error {
	scope := ` FROM engine_operations o JOIN tasks t ON t.id=o.task_id WHERE o.active=1 AND t.state='failed' AND (?='' OR t.node_id=?)`
	if _, err := tx.ExecContext(ctx, `UPDATE engines SET status='unknown' WHERE id IN (SELECT o.engine_id`+scope+` AND t.attempt>0 AND o.operation!='engine.inspect' AND NOT EXISTS(SELECT 1 FROM relay_probe_tasks p WHERE p.task_id=t.id))`, node, node); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE engine_operations SET active=0 WHERE task_id IN (SELECT o.task_id`+scope+`)`, node, node)
	return err
}

func (s *Store) Expire(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	t := time.Now()
	// A dispatched update can still return an authenticated journal receipt
	// for 24 hours after its execution deadline.
	rows, err := tx.QueryContext(ctx, `UPDATE tasks SET state='failed',last_error=CASE WHEN task_type='agent.update' AND attempt>0 THEN 'update_result_unknown' ELSE 'deadline_exceeded' END,updated_at=? WHERE id IN (SELECT id FROM tasks WHERE `+activeTask+` AND `+deferredRelayRemoval+` AND deadline_at<=? AND (task_type!='agent.update' OR attempt=0 OR deadline_at<=?) ORDER BY deadline_at,id LIMIT 128) RETURNING id,node_id,task_type`, at(t), at(t), at(t.Add(-24*time.Hour)))
	if err != nil {
		return err
	}
	var changes []realtime.Change
	for rows.Next() {
		var op string
		c := realtime.Change{Kind: "tasks"}
		if err = rows.Scan(&c.TaskID, &c.NodeID, &op); err != nil {
			rows.Close()
			return err
		}
		c.UpdateResult = op == "agent.update"
		changes = append(changes, c)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	if len(changes) > 0 {
		if err = settleFailedEngineTasks(ctx, tx, ""); err != nil {
			return err
		}
		changes = append(changes, realtime.Change{Kind: "engines"})
	}
	// A successful recovery preview has its own expiry, even after the task finished.
	if _, err = tx.ExecContext(ctx, `UPDATE managed_engine_recoveries SET snapshot_encrypted='' WHERE snapshot_encrypted!='' AND task_id IN (SELECT id FROM tasks WHERE task_type='engine.recover' AND deadline_at<=?)`, at(t)); err != nil {
		return err
	}
	certs, err := expireCertificateTasks(ctx, tx)
	if err != nil {
		return err
	}
	if certs {
		changes = append(changes, certChanged(""), realtime.Change{Kind: "tasks"})
	}
	return s.commitChanges(tx, changes...)
}

func (s *Store) nextTaskExpiry(ctx context.Context) (time.Time, error) {
	var normal, journal sql.NullString
	err := s.db.QueryRowContext(ctx, `SELECT min(due), (SELECT min(deadline_at) FROM tasks WHERE `+activeTask+` AND task_type='agent.update' AND attempt>0) FROM (
	 SELECT min(deadline_at) AS due FROM tasks WHERE `+activeTask+` AND (task_type!='agent.update' OR attempt=0) AND `+deferredRelayRemoval+`
	 UNION ALL SELECT min(t.lease_until) FROM certificate_deployments d JOIN tasks t ON t.id=d.active_task_id WHERE t.state IN ('dispatched','accepted')
	 UNION ALL SELECT min(t.deadline_at) FROM managed_engine_recoveries r JOIN tasks t ON t.id=r.task_id WHERE r.snapshot_encrypted!=''
	 UNION ALL SELECT min(t.updated_at) FROM certificate_deployments d JOIN tasks t ON t.id=d.active_task_id WHERE t.state IN ('failed','cancelled')
	) AS deadlines`).Scan(&normal, &journal)
	if err != nil {
		return time.Time{}, err
	}
	var due time.Time
	if normal.Valid {
		due, err = time.Parse(time.RFC3339Nano, normal.String)
		if err != nil {
			return due, err
		}
	}
	if journal.Valid {
		value, err := time.Parse(time.RFC3339Nano, journal.String)
		if err != nil {
			return due, err
		}
		value = value.Add(24 * time.Hour)
		if due.IsZero() || value.Before(due) {
			due = value
		}
	}
	return due, nil
}

func (s *Store) RunTaskExpiry(ctx context.Context) {
	sub := s.events.Subscribe(func(c realtime.Change) bool {
		return c.Kind == "tasks" || c.Kind == "engines" || c.Kind == "access" || c.Kind == "recovery" || c.Kind == "certificate.updated"
	})
	defer sub.Close()
	cleanup := time.NewTicker(time.Hour)
	defer cleanup.Stop()
	timer := time.NewTimer(0)
	defer timer.Stop()
	for ctx.Err() == nil {
		work, cancel := context.WithTimeout(ctx, 5*time.Second)
		due, err := s.nextTaskExpiry(work)
		cancel()
		delay := time.Minute // Recheck after bulk imports or writes without a task event.
		if err != nil {
			slog.Error("query task expiry", "err", err)
			delay = time.Second
		} else if !due.IsZero() && time.Until(due) < delay {
			delay = time.Until(due)
		}
		timer.Reset(delay)
		select {
		case <-ctx.Done():
			return
		case <-sub.Wake:
			sub.Drain()
		case <-cleanup.C:
			work, cancel := context.WithTimeout(ctx, 5*time.Second)
			err := s.pruneTaskHistory(work, time.Now())
			cancel()
			if err != nil && ctx.Err() == nil {
				slog.Error("prune task history", "err", err)
			}
		case <-timer.C:
			if due.IsZero() || time.Now().Before(due) {
				continue
			}
			work, cancel := context.WithTimeout(ctx, 5*time.Second)
			err := s.Expire(work)
			cancel()
			if err != nil && ctx.Err() == nil {
				slog.Error("expire tasks", "err", err)
				select {
				case <-ctx.Done():
					return
				case <-time.After(time.Second):
				}
			}
		}
	}
}

// Resource operations are immutable revision and reconciliation evidence.
// Retire standalone task history in bounded batches, preserving the newest
// update per node and unconfirmed journal receipts for late reconnects.
func (s *Store) pruneTaskHistory(ctx context.Context, t time.Time) error {
	result, err := s.db.ExecContext(ctx, `DELETE FROM tasks WHERE id IN (SELECT t.id FROM tasks t WHERE t.state IN ('succeeded','failed','cancelled','rolled_back') AND t.updated_at<? AND t.task_type IN ('node.inspect','traffic.calibrate','agent.update') AND (t.task_type IN ('node.inspect','traffic.calibrate') OR (t.task_type='agent.update' AND coalesce(t.last_error,'')!='update_result_unknown' AND EXISTS(SELECT 1 FROM tasks u WHERE u.node_id=t.node_id AND u.task_type=t.task_type AND (u.created_at,u.id)>(t.created_at,t.id)))) ORDER BY t.updated_at,t.id LIMIT 512)`, at(t.Add(-90*24*time.Hour)))
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err == nil && count > 0 {
		s.events.Publish(realtime.Change{Kind: "tasks"})
	}
	return err
}
