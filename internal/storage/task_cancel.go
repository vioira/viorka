package storage

import (
	"context"
	"database/sql"
	"errors"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/proxy"
	"github.com/vioira/viorka/internal/realtime"
)

// A force finish only releases the Panel's outstanding receipt wait. The
// original operation and attempt remain available for journal reconciliation.
func (s *Store) CancelTask(ctx context.Context, actor, id string, force bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var node, op, state, role string
	var attempt int
	var disconnected, pastDeadline bool
	err = tx.QueryRowContext(ctx, `SELECT t.node_id,t.task_type,t.state,t.attempt,t.deadline_at<=?,n.agent_management_connected=0,u.role FROM tasks t JOIN nodes n ON n.id=t.node_id JOIN users u ON u.id=? AND u.disabled=0 WHERE t.id=?`, now(), actor, id).Scan(&node, &op, &state, &attempt, &pastDeadline, &disconnected, &role)
	if errors.Is(err, sql.ErrNoRows) {
		return auth.ErrNotFound
	}
	if err != nil {
		return err
	}
	if role != "admin" && !(role == "operator" && op == "node.inspect" && !force) {
		return proxy.ErrForbidden
	}
	if force {
		if op != "agent.update" || attempt == 0 || (state != "dispatched" && state != "accepted" && state != "running") || !pastDeadline || !disconnected {
			return auth.ErrConflict
		}
		if _, err = tx.ExecContext(ctx, `UPDATE tasks SET state='failed',last_error='update_result_unknown',updated_at=? WHERE id=?`, now(), id); err != nil {
			return err
		}
		if err = audit(ctx, tx, actor, "task.force_finish", "task", id); err != nil {
			return err
		}
	} else {
		if state != "queued" || attempt != 0 {
			return auth.ErrConflict
		}
		if _, err = tx.ExecContext(ctx, `UPDATE tasks SET state='cancelled',last_error=NULL,updated_at=? WHERE id=?`, now(), id); err != nil {
			return err
		}
		// Keep durable desired configuration for review, but do not immediately
		// recreate the exact operation the administrator cancelled.
		if _, err = tx.ExecContext(ctx, `UPDATE engine_targets SET sync_error='task_cancelled' WHERE EXISTS(SELECT 1 FROM engine_operations o WHERE o.task_id=? AND o.operation='engine.apply' AND o.engine_id=engine_targets.engine_id AND o.revision=engine_targets.revision)`, id); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE engine_operations SET active=0 WHERE task_id=?`, id); err != nil {
			return err
		}
		if op == "certificate.sync" || op == "certificate.inspect" {
			if _, err = expireCertificateClaims(ctx, tx, node); err != nil {
				return err
			}
		}
		if err = audit(ctx, tx, actor, "task.cancel", "task", id); err != nil {
			return err
		}
	}
	return s.commitChanges(tx, realtime.Change{Kind: "tasks", TaskID: id, NodeID: node, UpdateResult: op == "agent.update"}, realtime.Change{Kind: "engines", NodeID: node}, certChanged(""))
}
