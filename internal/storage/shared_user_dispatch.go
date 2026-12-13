package storage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/realtime"
	v1 "github.com/vioira/viorka/protocol/v1"
)

const sharedServingService = `EXISTS(SELECT 1 FROM json_each(et.public_snapshot,'$.services') item
 WHERE json_extract(item.value,'$.id')=g.service_id AND CAST(json_extract(item.value,'$.shared_users') AS TEXT)='1'
 AND CAST(json_extract(item.value,'$.enabled') AS TEXT)='1' AND CAST(json_extract(item.value,'$.pending_delete') AS TEXT)='0')`

// Revisit quota and publication state without competing with administrative
// engine operations. This also covers clock-driven expiry and the first meter
// obtained after a limited account's private measurement identity is prepared.
func (s *Store) refreshSharedGrants(ctx context.Context, tx *sql.Tx, node string, clock time.Time) error {
	rows, err := tx.QueryContext(ctx, `SELECT g.id,g.user_id,g.version,g.linked,g.desired_present,g.observed_version,g.observed_present,g.observed_revision,e.observed_revision,g.last_error,
 e.status='running' AND e.run_intent='running' AND `+sharedServingService+` FROM shared_user_grants g
 JOIN engines e ON e.id=g.engine_id JOIN engine_targets et ON et.engine_id=e.id
 WHERE e.node_id=? AND e.name='xray' AND g.restore_pending=0 AND (g.linked=1 OR g.observed_present=1 OR g.observed_version!=g.version)
 AND g.next_check<=? AND et.revision=e.observed_revision AND et.sync_error=''
 AND NOT EXISTS(SELECT 1 FROM engine_operations o WHERE o.engine_id=e.id AND o.active=1)
 AND NOT EXISTS(SELECT 1 FROM subscription_restore_engines z WHERE z.engine_id=e.id AND z.state!='matched')
 ORDER BY g.next_check,g.id LIMIT 96`, node, at(clock))
	if err != nil {
		return err
	}
	type pending struct {
		id, user, lastError                          string
		version, observedVersion, base, observedBase int64
		linked, desired, present, serving            bool
	}
	var due []pending
	for rows.Next() {
		var p pending
		if err = rows.Scan(&p.id, &p.user, &p.version, &p.linked, &p.desired, &p.observedVersion, &p.present, &p.observedBase, &p.base, &p.lastError, &p.serving); err != nil {
			rows.Close()
			return err
		}
		due = append(due, p)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, p := range due {
		if _, err = tx.ExecContext(ctx, `UPDATE shared_user_grants SET next_check=? WHERE id=?`, at(clock.Add(30*time.Second)), p.id); err != nil {
			return err
		}
		desired := false
		if p.linked && p.serving {
			desired, err = sharedGrantQuotaAllows(ctx, tx, p.id, p.user, clock)
			if err != nil {
				return err
			}
		}
		if desired != p.desired {
			if _, err = tx.ExecContext(ctx, `UPDATE shared_user_grants SET version=version+1,desired_present=? WHERE id=?`, desired, p.id); err != nil {
				return err
			}
			if err = s.recordSharedIntent(ctx, tx, p.id, ""); err != nil {
				return err
			}
			continue
		}
		if p.observedVersion == p.version && p.observedBase == p.base && p.present == desired && p.lastError == "" {
			continue
		}
		var existing bool
		if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM shared_user_jobs j JOIN tasks t ON t.id=j.task_id WHERE j.grant_id=? AND j.version=? AND t.state IN ('queued','dispatched','accepted'))`, p.id, p.version).Scan(&existing); err != nil {
			return err
		}
		if !existing {
			// A timed out mutation could already have reached the engine. Probe its
			// actual identity/version before deciding to issue another mutation.
			if _, err = queueSharedJob(ctx, tx, p.id, node, p.version, "inspect"); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Store) claimSharedUser(ctx context.Context, tx *sql.Tx, node string, outboundIPMode bool) (*v1.TaskDispatch, error) {
	clock := time.Now()
	if err := s.refreshSharedGrants(ctx, tx, node, clock); err != nil {
		return nil, err
	}
	var d v1.TaskDispatch
	var g v1.EngineUserChange
	var revision uint64
	var deadline, encrypted, lastError, engineVersion string
	err := tx.QueryRowContext(ctx, `SELECT t.id,t.deadline_at,j.operation,g.id,g.service_id,g.version,g.credential_encrypted,e.id,e.observed_revision,g.last_error,e.version
 FROM shared_user_jobs j JOIN tasks t ON t.id=j.task_id JOIN shared_user_grants g ON g.id=j.grant_id AND j.version=g.version
 JOIN engines e ON e.id=g.engine_id JOIN nodes n ON n.id=e.node_id JOIN engine_targets et ON et.engine_id=e.id
 WHERE t.node_id=? AND n.state='online' AND n.shared_users_capable=1 AND e.name='xray' AND e.ownership='managed'
 AND (j.operation='inspect' OR e.outbound_ip_mode='' OR (n.outbound_ip_mode_capable=1 AND ?=1))
 AND t.state='queued' AND t.deadline_at>? AND g.restore_pending=0
 AND e.observed_revision=et.revision AND et.sync_error=''
 AND (j.operation!='ensure' OR (e.status='running' AND e.run_intent='running' AND `+sharedServingService+`))
 AND NOT EXISTS(SELECT 1 FROM engine_operations o WHERE o.engine_id=e.id AND o.active=1)
 AND NOT EXISTS(SELECT 1 FROM subscription_restore_engines z WHERE z.engine_id=e.id AND z.state!='matched')
 AND NOT EXISTS(SELECT 1 FROM tasks b WHERE b.node_id=t.node_id AND b.state IN ('dispatched','accepted','running') AND (b.lease_until>? OR b.task_type='agent.update'))
 ORDER BY CASE j.operation WHEN 'revoke' THEN 0 ELSE 1 END,t.created_at,t.id LIMIT 1`, node, outboundIPMode, at(clock), at(clock)).Scan(&d.TaskID, &deadline, &g.Action, &g.GrantID, &g.ServiceID, &g.Version, &encrypted, &d.ResourceID, &revision, &lastError, &engineVersion)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !v1.EngineVersionSupported("xray", engineVersion) {
		return nil, nil
	}
	if lastError == "verify_restored_version" {
		g.Action = "inspect"
	}
	if g.Action == "ensure" {
		// Quota can change between queuing and dispatch. An expired or stale
		// credential must never be sent based on the earlier decision.
		var user string
		if err = tx.QueryRowContext(ctx, `SELECT user_id FROM shared_user_grants WHERE id=?`, g.GrantID).Scan(&user); err != nil {
			return nil, err
		}
		allowed, err := sharedGrantQuotaAllows(ctx, tx, g.GrantID, user, clock)
		if err != nil {
			return nil, err
		}
		if !allowed {
			if _, err = tx.ExecContext(ctx, `UPDATE shared_user_grants SET desired_present=0,version=version+1,next_check='' WHERE id=?`, g.GrantID); err != nil {
				return nil, err
			}
			return nil, s.recordSharedIntent(ctx, tx, g.GrantID, "")
		}
		raw, err := s.openEngine("shared-grant:"+g.GrantID, encrypted)
		if err != nil {
			return nil, err
		}
		g.Uuid = string(raw)
	}
	d.Engine = &v1.EngineCommand{Name: "xray", Version: engineVersion, RunIntent: "running", Revision: revision, Services: []*v1.EngineService{}, UserChange: &g}
	d.Operation = v1.EngineUserOperation
	if err = dispatchSharedTask(ctx, tx, &d, deadline, clock); err != nil {
		return nil, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE shared_user_jobs SET base_revision=?,operation=? WHERE task_id=?`, revision, g.Action, d.TaskID); err != nil {
		return nil, err
	}
	return &d, nil
}

func dispatchSharedTask(ctx context.Context, tx *sql.Tx, d *v1.TaskDispatch, deadline string, clock time.Time) error {
	if err := d.Engine.Validate(d.Operation); err != nil {
		return err
	}
	raw, err := json.Marshal(d.Engine)
	if err != nil {
		return err
	}
	hash := sha256.Sum256(raw)
	d.ConfigSHA256 = hex.EncodeToString(hash[:])
	d.ResourceKind = "engine"
	d.IdempotencyKey = d.TaskID
	attempt := uint64(1)
	d.Attempt = &attempt
	if d.DeadlineAt, err = time.Parse(time.RFC3339Nano, deadline); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE tasks SET state='dispatched',attempt=1,lease_until=?,updated_at=? WHERE id=? AND state='queued'`, at(clock.Add(45*time.Second)), at(clock), d.TaskID); err != nil {
		return err
	}
	return nil
}

func (s *Store) replySharedUser(ctx context.Context, tx *sql.Tx, node, kind string, v v1.TaskReply) error {
	var state, op, engine, service, id, lastError, engineVersion string
	var attempt, version, base, currentVersion, currentBase uint64
	var desired, isolated bool
	err := tx.QueryRowContext(ctx, `SELECT t.state,t.attempt,j.operation,j.version,j.base_revision,g.id,g.service_id,e.id,g.version,e.observed_revision,g.desired_present,g.last_error,g.restore_pending,coalesce(e.version,'')
 FROM shared_user_jobs j JOIN tasks t ON t.id=j.task_id JOIN shared_user_grants g ON g.id=j.grant_id JOIN engines e ON e.id=g.engine_id
 WHERE j.task_id=? AND t.node_id=? AND e.node_id=?`, v.TaskID, node, node).Scan(&state, &attempt, &op, &version, &base, &id, &service, &engine, &currentVersion, &currentBase, &desired, &lastError, &isolated, &engineVersion)
	if errors.Is(err, sql.ErrNoRows) {
		return auth.ErrNotFound
	}
	if err != nil {
		return err
	}
	if v.ResourceID != engine || attempt != v.Attempt {
		return auth.ErrConflict
	}
	if state == "failed" || state == "cancelled" || state == "succeeded" {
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
	if r == nil || r.Name != "xray" || r.Revision != base || r.Configuration != nil || r.Recovery != nil || r.RecoveryRevision != nil || r.RelayProbe != nil || r.UserPage != nil || v.UpdateDiagnostic != nil {
		return auth.ErrInvalid
	}
	if v.State == "failed" {
		if !v1.EngineErrorCode(v.ErrorCode) || r.ErrorCode != v.ErrorCode || r.UserState != nil {
			return auth.ErrInvalid
		}
	} else {
		u := r.UserState
		if (r.Status != "running" && r.Status != "stopped" && r.Status != "installed") || r.Version != engineVersion || !v1.EngineVersionSupported("xray", r.Version) || r.ErrorCode != "" || v.ErrorCode != "" || r.Diagnostic != nil || u == nil || u.ServiceID != service || u.GrantID != id || u.Version > 1<<53-1 || (op != "inspect" && (u.PersistencePending || u.Version != version || u.Present != (op == "ensure"))) || (u.Present && r.Status != "running") {
			return auth.ErrInvalid
		}
	}
	if _, err = tx.ExecContext(ctx, `UPDATE tasks SET state=?,last_error=?,updated_at=? WHERE id=?`, v.State, v.ErrorCode, now(), v.TaskID); err != nil {
		return err
	}
	if version == currentVersion && base == currentBase && !isolated {
		if v.State == "failed" {
			// Preserve the previous observation. An inspect will decide whether
			// a failed or interrupted change has already converged.
			code := v.ErrorCode
			if lastError == "verify_restored_version" {
				code = lastError
			}
			_, err = tx.ExecContext(ctx, `UPDATE shared_user_grants SET last_error=?,next_check=? WHERE id=?`, code, at(time.Now().Add(30*time.Second)), id)
		} else {
			u := r.UserState
			switch {
			case op == "inspect" && (lastError == "verify_restored_version" || !desired && u.Version > version):
				// A restored Panel can be behind the Agent. Only the newly
				// requested rotation is allowed to supersede its actual fence.
				if u.Version >= 1<<53-1 {
					return auth.ErrConflict
				}
				_, err = tx.ExecContext(ctx, `UPDATE shared_user_grants SET version=?,observed_version=0,observed_revision=0,last_error='',next_check='' WHERE id=?`, max(version, u.Version)+1, id)
				if err == nil {
					err = s.recordSharedIntent(ctx, tx, id, "")
				}
			case u.Version == version && u.Present == desired && !u.PersistencePending:
				_, err = tx.ExecContext(ctx, `UPDATE shared_user_grants SET observed_version=?,observed_revision=?,observed_present=?,last_error='',next_check='' WHERE id=?`, version, base, u.Present, id)
			case u.Version > version:
				_, err = tx.ExecContext(ctx, `UPDATE shared_user_grants SET restore_pending=1,last_error='verify_restored_version' WHERE id=?`, id)
			default:
				action := "revoke"
				if desired {
					action = "ensure"
				}
				if _, err = queueSharedJob(ctx, tx, id, node, int64(version), action); err == nil {
					_, err = tx.ExecContext(ctx, `UPDATE shared_user_grants SET observed_version=?,observed_present=?,observed_revision=?,last_error='grant_pending' WHERE id=?`, u.Version, u.Present, base, id)
				}
			}
		}
		if err != nil {
			return err
		}
	}
	return s.commitChanges(tx, realtime.Change{Kind: "tasks", NodeID: node, TaskID: v.TaskID}, realtime.Change{Kind: "engines", NodeID: node, EngineID: engine})
}
