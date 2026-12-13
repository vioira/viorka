package storage

import (
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/proxy"
	"github.com/vioira/viorka/internal/realtime"
	"github.com/vioira/viorka/internal/subscription"
	v1 "github.com/vioira/viorka/protocol/v1"
)

func restartSharedRecoveryScan(ctx context.Context, tx *sql.Tx, engine string, next time.Time) error {
	if _, err := tx.ExecContext(ctx, `INSERT INTO shared_recovery_scans(engine_id,scan_id,state,next_check) VALUES(?,?,'scanning',?)
 ON CONFLICT(engine_id) DO UPDATE SET scan_id=excluded.scan_id,state='scanning',after_id='',generation='',active_id='',base_revision=0,page_count=0,next_check=excluded.next_check`, engine, auth.Random(), at(next)); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM shared_recovery_orphans WHERE engine_id=?`, engine)
	return err
}

func readSharedRecoveryScan(ctx context.Context, tx *sql.Tx, engine string, detail bool, view *subscription.RestoreStatus) error {
	if view.State != "matched" {
		return nil
	}
	err := tx.QueryRowContext(ctx, `SELECT CASE WHEN z.base_revision!=0 AND z.base_revision!=e.observed_revision THEN 'scanning' ELSE z.state END,
 CASE WHEN z.state='ready' AND z.base_revision=e.observed_revision THEN
 (SELECT count(*) FROM shared_recovery_orphans o WHERE o.engine_id=z.engine_id AND NOT EXISTS(SELECT 1 FROM shared_user_grants g WHERE g.id=o.grant_id))
 ELSE 0 END
 FROM shared_recovery_scans z JOIN engines e ON e.id=z.engine_id WHERE z.engine_id=?`, engine).Scan(&view.OrphanScanState, &view.OrphanCount)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil || !detail || view.OrphanScanState != "ready" {
		return err
	}
	rows, err := tx.QueryContext(ctx, `SELECT o.grant_id,o.service_id,o.version,o.revoking FROM shared_recovery_orphans o
 WHERE o.engine_id=? AND NOT EXISTS(SELECT 1 FROM shared_user_grants g WHERE g.id=o.grant_id) ORDER BY o.grant_id LIMIT 4096`, engine)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var u subscription.OrphanUser
		if err = rows.Scan(&u.GrantID, &u.ServiceID, &u.Version, &u.Revoking); err != nil {
			return err
		}
		view.OrphanUsers = append(view.OrphanUsers, u)
	}
	return rows.Err()
}

func (s *Store) RevokeOrphanUser(ctx context.Context, actor, engine, grant string, version int64, confirm bool) error {
	if !confirm || !proxy.ValidID(grant) || version < 1 || version >= 1<<53-1 {
		return subscription.ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	node, err := recoveryAccessTx(ctx, tx, actor, engine, true)
	if err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `UPDATE shared_recovery_orphans SET revoking=1 WHERE engine_id=? AND grant_id=? AND version=?
 AND NOT EXISTS(SELECT 1 FROM shared_user_grants g WHERE g.id=shared_recovery_orphans.grant_id)
 AND EXISTS(SELECT 1 FROM shared_recovery_scans z JOIN subscription_restore_engines r ON r.engine_id=z.engine_id JOIN engines e ON e.id=r.engine_id JOIN engine_targets et ON et.engine_id=e.id
 WHERE z.engine_id=shared_recovery_orphans.engine_id AND z.scan_id=shared_recovery_orphans.scan_id AND z.state='ready' AND r.state='matched' AND z.base_revision=e.observed_revision AND et.revision=e.observed_revision AND et.sync_error=''
 AND NOT EXISTS(SELECT 1 FROM engine_operations o WHERE o.engine_id=e.id AND o.active=1))`, engine, grant, version)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return subscription.ErrConflict
	}
	if err = audit(ctx, tx, actor, "subscription.recovery.revoke_orphan", "shared_user_grant", grant); err != nil {
		return err
	}
	return s.commitChanges(tx, realtime.Change{Kind: "engines", NodeID: node, EngineID: engine})
}

type recoveryUserJob struct {
	engine, scan, after, generation, op, grant, service string
	version, revision                                   uint64
}

func (s *Store) claimSharedRecovery(ctx context.Context, tx *sql.Tx, node string, outboundIPMode bool) (*v1.TaskDispatch, error) {
	clock := time.Now()
	var j recoveryUserJob
	var state, active, engineVersion string
	var previousRev uint64
	err := tx.QueryRowContext(ctx, `SELECT z.engine_id,z.scan_id,z.state,z.after_id,z.generation,z.active_id,z.base_revision,e.observed_revision,e.version
 FROM shared_recovery_scans z JOIN engines e ON e.id=z.engine_id JOIN nodes n ON n.id=e.node_id
 JOIN subscription_restore_engines r ON r.engine_id=e.id JOIN engine_targets et ON et.engine_id=e.id LEFT JOIN tasks t ON t.id=z.active_id
 WHERE e.node_id=? AND n.state='online' AND n.shared_users_capable=1 AND e.name='xray' AND e.ownership='managed'
 AND (z.state='scanning' OR e.outbound_ip_mode='' OR (n.outbound_ip_mode_capable=1 AND ?=1))
 AND et.revision=e.observed_revision AND et.sync_error='' AND r.state='matched' AND z.next_check<=?
 AND (z.active_id='' OR t.id IS NULL OR t.state IN ('failed','succeeded','cancelled') OR t.deadline_at<=? OR t.lease_until<=?)
 AND (z.state='scanning' OR z.base_revision!=e.observed_revision OR EXISTS(SELECT 1 FROM shared_recovery_orphans o WHERE o.engine_id=e.id AND o.revoking=1))
 AND NOT EXISTS(SELECT 1 FROM engine_operations o WHERE o.engine_id=e.id AND o.active=1)
 AND NOT EXISTS(SELECT 1 FROM tasks b WHERE b.node_id=n.id AND b.state IN ('dispatched','accepted','running') AND (b.lease_until>? OR b.task_type='agent.update'))
 ORDER BY z.next_check,z.engine_id LIMIT 1`, node, outboundIPMode, at(clock), at(clock), at(clock), at(clock)).Scan(&j.engine, &j.scan, &state, &j.after, &j.generation, &active, &previousRev, &j.revision, &engineVersion)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !v1.EngineVersionSupported("xray", engineVersion) {
		return nil, nil
	}
	// Lost replies and changed engine revisions both invalidate the evidence for
	// prior approvals. Enumerate the ledger again before offering a new decision.
	if active != "" || (previousRev != 0 && previousRev != j.revision) {
		return nil, restartSharedRecoveryScan(ctx, tx, j.engine, clock)
	}
	d := &v1.TaskDispatch{TaskID: auth.Random(), ResourceID: j.engine, Engine: &v1.EngineCommand{Name: "xray", Version: engineVersion, Revision: j.revision, RunIntent: "running", Services: []*v1.EngineService{}}}
	if state == "scanning" {
		j.op = "list"
		d.Operation = v1.EngineUserListOperation
		d.Engine.UserList = &v1.EngineUserList{After: j.after, Generation: j.generation}
	} else {
		err = tx.QueryRowContext(ctx, `SELECT grant_id,service_id,version FROM shared_recovery_orphans o WHERE engine_id=? AND scan_id=? AND revoking=1
 AND NOT EXISTS(SELECT 1 FROM shared_user_grants g WHERE g.id=o.grant_id) ORDER BY grant_id LIMIT 1`, j.engine, j.scan).Scan(&j.grant, &j.service, &j.version)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		j.op = "revoke"
		j.version++
		d.Operation = v1.EngineUserOperation
		d.Engine.UserChange = &v1.EngineUserChange{GrantID: j.grant, ServiceID: j.service, Version: j.version, Action: "revoke"}
	}
	deadline := at(clock.Add(5 * time.Minute))
	if _, err = tx.ExecContext(ctx, `INSERT INTO tasks(id,node_id,task_type,idempotency_key,revision,state,created_at,updated_at,deadline_at,max_attempts) VALUES(?,?,?,?,?,'queued',?,?,?,1)`, d.TaskID, node, d.Operation, d.TaskID, j.revision, at(clock), at(clock), deadline); err != nil {
		return nil, err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO shared_recovery_jobs(task_id,engine_id,scan_id,operation,base_revision,after_id,generation,grant_id,service_id,version) VALUES(?,?,?,?,?,?,?,?,?,?)`, d.TaskID, j.engine, j.scan, j.op, j.revision, j.after, j.generation, j.grant, j.service, j.version); err != nil {
		return nil, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE shared_recovery_scans SET active_id=?,base_revision=? WHERE engine_id=?`, d.TaskID, j.revision, j.engine); err != nil {
		return nil, err
	}
	if err = dispatchSharedTask(ctx, tx, d, deadline, clock); err != nil {
		return nil, err
	}
	return d, nil
}

func recordRecoveryUserPage(ctx context.Context, tx *sql.Tx, j recoveryUserJob, page *v1.EngineUserPage, count int) error {
	if page == nil || page.Grants == nil || len(page.Grants) > 64 || len(page.Generation) != 32 || page.Generation != strings.ToLower(page.Generation) ||
		(j.generation != "" && j.generation != page.Generation) || count >= 64 || (count == 63 && page.NextAfter != "") {
		return auth.ErrInvalid
	}
	if _, err := hex.DecodeString(page.Generation); err != nil {
		return auth.ErrInvalid
	}
	after := j.after
	for _, u := range page.Grants {
		if u == nil || !proxy.ValidID(u.GrantID) || !proxy.ValidID(u.ServiceID) || u.Version == 0 || u.Version > 1<<53-1 || u.GrantID <= after {
			return auth.ErrInvalid
		}
		after = u.GrantID
		if !u.Present && !u.PersistencePending {
			continue
		}
		// Ignore any identity already known to the Panel, including tombstones.
		if _, err := tx.ExecContext(ctx, `INSERT INTO shared_recovery_orphans(engine_id,scan_id,grant_id,service_id,version) SELECT ?,?,?,?,?
 WHERE NOT EXISTS(SELECT 1 FROM shared_user_grants WHERE id=?)`, j.engine, j.scan, u.GrantID, u.ServiceID, u.Version, u.GrantID); err != nil {
			return err
		}
	}
	state := "ready"
	if page.NextAfter != "" {
		if len(page.Grants) == 0 || page.NextAfter != after {
			return auth.ErrInvalid
		}
		state = "scanning"
	}
	_, err := tx.ExecContext(ctx, `UPDATE shared_recovery_scans SET state=?,after_id=?,generation=?,active_id='',page_count=page_count+1 WHERE engine_id=?`, state, page.NextAfter, page.Generation, j.engine)
	return err
}

func (s *Store) replySharedRecovery(ctx context.Context, tx *sql.Tx, node, kind string, v v1.TaskReply) error {
	var j recoveryUserJob
	var active, currentScan, state, engineVersion string
	var currentBase, attempt uint64
	var count int
	err := tx.QueryRowContext(ctx, `SELECT j.engine_id,j.scan_id,j.operation,j.base_revision,j.after_id,j.generation,j.grant_id,j.service_id,j.version,z.scan_id,z.active_id,z.page_count,e.observed_revision,t.attempt,t.state,coalesce(e.version,'')
 FROM shared_recovery_jobs j JOIN shared_recovery_scans z ON z.engine_id=j.engine_id JOIN engines e ON e.id=j.engine_id JOIN tasks t ON t.id=j.task_id
 WHERE j.task_id=? AND e.node_id=? AND t.node_id=?`, v.TaskID, node, node).Scan(&j.engine, &j.scan, &j.op, &j.revision, &j.after, &j.generation, &j.grant, &j.service, &j.version, &currentScan, &active, &count, &currentBase, &attempt, &state, &engineVersion)
	if errors.Is(err, sql.ErrNoRows) {
		return auth.ErrNotFound
	}
	if err != nil {
		return err
	}
	if v.ResourceID != j.engine || v.Attempt != attempt {
		return auth.ErrConflict
	}
	if state == "succeeded" || state == "failed" || state == "cancelled" {
		return tx.Commit()
	}
	if state != "dispatched" && state != "accepted" {
		return auth.ErrConflict
	}
	if kind == "task.ack" {
		if v.Engine != nil || v.ErrorCode != "" {
			return auth.ErrInvalid
		}
		if _, err = tx.ExecContext(ctx, `UPDATE tasks SET state='accepted',updated_at=? WHERE id=?`, now(), v.TaskID); err != nil {
			return err
		}
		return tx.Commit()
	}
	r := v.Engine
	if kind != "task.result" || r == nil || r.Name != "xray" || r.Revision != j.revision || r.Configuration != nil || r.Recovery != nil || r.RecoveryRevision != nil || r.RelayProbe != nil || v.UpdateDiagnostic != nil {
		return auth.ErrInvalid
	}
	if v.State == "failed" {
		if !v1.EngineErrorCode(v.ErrorCode) || r.ErrorCode != v.ErrorCode || r.UserState != nil || r.UserPage != nil {
			return auth.ErrInvalid
		}
	} else {
		if r.ErrorCode != "" || v.ErrorCode != "" || r.Diagnostic != nil || r.Version != engineVersion || !v1.EngineVersionSupported("xray", r.Version) || (r.Status != "running" && r.Status != "stopped" && r.Status != "installed") {
			return auth.ErrInvalid
		}
		if j.op == "list" {
			if r.UserState != nil || r.UserPage == nil {
				return auth.ErrInvalid
			}
		} else {
			u := r.UserState
			if r.UserPage != nil || u == nil || u.GrantID != j.grant || u.ServiceID != j.service || u.Version != j.version || u.Present || u.PersistencePending {
				return auth.ErrInvalid
			}
		}
	}
	if _, err = tx.ExecContext(ctx, `UPDATE tasks SET state=?,last_error=?,updated_at=? WHERE id=?`, v.State, v.ErrorCode, now(), v.TaskID); err != nil {
		return err
	}
	if currentScan == j.scan && active == v.TaskID {
		switch {
		case v.State == "failed" || currentBase != j.revision:
			err = restartSharedRecoveryScan(ctx, tx, j.engine, time.Now().Add(30*time.Second))
		case j.op == "list":
			err = recordRecoveryUserPage(ctx, tx, j, r.UserPage, count)
		default:
			if _, err = tx.ExecContext(ctx, `DELETE FROM shared_recovery_orphans WHERE engine_id=? AND scan_id=? AND grant_id=? AND version=? AND revoking=1`, j.engine, j.scan, j.grant, j.version-1); err == nil {
				_, err = tx.ExecContext(ctx, `UPDATE shared_recovery_scans SET active_id='' WHERE engine_id=?`, j.engine)
			}
		}
		if err != nil {
			return err
		}
	}
	return s.commitChanges(tx, realtime.Change{Kind: "tasks", NodeID: node, TaskID: v.TaskID}, realtime.Change{Kind: "engines", NodeID: node, EngineID: j.engine})
}
