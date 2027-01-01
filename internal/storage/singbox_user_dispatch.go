package storage

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/realtime"
	v1 "github.com/vioira/viorka/protocol/v1"
)

const singboxBatchRetry = 15 * time.Second

type singboxDispatchBase struct {
	engine, runIntent, version string
	liveQuota                  bool
	revision                   uint64
}

// Each job is leased under the existing node dispatch lock. Only sync creates
// a pending mutation fence. If a reply is lost, inspect that exact batch ID
// before taking a newer snapshot of intent or letting a base operation run.
func (s *Store) claimSingboxUsers(ctx context.Context, tx *sql.Tx, node string, outboundIPMode bool) (*v1.TaskDispatch, error) {
	clock := time.Now()
	var busy bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM tasks
 WHERE node_id=? AND state IN ('dispatched','accepted','running') AND (lease_until>? OR task_type='agent.update'))`, node, at(clock)).Scan(&busy); err != nil || busy {
		return nil, err
	}
	var base singboxDispatchBase
	err := tx.QueryRowContext(ctx, `SELECT e.id,e.observed_revision,e.run_intent,e.version,n.singbox_admission_capable FROM engines e JOIN nodes n ON n.id=e.node_id
 WHERE n.id=? AND n.state='online' AND n.engine_capable=1 AND n.singbox_users_capable=1
 AND (e.outbound_ip_mode='' OR (n.outbound_ip_mode_capable=1 AND ?=1))
 AND e.name='sing-box' AND e.ownership='managed' AND e.observed_revision>0
 AND NOT EXISTS(SELECT 1 FROM subscription_restore_engines r WHERE r.engine_id=e.id AND r.state!='matched')`, node, outboundIPMode).Scan(&base.engine, &base.revision, &base.runIntent, &base.version, &base.liveQuota)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	if !v1.EngineVersionSupported("sing-box", base.version) {
		return nil, nil
	}
	var pendingID string
	var pendingBase uint64
	var nextCheck string
	err = tx.QueryRowContext(ctx, `SELECT batch_id,base_revision,next_check FROM singbox_user_jobs WHERE engine_id=? AND action='sync' AND reconciled=0`, base.engine).Scan(&pendingID, &pendingBase, &nextCheck)
	if err == nil {
		if pendingBase != base.revision || nextCheck > at(clock) {
			return nil, nil
		}
		if _, err = tx.ExecContext(ctx, `UPDATE singbox_user_jobs SET next_check=? WHERE engine_id=? AND batch_id=? AND action='sync'`, at(clock.Add(singboxBatchRetry)), base.engine, pendingID); err != nil {
			return nil, err
		}
		return s.queueSingboxUserJob(ctx, tx, node, base, &v1.EngineSingboxUserBatch{BatchID: pendingID, Action: "inspect"}, clock)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}

	var settling bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM engine_operations o JOIN tasks t ON t.id=o.task_id
 WHERE o.engine_id=? AND o.active=1 AND o.operation!='engine.start' AND t.state IN ('queued','dispatched','accepted','running'))`, base.engine).Scan(&settling); err != nil || settling {
		return nil, err
	}

	var maintenanceDue bool
	if err := tx.QueryRowContext(ctx, `SELECT NOT EXISTS(SELECT 1 FROM singbox_meter_collection WHERE engine_id=? AND next_check>?)`, base.engine, at(clock)).Scan(&maintenanceDue); err != nil {
		return nil, err
	}
	if maintenanceDue {
		ack, err := unsettledSingboxTails(ctx, tx, base.engine)
		if err != nil {
			return nil, err
		}
		if len(ack) != 0 {
			return s.queueSingboxMeterTask(ctx, tx, node, base, &v1.EngineSingboxUserBatch{Action: "settle", Settled: ack}, clock)
		}
	}
	var setting bool
	if err = tx.QueryRowContext(ctx, `SELECT singbox_metering FROM engines WHERE id=?`, base.engine).Scan(&setting); err != nil {
		return nil, err
	}
	if setting {
		target, err := s.readTarget(ctx, tx, base.engine)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		if err == nil && target.Revision == int64(base.revision) && target.Error == "" && target.Command.SingboxMetering {
			if err = s.refreshSingboxGrants(ctx, tx, base, target.Command.Services, clock); err != nil {
				return nil, err
			}
			batch, err := s.pendingSingboxGrants(ctx, tx, base, target.Command.Services, clock)
			if err != nil {
				return nil, err
			}
			if len(batch) != 0 {
				return s.queueSingboxUserJob(ctx, tx, node, base, &v1.EngineSingboxUserBatch{Action: "sync", Changes: batch}, clock)
			}
		}
	}

	if !maintenanceDue {
		return nil, nil
	}
	var retired bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM singbox_grant_meters WHERE engine_id=? AND retired=1 AND final=0)`, base.engine).Scan(&retired)
	if err != nil || !retired {
		return nil, err
	}
	return s.queueSingboxMeterTask(ctx, tx, node, base, &v1.EngineSingboxUserBatch{Action: "collect"}, clock)
}

func (s *Store) queueSingboxMeterTask(ctx context.Context, tx *sql.Tx, node string, base singboxDispatchBase, batch *v1.EngineSingboxUserBatch, clock time.Time) (*v1.TaskDispatch, error) {
	var err error
	if _, err = tx.ExecContext(ctx, `INSERT INTO singbox_meter_collection(engine_id,next_check) VALUES(?,?) ON CONFLICT(engine_id) DO UPDATE SET next_check=excluded.next_check`, base.engine, at(clock.Add(singboxBatchRetry))); err != nil {
		return nil, err
	}
	return s.queueSingboxUserJob(ctx, tx, node, base, batch, clock)
}

func (s *Store) queueSingboxUserJob(ctx context.Context, tx *sql.Tx, node string, base singboxDispatchBase, batch *v1.EngineSingboxUserBatch, clock time.Time) (*v1.TaskDispatch, error) {
	if batch.BatchID == "" {
		var nonce [16]byte
		if _, err := rand.Read(nonce[:]); err != nil {
			return nil, err
		}
		batch.BatchID = hex.EncodeToString(nonce[:])
	}
	cmd := &v1.EngineCommand{Name: "sing-box", Version: base.version, Revision: base.revision, RunIntent: base.runIntent, Services: []*v1.EngineService{}, SingboxUsers: batch}
	if err := cmd.Validate(v1.EngineSingboxUserOperation); err != nil {
		return nil, err
	}
	taskID := auth.Random()
	raw, err := json.Marshal(cmd)
	if err != nil {
		return nil, err
	}
	sealed, err := s.sealEngine("singbox-user-task:"+taskID, raw)
	if err != nil {
		return nil, err
	}
	deadline := at(clock.Add(5 * time.Minute))
	if _, err = tx.ExecContext(ctx, `INSERT INTO tasks(id,node_id,task_type,idempotency_key,revision,state,created_at,updated_at,deadline_at,max_attempts) VALUES(?,?,?,?,?,'queued',?,?,?,1)`, taskID, node, v1.EngineSingboxUserOperation, taskID, base.revision, at(clock), at(clock), deadline); err != nil {
		return nil, err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO singbox_user_jobs(task_id,engine_id,batch_id,action,base_revision,command_encrypted,reconciled) VALUES(?,?,?,?,?,?,?)`, taskID, base.engine, batch.BatchID, batch.Action, base.revision, sealed, batch.Action != "sync"); err != nil {
		return nil, err
	}
	dispatch := &v1.TaskDispatch{TaskID: taskID, ResourceID: base.engine, Engine: cmd, Operation: v1.EngineSingboxUserOperation}
	if err = dispatchSharedTask(ctx, tx, dispatch, deadline, clock); err != nil {
		return nil, err
	}
	return dispatch, nil
}

func (s *Store) refreshSingboxGrants(ctx context.Context, tx *sql.Tx, base singboxDispatchBase, services []*v1.EngineService, clock time.Time) error {
	rows, err := tx.QueryContext(ctx, `SELECT g.id,g.user_id,g.service_id,g.version,g.credential_version,g.observed_version,g.observed_revision,
 g.linked,g.desired_present,g.observed_present,g.last_error,coalesce(q.limit_bytes,0),(u.role='member' AND q.user_id IS NOT NULL),
 EXISTS(SELECT 1 FROM singbox_admission_blocks b JOIN singbox_admission a ON a.engine_id=b.engine_id WHERE b.grant_id=g.id
 AND b.requested=1 AND a.phase='retry' AND a.last_error='engine_admission_unprotected' AND a.unprotected_checks=2)
 FROM shared_user_grants g JOIN users u ON u.id=g.user_id
 LEFT JOIN user_quotas q ON q.user_id=g.user_id AND q.kind='subscription'
 WHERE g.engine_id=? AND g.restore_pending=0 AND (g.linked=1 OR g.observed_present=1 OR g.desired_present=1)
 AND (g.next_check<=? OR g.version!=g.observed_version OR g.desired_present!=g.observed_present OR g.observed_revision!=?)
 ORDER BY EXISTS(SELECT 1 FROM singbox_grant_meters m WHERE m.grant_id=g.id AND m.active=1) DESC,g.next_check,g.id LIMIT 256`, base.engine, at(clock), base.revision)
	if err != nil {
		return err
	}
	type dueGrant struct {
		id, user, service, lastError                string
		version, credential, observed, observedBase uint64
		linked, desired, present, member, emergency bool
		limit                                       int64
	}
	var due []dueGrant
	for rows.Next() {
		var g dueGrant
		if err = rows.Scan(&g.id, &g.user, &g.service, &g.version, &g.credential, &g.observed, &g.observedBase, &g.linked, &g.desired, &g.present, &g.lastError, &g.limit, &g.member, &g.emergency); err != nil {
			rows.Close()
			return err
		}
		due = append(due, g)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, g := range due {
		desired := g.linked && g.member && slices.ContainsFunc(services, func(svc *v1.EngineService) bool { return svc.ID == g.service && svc.SharedUsers && svc.Enabled })
		// A confirmed identity stays enrolled during a reversible hold. Unlink,
		// rotation and actual revocations still use the credential journal.
		live := base.liveQuota && !g.emergency && g.present && g.desired && g.version == g.observed
		if desired && !live {
			blocked, err := quotaBlockedTx(ctx, tx, g.user, "subscription", clock)
			if err != nil {
				return err
			}
			desired = !blocked
		}
		if !live && desired && g.limit > 0 && base.runIntent == "running" && g.present && g.observed == g.version && g.observedBase == base.revision {
			last, err := singboxGrantMeterSample(ctx, tx, g.id, g.credential, g.version, base.revision)
			if err != nil {
				return err
			}
			desired = last >= at(clock.Add(-quotaMeterMaxAge))
			if g.emergency {
				var day int
				if err := tx.QueryRowContext(ctx, `SELECT reset_day FROM user_quotas WHERE user_id=? AND kind='subscription'`, g.user).Scan(&day); err != nil {
					return err
				}
				desired = quotaMeterReason(true, last, day, clock) == ""
			}
		}
		if desired == g.desired {
			if g.lastError == "" && g.version == g.observed && g.observedBase == base.revision && g.present == g.desired {
				if _, err = tx.ExecContext(ctx, `UPDATE shared_user_grants SET next_check=? WHERE id=?`, at(clock.Add(30*time.Second)), g.id); err != nil {
					return err
				}
			}
			continue
		}
		if _, err = tx.ExecContext(ctx, `UPDATE shared_user_grants SET desired_present=?,version=version+1,last_error='',next_check=? WHERE id=?`, desired, at(clock.Add(30*time.Second)), g.id); err != nil {
			return err
		}
		if err = s.recordSharedIntent(ctx, tx, g.id, ""); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) pendingSingboxGrants(ctx context.Context, tx *sql.Tx, base singboxDispatchBase, services []*v1.EngineService, clock time.Time) ([]*v1.EngineSingboxGrantChange, error) {
	var active int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM singbox_grant_meters WHERE engine_id=? AND active=1`, base.engine).Scan(&active); err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT g.id,g.service_id,g.version,g.credential_version,g.credential_encrypted,g.desired_present,
 EXISTS(SELECT 1 FROM singbox_grant_meters m WHERE m.grant_id=g.id AND m.active=1),
 (g.linked=1 AND u.role='member' AND u.disabled=0 AND q.user_id IS NOT NULL),
 coalesce(q.limit_bytes,0),coalesce(q.used_bytes,0),coalesce(q.reset_day,1),coalesce(q.period_start,''),coalesce(q.expires_at,'')
 FROM shared_user_grants g JOIN users u ON u.id=g.user_id LEFT JOIN user_quotas q ON q.user_id=g.user_id AND q.kind='subscription'
 WHERE g.engine_id=? AND g.restore_pending=0
 AND (g.observed_version!=g.version OR g.observed_present!=g.desired_present OR (g.linked=1 AND g.observed_revision!=?))
 AND (g.last_error='' OR g.next_check<=?)
 AND (g.desired_present=0 OR NOT EXISTS(SELECT 1 FROM singbox_grant_meters m WHERE m.grant_id=g.id AND m.credential_version=g.credential_version AND m.retired=1 AND m.settled=0))
 AND (?=1 OR g.desired_present=0 OR EXISTS(SELECT 1 FROM singbox_grant_meters m WHERE m.grant_id=g.id AND m.active=1))
 ORDER BY g.desired_present,g.id LIMIT ?`, base.engine, base.revision, at(clock), active < v1.MaxSingboxActiveGrants, v1.MaxSingboxUserChanges)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var changes []*v1.EngineSingboxGrantChange
	// Bound the serialized list as well as its row count. Reserve space for
	// the fixed batch ID, action and object delimiters.
	size := 128
	for rows.Next() {
		change := &v1.EngineSingboxGrantChange{Action: "revoke"}
		var encrypted, period, expires string
		var desired, enrolled, allowed bool
		var limit, used int64
		var day int
		if err = rows.Scan(&change.GrantID, &change.ServiceID, &change.Version, &change.CredentialVersion, &encrypted, &desired, &enrolled, &allowed, &limit, &used, &day, &period, &expires); err != nil {
			return nil, err
		}
		if desired {
			if period < quotaPeriodStart(clock, day) {
				used = 0
			}
			if !allowed || quotaStatus(limit, used, expires, clock) != "active" {
				continue
			}
			if !enrolled && active >= v1.MaxSingboxActiveGrants {
				continue
			}
			i := slices.IndexFunc(services, func(svc *v1.EngineService) bool { return svc.ID == change.ServiceID && svc.SharedUsers && svc.Enabled })
			if i < 0 {
				continue
			}
			plain, err := s.openEngine("shared-grant:"+change.GrantID, encrypted)
			if err != nil {
				return nil, err
			}
			var secret singboxSharedCredential
			if err := json.Unmarshal(plain, &secret); err != nil {
				return nil, err
			}
			change.Action, change.Username, change.Password, change.Uuid = "ensure", secret.Username, secret.Password, secret.UUID
			if !v1.ValidSingboxSharedCredentials(services[i], change) {
				return nil, errors.New("invalid stored sing-box grant credential")
			}
		}
		raw, err := json.Marshal(change)
		if err != nil {
			return nil, err
		}
		size += len(raw) + 1
		if size > v1.MaxSingboxUserBatchBytes {
			break
		}
		changes = append(changes, change)
		if enrolled != desired {
			if desired {
				active++
			} else {
				active--
			}
		}
	}
	return changes, rows.Err()
}

func (s *Store) replySingboxUsers(ctx context.Context, tx *sql.Tx, node, kind string, reply v1.TaskReply, fresh bool) error {
	var engine, taskState, sealed, action, batchID, engineVersion string
	var attempt, base, currentBase uint64
	if _, err := tx.ExecContext(ctx, `UPDATE nodes SET state=state WHERE id=?`, node); err != nil {
		return err
	}
	err := tx.QueryRowContext(ctx, `SELECT e.id,e.observed_revision,t.state,t.attempt,j.base_revision,j.command_encrypted,j.action,j.batch_id,coalesce(e.version,'')
 FROM singbox_user_jobs j JOIN tasks t ON t.id=j.task_id JOIN engines e ON e.id=j.engine_id
 WHERE t.id=? AND t.node_id=? AND e.node_id=? AND e.name='sing-box' AND e.ownership='managed'`, reply.TaskID, node, node).Scan(&engine, &currentBase, &taskState, &attempt, &base, &sealed, &action, &batchID, &engineVersion)
	if errors.Is(err, sql.ErrNoRows) {
		return auth.ErrNotFound
	}
	if err != nil {
		return err
	}
	if engine != reply.ResourceID || attempt != reply.Attempt {
		return auth.ErrConflict
	}
	if taskState == "succeeded" || taskState == "failed" || taskState == "cancelled" {
		return tx.Commit()
	}
	if taskState != "dispatched" && taskState != "accepted" {
		return auth.ErrConflict
	}
	if !fresh {
		return s.expireLateReply(ctx, tx, node, reply.TaskID)
	}
	if kind == "task.ack" {
		if reply.Engine != nil || reply.ErrorCode != "" {
			return auth.ErrInvalid
		}
		return s.commitTaskAck(ctx, tx, node, reply.TaskID, taskState)
	}
	result := reply.Engine
	if result == nil || result.Name != "sing-box" || result.Revision != base || result.Configuration != nil || result.Recovery != nil || result.RecoveryRevision != nil ||
		result.RelayProbe != nil || result.UserPage != nil || result.UserState != nil || !v1.ValidEngineDiagnostic(result.Diagnostic) || reply.UpdateDiagnostic != nil {
		return auth.ErrInvalid
	}
	clock := time.Now()
	if reply.State == "failed" {
		if !v1.EngineErrorCode(reply.ErrorCode) || result.ErrorCode != reply.ErrorCode || result.SingboxUsers != nil {
			return auth.ErrInvalid
		}
	} else {
		r := result.SingboxUsers
		if result.Version != engineVersion || !v1.EngineVersionSupported("sing-box", result.Version) || result.ErrorCode != "" || reply.ErrorCode != "" || result.Diagnostic != nil ||
			!v1.ValidSingboxBatchResult(r) || r.BatchID != batchID ||
			(result.Status != "running" && result.Status != "stopped" && result.Status != "installed" && result.Status != "unknown" && result.Status != "degraded") {
			return auth.ErrInvalid
		}
		if currentBase != base {
			return auth.ErrConflict
		}
		if r.State == "applied" && result.Status != "running" && result.Status != "stopped" {
			return auth.ErrInvalid
		}
		if err := s.applySingboxUserResult(ctx, tx, engine, base, action, reply.TaskID, sealed, r, clock); err != nil {
			return err
		}
		if r.State == "applied" || r.State == "rolled_back" && (result.Status == "running" || result.Status == "stopped") {
			if _, err = tx.ExecContext(ctx, `UPDATE engines SET status=?,observed_at=? WHERE id=? AND observed_revision=?`, result.Status, at(clock), engine, base); err != nil {
				return err
			}
		}
	}
	if _, err = tx.ExecContext(ctx, `UPDATE tasks SET state=?,last_error=?,updated_at=? WHERE id=?`, reply.State, reply.ErrorCode, at(clock), reply.TaskID); err != nil {
		return err
	}
	return s.commitChanges(tx, realtime.Change{Kind: "tasks", NodeID: node, TaskID: reply.TaskID}, realtime.Change{Kind: "engines", NodeID: node, EngineID: engine})
}

func (s *Store) applySingboxUserResult(ctx context.Context, tx *sql.Tx, engine string, base uint64, action, taskID, sealed string, result *v1.EngineSingboxBatchResult, clock time.Time) error {
	switch action {
	case "collect":
		if result.State != "collected" {
			return auth.ErrInvalid
		}
		for _, sample := range result.Counters {
			if err := finalizeSingboxTail(ctx, tx, engine, sample, clock); err != nil {
				return err
			}
		}
		if len(result.Counters) != 0 {
			_, err := tx.ExecContext(ctx, `DELETE FROM singbox_meter_collection WHERE engine_id=?`, engine)
			return err
		}
		return nil
	case "settle":
		if result.State != "settled" {
			return auth.ErrInvalid
		}
		batch, err := s.openSingboxUserJob(taskID, sealed)
		if err != nil {
			return err
		}
		for _, sample := range batch.Settled {
			if err := confirmSingboxTail(ctx, tx, engine, sample); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM singbox_meter_collection WHERE engine_id=?`, engine)
		return err
	case "sync", "inspect":
		return s.applySingboxGrantResult(ctx, tx, engine, base, action, result, clock)
	}
	return auth.ErrInvalid
}

func (s *Store) openSingboxUserJob(taskID, sealed string) (*v1.EngineSingboxUserBatch, error) {
	raw, err := s.openEngine("singbox-user-task:"+taskID, sealed)
	if err != nil {
		return nil, err
	}
	var cmd v1.EngineCommand
	if err = json.Unmarshal(raw, &cmd); err != nil {
		return nil, err
	}
	if err = cmd.Validate(v1.EngineSingboxUserOperation); err != nil {
		return nil, err
	}
	return cmd.SingboxUsers, nil
}

func (s *Store) applySingboxGrantResult(ctx context.Context, tx *sql.Tx, engine string, base uint64, action string, result *v1.EngineSingboxBatchResult, clock time.Time) error {
	var taskID, sealed, previousError string
	var reconciled bool
	err := tx.QueryRowContext(ctx, `SELECT j.task_id,j.command_encrypted,j.reconciled,coalesce(t.last_error,'') FROM singbox_user_jobs j JOIN tasks t ON t.id=j.task_id
 WHERE j.engine_id=? AND j.batch_id=? AND j.base_revision=? AND j.action='sync'`, engine, result.BatchID, base).Scan(&taskID, &sealed, &reconciled, &previousError)
	if errors.Is(err, sql.ErrNoRows) {
		return auth.ErrConflict
	}
	if err != nil || reconciled {
		return err
	}
	if result.State == "pending" {
		_, err = tx.ExecContext(ctx, `UPDATE singbox_user_jobs SET next_check=? WHERE task_id=?`, at(clock.Add(singboxBatchRetry)), taskID)
		return err
	}
	if result.State == "absent" && action == "inspect" {
		if v1.EngineErrorCode(previousError) {
			batch, err := s.openSingboxUserJob(taskID, sealed)
			if err != nil {
				return err
			}
			for _, change := range batch.Changes {
				if err := delaySingboxGrantRetry(ctx, tx, engine, change, previousError, clock); err != nil {
					return err
				}
			}
		}
		_, err = tx.ExecContext(ctx, `UPDATE singbox_user_jobs SET reconciled=1 WHERE task_id=?`, taskID)
		return err
	}
	if result.State != "applied" && result.State != "rolled_back" {
		return auth.ErrInvalid
	}
	batch, err := s.openSingboxUserJob(taskID, sealed)
	if err != nil {
		return err
	}
	if result.State == "applied" && len(batch.Changes) != len(result.Grants) {
		return auth.ErrInvalid
	}
	proven := make(map[string]bool, len(result.Grants))
	for _, state := range result.Grants {
		i := slices.IndexFunc(batch.Changes, func(change *v1.EngineSingboxGrantChange) bool { return change.GrantID == state.GrantID })
		if i < 0 {
			return auth.ErrInvalid
		}
		change := batch.Changes[i]
		if state.ServiceID != change.ServiceID || state.Version != change.Version || state.CredentialVersion != change.CredentialVersion ||
			(result.State == "applied" && state.Present != (change.Action == "ensure")) || (result.State == "rolled_back" && state.Present) {
			return auth.ErrInvalid
		}
		if err := observeSingboxGrant(ctx, tx, engine, base, state, clock); err != nil {
			return err
		}
		proven[state.GrantID] = state.Present || change.Action == "revoke"
	}
	if result.State == "rolled_back" {
		for _, change := range batch.Changes {
			if !proven[change.GrantID] {
				if err := delaySingboxGrantRetry(ctx, tx, engine, change, "engine_start_failed", clock); err != nil {
					return err
				}
			}
		}
	}
	if _, err = tx.ExecContext(ctx, `UPDATE singbox_user_jobs SET reconciled=1 WHERE task_id=?`, taskID); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `DELETE FROM singbox_meter_collection WHERE engine_id=?`, engine)
	return err
}

func delaySingboxGrantRetry(ctx context.Context, tx *sql.Tx, engine string, change *v1.EngineSingboxGrantChange, code string, clock time.Time) error {
	_, err := tx.ExecContext(ctx, `UPDATE shared_user_grants SET last_error=?,next_check=? WHERE engine_id=? AND id=? AND version=?`, code, at(clock.Add(singboxBatchRetry)), engine, change.GrantID, change.Version)
	return err
}
