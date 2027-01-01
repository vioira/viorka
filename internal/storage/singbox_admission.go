package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/realtime"
	v1 "github.com/vioira/viorka/protocol/v1"
)

// Admission is independent of the published configuration and of the
// immutable grant intent. One managed sing-box per node owns one deny list.
const singboxAdmissionAuditInterval = 5 * time.Minute

type singboxAdmissionWork struct {
	singboxDispatchBase
	sequence, previousBase, observedSequence uint64
	phase, nextCheck, digest, sealed         string
	policy                                   *v1.EngineSingboxAdmission
}

func singboxBlocks(ctx context.Context, tx *sql.Tx, engine string, clock time.Time) ([]*v1.EngineSingboxBlock, error) {
	// One query even for 256 users. An empty observed_revision on reconnect
	// must not release a suspended identity while the grant is being checked.
	rows, err := tx.QueryContext(ctx, `SELECT b.service_id,b.grant_id,b.user_id,b.assigned_at,b.version,b.credential_version,
 u.disabled,q.limit_bytes,q.used_bytes,q.period_start,q.reset_day,q.expires_at,b.sampled_at FROM (
 SELECT l.service_id,'' AS grant_id,l.user_id,l.assigned_at,0 AS version,0 AS credential_version,coalesce(c.sampled_at,'') AS sampled_at
 FROM quota_subscription_services l JOIN engine_targets t ON t.engine_id=l.engine_id
 JOIN json_each(t.public_snapshot,'$.services') j ON json_extract(j.value,'$.id')=l.service_id
 LEFT JOIN service_quota_cursors c ON c.engine_id=l.engine_id AND c.service_id=l.service_id AND c.user_id=l.user_id
 AND c.kind='subscription' AND c.assigned_at=l.assigned_at
 WHERE l.engine_id=? AND CAST(json_extract(j.value,'$.enabled') AS INTEGER)=1
 AND NOT EXISTS(SELECT 1 FROM quota_service_masks m WHERE m.engine_id=l.engine_id AND m.service_id=l.service_id)
 UNION ALL
 SELECT '',g.id,g.user_id,'',g.version,g.credential_version,coalesce(m.sampled_at,'')
 FROM shared_user_grants g JOIN engines e ON e.id=g.engine_id
 LEFT JOIN singbox_grant_meters m ON m.grant_id=g.id AND m.active=1 AND m.credential_version=g.credential_version
 AND m.intent_version=g.version AND m.base_revision=e.observed_revision
 WHERE g.engine_id=? AND g.observed_present=1 AND g.version=g.observed_version AND g.linked=1
 AND g.restore_pending=0 AND g.desired_present=1 AND e.singbox_metering=1
 ) b JOIN users u ON u.id=b.user_id JOIN user_quotas q ON q.user_id=b.user_id AND q.kind='subscription'
 ORDER BY b.service_id,b.grant_id`, engine, engine)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	blocks := []*v1.EngineSingboxBlock{}
	for rows.Next() {
		var user, assigned, period, expires, last string
		var version, credential uint64
		var disabled bool
		var limit, used int64
		var day int
		b := new(v1.EngineSingboxBlock)
		if err = rows.Scan(&b.ServiceID, &b.GrantID, &user, &assigned, &version, &credential, &disabled, &limit, &used, &period, &day, &expires, &last); err != nil {
			return nil, err
		}
		if period < quotaPeriodStart(clock, day) {
			used = 0
		}
		b.Reason = quotaStatus(limit, used, expires, clock)
		if disabled {
			b.Reason = "member_disabled"
		} else if b.Reason == "active" {
			b.Reason = quotaMeterReason(limit > 0, last, day, clock)
			if b.Reason == "" {
				continue
			}
			if b.GrantID != "" {
				b.Reason = grantMeterStale
			}
		}
		if b.GrantID != "" {
			b.Version = &version
			b.CredentialVersion = &credential
		} else {
			b.Assignment = digestJSON([2]string{user, assigned})[:32]
		}
		blocks = append(blocks, b)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Permanent withdrawal must retire the old credential before releasing
	// its mark. An unlink or rotation can race a reversible hold.
	prior, err := tx.QueryContext(ctx, `SELECT b.grant_id,b.reason,b.intent_version,b.credential_version
      FROM singbox_admission_blocks b JOIN shared_user_grants g ON g.id=b.grant_id AND g.engine_id=b.engine_id
      WHERE b.engine_id=? AND g.observed_present=1 AND (g.linked=0 OR g.desired_present=0 OR g.version!=g.observed_version)`, engine)
	if err != nil {
		return nil, err
	}
	defer prior.Close()
	for prior.Next() {
		var version, credential uint64
		b := &v1.EngineSingboxBlock{Version: &version, CredentialVersion: &credential}
		if err := prior.Scan(&b.GrantID, &b.Reason, &version, &credential); err != nil {
			return nil, err
		}
		blocks = append(blocks, b)
	}
	if err := prior.Err(); err != nil {
		return nil, err
	}
	slices.SortFunc(blocks, func(a, b *v1.EngineSingboxBlock) int {
		return strings.Compare(a.ServiceID+"."+a.GrantID, b.ServiceID+"."+b.GrantID)
	})
	return blocks, nil
}

// Read-only precheck and authoritative claim use the same snapshot logic.
// Never let an unconfirmed withdrawal race a change of grant or engine base.
func (s *Store) nextSingboxAdmission(ctx context.Context, tx *sql.Tx, node string, clock time.Time) (*singboxAdmissionWork, error) {
	var w singboxAdmissionWork
	err := tx.QueryRowContext(ctx, `SELECT e.id,e.observed_revision,e.version,e.run_intent,
 coalesce(a.sequence,0),coalesce(a.observed_sequence,0),coalesce(a.base_revision,0),coalesce(a.phase,''),coalesce(a.next_check,''),coalesce(a.policy_sha256,''),coalesce(a.policy_encrypted,'')
 FROM engines e JOIN nodes n ON n.id=e.node_id JOIN engine_targets t ON t.engine_id=e.id
 LEFT JOIN singbox_admission a ON a.engine_id=e.id
 WHERE e.node_id=? AND n.singbox_admission_capable=1 AND e.name='sing-box' AND e.ownership='managed'
 AND e.status IN ('running','stopped','installed') AND e.observed_revision>0
 AND t.revision<=e.observed_revision AND t.sync_error=''
 AND NOT EXISTS(SELECT 1 FROM subscription_restore_engines r WHERE r.engine_id=e.id AND r.state!='matched')
 AND NOT EXISTS(SELECT 1 FROM singbox_user_jobs j WHERE j.engine_id=e.id AND j.action='sync' AND j.reconciled=0)
 AND NOT EXISTS(SELECT 1 FROM engine_operations o WHERE o.engine_id=e.id AND o.active=1)
 AND NOT EXISTS(SELECT 1 FROM tasks k WHERE k.node_id=e.node_id AND k.state IN ('dispatched','accepted','running') AND (k.lease_until>? OR k.task_type='agent.update'))
 AND (a.engine_id IS NOT NULL OR EXISTS(SELECT 1 FROM quota_subscription_services q WHERE q.engine_id=e.id)
      OR EXISTS(SELECT 1 FROM shared_user_grants g WHERE g.engine_id=e.id AND g.observed_present=1))`, node, at(clock)).Scan(&w.engine, &w.revision, &w.version, &w.runIntent, &w.sequence, &w.observedSequence, &w.previousBase, &w.phase, &w.nextCheck, &w.digest, &w.sealed)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !v1.EngineVersionSupported("sing-box", w.version) || (w.phase == "apply" || w.phase == "inspect") && w.nextCheck > at(clock) {
		return nil, nil
	}
	if (w.phase == "apply" || w.phase == "inspect") && w.previousBase == w.revision {
		raw, err := s.openEngine("singbox-admission:"+w.engine, w.sealed)
		if err != nil {
			return nil, err
		}
		if err = json.Unmarshal(raw, &w.policy); err != nil {
			return nil, err
		}
		if !w.policy.Valid() || w.policy.Digest() != w.digest || w.policy.Sequence != w.sequence {
			return nil, auth.ErrConflict
		}
		w.policy.Inspect = true
		return &w, nil
	}
	blocks, err := singboxBlocks(ctx, tx, w.engine, clock)
	if err != nil {
		return nil, err
	}
	if len(blocks) == 0 && w.sequence == 0 {
		return nil, nil
	}
	p := &v1.EngineSingboxAdmission{Sequence: w.sequence, Blocks: blocks}
	if p.Digest() == w.digest && (w.revision == w.previousBase || len(blocks) == 0) {
		if w.nextCheck > at(clock) {
			return nil, nil
		}
		if w.phase == "confirmed" {
			if len(blocks) == 0 || w.nextCheck == "" {
				return nil, nil
			}
			p.Inspect = true
			w.policy = p
			return &w, nil
		}
	}
	p.Sequence = max(w.sequence, w.observedSequence) + 1
	if !p.Valid() {
		return nil, auth.ErrInvalid
	}
	w.policy = p
	return &w, nil
}

func (s *Store) claimSingboxAdmission(ctx context.Context, tx *sql.Tx, node string, clock time.Time) (*v1.TaskDispatch, error) {
	w, err := s.nextSingboxAdmission(ctx, tx, node, clock)
	if err != nil || w == nil {
		return nil, err
	}
	p := w.policy
	task := auth.Random()
	action := "inspect"
	if !p.Inspect {
		action = "apply"
		raw, err := json.Marshal(p)
		if err != nil {
			return nil, err
		}
		w.sealed, err = s.sealEngine("singbox-admission:"+w.engine, raw)
		if err != nil {
			return nil, err
		}
	}
	deadline := at(clock.Add(2 * time.Minute))
	// Supersede only expired leases. A late result cannot supersede an inspection.
	if _, err = tx.ExecContext(ctx, `UPDATE tasks SET state='failed',last_error='engine_result_unknown',updated_at=? WHERE task_type=? AND state IN ('accepted','dispatched')
 AND id=(SELECT task_id FROM singbox_admission WHERE engine_id=?) AND (lease_until<=? OR lease_until IS NULL)`, at(clock), v1.EngineSingboxAdmissionOperation, w.engine, at(clock)); err != nil {
		return nil, err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO tasks(id,node_id,task_type,idempotency_key,revision,state,created_at,updated_at,deadline_at,max_attempts)
 VALUES(?,?,?,?,?,'queued',?,?,?,1)`, task, node, v1.EngineSingboxAdmissionOperation, task, w.revision, at(clock), at(clock), deadline); err != nil {
		return nil, err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO singbox_admission(engine_id,sequence,base_revision,policy_encrypted,policy_sha256,phase,task_id)
 VALUES(?,?,?,?,?,?,?) ON CONFLICT(engine_id) DO UPDATE SET sequence=excluded.sequence,base_revision=excluded.base_revision,
 policy_encrypted=excluded.policy_encrypted,policy_sha256=excluded.policy_sha256,phase=excluded.phase,task_id=excluded.task_id,next_check=''`,
		w.engine, p.Sequence, w.revision, w.sealed, p.Digest(), action, task); err != nil {
		return nil, err
	}
	if !p.Inspect {
		// A new scope starts an independent failure count.
		check := *p
		check.Sequence = w.sequence
		if check.Digest() != w.digest || w.previousBase != w.revision {
			if _, err := tx.ExecContext(ctx, `UPDATE singbox_admission SET unprotected_checks=0,last_error='' WHERE engine_id=?`, w.engine); err != nil {
				return nil, err
			}
		}
		if _, err = tx.ExecContext(ctx, `UPDATE singbox_admission_blocks SET requested=0 WHERE engine_id=?`, w.engine); err != nil {
			return nil, err
		}
		for _, b := range p.Blocks {
			var version, credential uint64
			if b.GrantID != "" {
				version, credential = *b.Version, *b.CredentialVersion
			}
			if _, err = tx.ExecContext(ctx, `INSERT INTO singbox_admission_blocks(engine_id,service_id,grant_id,reason,requested,assignment,intent_version,credential_version) VALUES(?,?,?,?,1,?,?,?)
    ON CONFLICT(engine_id,service_id,grant_id) DO UPDATE SET reason=excluded.reason,requested=1,assignment=excluded.assignment,intent_version=excluded.intent_version,credential_version=excluded.credential_version`, w.engine, b.ServiceID, b.GrantID, b.Reason, b.Assignment, version, credential); err != nil {
				return nil, err
			}
		}
		if err = audit(ctx, tx, "", "quota.admission", "engine", w.engine); err != nil {
			return nil, err
		}
	}
	cmd := &v1.EngineCommand{Name: "sing-box", Revision: w.revision, Version: w.version, RunIntent: w.runIntent, Services: []*v1.EngineService{}, SingboxAdmission: p}
	d := &v1.TaskDispatch{TaskID: task, ResourceID: w.engine, Operation: v1.EngineSingboxAdmissionOperation, Engine: cmd}
	if err = dispatchSharedTask(ctx, tx, d, deadline, clock); err != nil {
		return nil, err
	}
	return d, nil
}

func (s *Store) replySingboxAdmission(ctx context.Context, tx *sql.Tx, node, kind string, r v1.TaskReply, fresh bool) error {
	var engine, taskState, version, phase, hash string
	var attempt, base, sequence, current, confirmed, observedSequence uint64
	var unprotected int
	err := tx.QueryRowContext(ctx, `SELECT t.state,t.attempt,a.engine_id,a.base_revision,a.sequence,a.phase,a.policy_sha256,e.observed_revision,e.version,a.confirmed_sequence,a.observed_sequence,a.unprotected_checks
 FROM tasks t JOIN singbox_admission a ON a.task_id=t.id JOIN engines e ON e.id=a.engine_id AND e.node_id=t.node_id
 WHERE t.id=? AND t.node_id=? AND t.task_type=?`, r.TaskID, node, v1.EngineSingboxAdmissionOperation).Scan(&taskState, &attempt, &engine, &base, &sequence, &phase, &hash, &current, &version, &confirmed, &observedSequence, &unprotected)
	if errors.Is(err, sql.ErrNoRows) {
		return auth.ErrConflict
	}
	if err != nil {
		return err
	}
	if engine != r.ResourceID || attempt != r.Attempt || current != base {
		return auth.ErrConflict
	}
	if taskState == "failed" || taskState == "succeeded" {
		return tx.Commit()
	}
	if taskState != "accepted" && taskState != "dispatched" {
		return auth.ErrConflict
	}
	if !fresh {
		return s.expireLateReply(ctx, tx, node, r.TaskID)
	}
	if kind == "task.ack" {
		if r.Engine != nil || r.ErrorCode != "" {
			return auth.ErrInvalid
		}
		return s.commitTaskAck(ctx, tx, node, r.TaskID, taskState)
	}
	e := r.Engine
	if e == nil || e.Revision != base || e.Name != "sing-box" || e.Version != version || e.Configuration != nil || e.Recovery != nil || e.RecoveryRevision != nil || e.InstalledRevision != nil || e.RelayProbe != nil || e.SingboxUsers != nil || e.UserPage != nil || e.UserState != nil || !v1.ValidEngineDiagnostic(e.Diagnostic) {
		return auth.ErrInvalid
	}
	clock := time.Now()
	observed := e.SingboxAdmission
	next, code := "", ""
	if r.State == "failed" {
		if !v1.EngineErrorCode(r.ErrorCode) || e.ErrorCode != r.ErrorCode || observed != nil {
			return auth.ErrInvalid
		}
		phase, code, next = "inspect", r.ErrorCode, at(clock.Add(singboxBatchRetry))
	} else {
		if !observed.Valid() || observed.Sequence != sequence || observed.PolicySHA256 != hash || observed.SampledAt.After(clock.Add(time.Minute)) ||
			e.ErrorCode != "" || r.ErrorCode != "" || e.Diagnostic != nil || (e.Status != "running" && e.Status != "stopped") {
			return auth.ErrInvalid
		}
		switch observed.State {
		case "absent", "drift", "unprotected":
			if phase != "inspect" {
				return auth.ErrInvalid
			}
			phase, code, next = "retry", "engine_admission_mismatch", at(clock.Add(2*time.Second))
			if observed.ObservedSequence != nil {
				observedSequence = max(observedSequence, *observed.ObservedSequence)
			}
			// A timeout, lost response, stale journal or cleanup failure never
			// justifies a restart. Two positive reads of missing enforcement
			// after local installation attempts activate the legacy safety path.
			if observed.State == "unprotected" {
				var wanted bool
				if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM singbox_admission_blocks WHERE engine_id=? AND requested=1)`, engine).Scan(&wanted); err != nil {
					return err
				}
				if !wanted {
					return auth.ErrInvalid
				}
				unprotected = min(unprotected+1, 2)
				if unprotected == 2 {
					code, next = "engine_admission_unprotected", at(clock.Add(time.Minute))
					if err := audit(ctx, tx, "", "quota.admission.fallback", "engine", engine); err != nil {
						return err
					}
					if _, err := tx.ExecContext(ctx, `UPDATE shared_user_grants SET next_check='' WHERE engine_id=? AND id IN
						(SELECT grant_id FROM singbox_admission_blocks WHERE engine_id=? AND requested=1 AND grant_id!='')`, engine, engine); err != nil {
						return err
					}
				}
			} else {
				unprotected = 0
			}
		case "applied", "cleanup_pending", "meter_pending":
			if observed.State != "applied" {
				var held bool
				if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM singbox_admission_blocks WHERE engine_id=? AND requested=1)`, engine).Scan(&held); err != nil {
					return err
				}
				if !held {
					return auth.ErrInvalid
				}
			}
			unprotected = 0
			if confirmed != sequence {
				if err = recordAdmissionMeters(ctx, tx, node, engine, base, observed, clock, observedSequence != 0); err != nil {
					return err
				}
				confirmed = sequence
				observedSequence = 0
			}
			if _, err = tx.ExecContext(ctx, `DELETE FROM singbox_admission_blocks WHERE engine_id=? AND requested=0`, engine); err != nil {
				return err
			}
			if _, err = tx.ExecContext(ctx, `UPDATE singbox_admission_blocks SET confirmed=1 WHERE engine_id=?`, engine); err != nil {
				return err
			}
			phase = "confirmed"
			var active bool
			if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM singbox_admission_blocks WHERE engine_id=?)", engine).Scan(&active); err != nil {
				return err
			}
			if active {
				next = at(clock.Add(singboxAdmissionAuditInterval))
			}
			if observed.State != "applied" {
				phase, code, next = "retry", "engine_admission_"+observed.State, at(clock.Add(time.Minute))
			}
		}
	}
	if _, err = tx.ExecContext(ctx, `UPDATE singbox_admission SET phase=?,last_error=?,next_check=?,confirmed_sequence=?,observed_sequence=?,unprotected_checks=? WHERE engine_id=?`, phase, code, next, confirmed, observedSequence, unprotected, engine); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE tasks SET state=?,last_error=?,updated_at=? WHERE id=?`, r.State, r.ErrorCode, at(clock), r.TaskID); err != nil {
		return err
	}
	return s.commitChanges(tx, realtime.Change{Kind: "tasks", NodeID: node, TaskID: r.TaskID}, realtime.Change{Kind: "engines", NodeID: node, EngineID: engine, QuotaMeterChanged: true})
}

// Charge through the pause boundary. For a release the confirmed hold still
// exists, so these same writers advance the baseline without billing control
// packets observed while the subject was blocked.
func recordAdmissionMeters(ctx context.Context, tx *sql.Tx, node, engine string, base uint64, r *v1.EngineSingboxAdmissionResult, clock time.Time, rebased bool) error {
	// Telemetry can overtake the WSS result. Hold back only the changing
	// cursors until this transaction installs the true boundary sample. Later
	// cumulative samples will account for any bytes sent after a release.
	if _, err := tx.ExecContext(ctx, `UPDATE singbox_admission SET confirmed_sequence=sequence WHERE engine_id=? AND sequence=?`, engine, r.Sequence); err != nil {
		return err
	}
	type binding struct {
		current, requested, confirmed bool
		service                       string
		intent, credential            uint64
	}
	rows, err := tx.QueryContext(ctx, `SELECT b.service_id,b.grant_id,b.assignment,b.requested,b.confirmed,coalesce(l.user_id,''),coalesce(l.assigned_at,''),
 coalesce(m.service_id,''),b.intent_version,b.credential_version FROM singbox_admission_blocks b
 LEFT JOIN quota_subscription_services l ON l.engine_id=b.engine_id AND l.service_id=b.service_id
 AND EXISTS(SELECT 1 FROM engine_targets t JOIN json_each(t.public_snapshot,'$.services') j ON json_extract(j.value,'$.id')=l.service_id
      WHERE t.engine_id=l.engine_id AND CAST(json_extract(j.value,'$.enabled') AS INTEGER)=1)
 LEFT JOIN singbox_grant_meters m ON m.engine_id=b.engine_id AND m.grant_id=b.grant_id AND m.intent_version=b.intent_version
 AND m.credential_version=b.credential_version AND m.active=1 AND m.base_revision=?
 WHERE b.engine_id=?`, base, engine)
	if err != nil {
		return err
	}
	defer rows.Close()
	bindings := map[[2]string]binding{}
	for rows.Next() {
		var service, grant, digest, user, assigned string
		var b binding
		if err := rows.Scan(&service, &grant, &digest, &b.requested, &b.confirmed, &user, &assigned, &b.service, &b.intent, &b.credential); err != nil {
			return err
		}
		b.current = b.service != "" || user != "" && digestJSON([2]string{user, assigned})[:32] == digest
		bindings[[2]string{service, grant}] = b
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, m := range r.Meters {
		key := [2]string{m.ServiceID, m.GrantID}
		b, ok := bindings[key]
		if !ok && rebased { // A restored snapshot cannot own an unknown later assignment.
			continue
		}
		if !ok {
			return auth.ErrInvalid
		}
		delete(bindings, key)
		// Never transfer the previous assignment's tail to its successor.
		if !b.current {
			continue
		}
		if m.ServiceID != "" {
			a := &v1.TelemetryEngineServiceActivity{EngineID: engine, ServiceID: m.ServiceID, Revision: base, Bytes: &m.Up, CounterEpoch: m.Epoch}
			if _, err := recordQuotaCounter(ctx, tx, node, a, r.SampledAt, clock); err != nil {
				return err
			}
			continue
		}
		item := &v1.TelemetryEngineUserTraffic{EngineID: engine, ServiceID: b.service, GrantID: m.GrantID, Version: b.intent, CredentialVersion: &b.credential, EngineRevision: &base, Generation: m.Epoch, Uplink: m.Up, Downlink: m.Down}
		if err := recordSingboxGrantUsage(ctx, tx, node, item, r.SampledAt, clock, nil); err != nil {
			return err
		}
	}
	for _, b := range bindings {
		// An earlier request may never have reached the Agent. A subsequent
		// empty policy then has no hold to release or meter to return for it.
		// Never waive the baseline of a previously confirmed hold.
		if b.current && (b.confirmed || b.requested) && (!b.requested || r.State != "meter_pending") {
			return auth.ErrInvalid
		}
	}
	return nil
}
