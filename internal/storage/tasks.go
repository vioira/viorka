package storage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/vioira/viorka/internal/agentupdate"
	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/realtime"
	"github.com/vioira/viorka/internal/scheduler"
	v1 "github.com/vioira/viorka/protocol/v1"
	"strings"
	"time"
)

func (s *Store) CreateTask(ctx context.Context, actor, node, key string) (scheduler.Task, error) {
	return s.createTypedTask(ctx, actor, node, key, "node.inspect", nil)
}
func (s *Store) CreateTrafficCalibration(ctx context.Context, actor, node, key string, c v1.TrafficCalibration) (scheduler.Task, error) {
	if c.Validate() != nil {
		return scheduler.Task{}, auth.ErrInvalid
	}
	c.PeriodStart = c.PeriodStart.UTC()
	return s.createTypedTask(ctx, actor, node, key, "traffic.calibrate", &c)
}
func (s *Store) createTypedTask(ctx context.Context, actor, node, key, operation string, calibration *v1.TrafficCalibration) (scheduler.Task, error) {
	if key == "" || len(key) > 128 {
		return scheduler.Task{}, auth.ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return scheduler.Task{}, err
	}
	defer tx.Rollback()
	var state string
	if err = tx.QueryRowContext(ctx, `SELECT state FROM nodes WHERE id=?`, node).Scan(&state); errors.Is(err, sql.ErrNoRows) {
		return scheduler.Task{}, auth.ErrNotFound
	} else if err != nil {
		return scheduler.Task{}, err
	}
	if state == "disabled" {
		return scheduler.Task{}, auth.ErrConflict
	}
	payload, err := json.Marshal(calibration)
	if err != nil {
		return scheduler.Task{}, err
	}
	id := auth.Random()
	r, err := tx.ExecContext(ctx, `INSERT INTO tasks(id,node_id,task_type,idempotency_key,state,created_at,updated_at,deadline_at,payload_json) VALUES(?,?,?,?,'queued',?,?,?,?) ON CONFLICT(node_id,idempotency_key) DO NOTHING`, id, node, operation, key, now(), now(), at(time.Now().Add(5*time.Minute)), string(payload))
	if err != nil {
		return scheduler.Task{}, err
	}
	n, err := r.RowsAffected()
	if err != nil {
		return scheduler.Task{}, err
	}
	if n == 1 {
		action, kind, resource := "task.create", "node", node
		if calibration != nil {
			action, kind, resource = "traffic.calibrate", "task", id
		}
		if err = audit(ctx, tx, actor, action, kind, resource); err != nil {
			return scheduler.Task{}, err
		}
	} else {
		if err = tx.QueryRowContext(ctx, `SELECT id FROM tasks WHERE node_id=? AND idempotency_key=? AND task_type=? AND payload_json=?`, node, key, operation, string(payload)).Scan(&id); errors.Is(err, sql.ErrNoRows) {
			return scheduler.Task{}, auth.ErrConflict
		} else if err != nil {
			return scheduler.Task{}, err
		}
	}
	if err = tx.Commit(); err != nil {
		return scheduler.Task{}, err
	}
	if n == 1 {
		s.events.Publish(realtime.Change{Kind: "tasks", NodeID: node, TaskID: id})
	}
	return s.Task(ctx, id)
}
func (s *Store) Task(ctx context.Context, id string) (scheduler.Task, error) {
	// Read the task and its attempt history from the same snapshot. Page
	// queries intentionally omit this detail and never perform per-row reads.
	tx, err := s.reader().BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return scheduler.Task{}, err
	}
	defer tx.Rollback()
	t, err := scanTask(tx.QueryRowContext(ctx, `SELECT `+taskColumns+` FROM tasks t JOIN nodes n ON n.id=t.node_id WHERE t.id=?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		err = auth.ErrNotFound
	}
	if err != nil || t.Attempt == 0 {
		return t, err
	}
	// Only use the immutable task binding, never a resource ID from a reply.
	// The engine action endpoint checks the caller's role and node grant.
	if t.State == "failed" && strings.HasPrefix(t.Operation, "engine.") &&
		(t.ErrorCode == "engine_result_unknown" || (t.Result == nil && (t.ErrorCode == "deadline_exceeded" || t.ErrorCode == "deadline_or_attempts_exhausted"))) {
		err = tx.QueryRowContext(ctx, `SELECT o.engine_id FROM engine_operations o JOIN engines e ON e.id=o.engine_id
			WHERE o.task_id=? AND o.operation=? AND e.node_id=? AND e.ownership='managed'
			AND NOT EXISTS (SELECT 1 FROM relay_probe_tasks p WHERE p.task_id=o.task_id)`, t.ID, t.Operation, t.NodeID).Scan(&t.InspectEngineID)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return scheduler.Task{}, err
		}
	}
	rows, err := tx.QueryContext(ctx, `SELECT attempt,state,recorded_at FROM task_attempt_events WHERE task_id=?
		ORDER BY attempt, CASE state WHEN 'dispatched' THEN 1 WHEN 'accepted' THEN 2 ELSE 3 END`, id)
	if err != nil {
		return scheduler.Task{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var event scheduler.TaskAttemptEvent
		if err := rows.Scan(&event.Attempt, &event.State, &event.RecordedAt); err != nil {
			return scheduler.Task{}, err
		}
		t.AttemptEvents = append(t.AttemptEvents, event)
	}
	return t, rows.Err()
}

// NextAgentTaskDeadline returns the earliest future transition that needs a
// claim without another commit. Compare to the start of the preceding pass so
// a lease expiring while that pass runs is still checked on the next tick.
func (s *Store) NextAgentTaskDeadline(ctx context.Context, node string, after time.Time) (time.Time, error) {
	var due sql.NullString
	cutoff := at(after)
	err := s.reader().QueryRowContext(ctx, `SELECT min(due) FROM (
 SELECT min(lease_until) AS due FROM tasks WHERE node_id=? AND state IN ('dispatched','accepted','running') AND lease_until>?
 UNION ALL SELECT min(deadline_at) FROM tasks WHERE node_id=? AND state IN ('queued','dispatched','accepted','running') AND deadline_at>?
 UNION ALL SELECT min(next_retry_at) FROM certificate_deployments WHERE node_id=? AND active_task_id='' AND attempts<10 AND next_retry_at>?
 UNION ALL SELECT min(g.next_check) FROM shared_user_grants g JOIN engines e ON e.id=g.engine_id JOIN nodes n ON n.id=e.node_id
 WHERE e.node_id=? AND ((e.name='xray' AND n.shared_users_capable=1) OR (e.name='sing-box' AND n.singbox_users_capable=1 AND e.singbox_metering=1))
 AND g.restore_pending=0 AND g.next_check>? AND
 (g.linked=1 OR g.observed_present=1 OR g.observed_version!=g.version)
 UNION ALL SELECT min(j.next_check) FROM singbox_user_jobs j JOIN engines e ON e.id=j.engine_id JOIN nodes n ON n.id=e.node_id
 WHERE e.node_id=? AND n.singbox_users_capable=1 AND j.action='sync' AND j.reconciled=0 AND j.next_check>?
 UNION ALL SELECT min(a.next_check) FROM singbox_admission a JOIN engines e ON e.id=a.engine_id
 WHERE e.node_id=? AND a.next_check>?
 UNION ALL SELECT min(p.next_check) FROM singbox_meter_collection p JOIN engines e ON e.id=p.engine_id JOIN nodes n ON n.id=e.node_id
 WHERE e.node_id=? AND n.singbox_users_capable=1 AND p.next_check>?
 AND EXISTS(SELECT 1 FROM singbox_grant_meters m WHERE m.engine_id=e.id AND m.retired=1 AND m.settled=0)
 ) AS wakeups`, node, cutoff, node, cutoff, node, cutoff, node, cutoff, node, cutoff, node, cutoff, node, cutoff).Scan(&due)
	if err != nil || !due.Valid {
		return time.Time{}, err
	}
	return time.Parse(time.RFC3339Nano, due.String)
}

// Claim retries read-only inspection and journaled, idempotent traffic calibration.
// A lease and attempt fence late replies; each node has one active operation.
func (s *Store) Claim(ctx context.Context, node string) (*v1.TaskDispatch, error) {
	return s.ClaimSupported(ctx, node, false)
}
func (s *Store) ClaimSupported(ctx context.Context, node string, traffic bool) (*v1.TaskDispatch, error) {
	return s.ClaimNodeOperations(ctx, node, true, traffic, false, false)
}

const exhaustedNodeTask = `node_id=? AND state IN ('queued','dispatched','accepted','running') AND ` + deferredRelayRemoval + ` AND task_type!='agent.update' AND (deadline_at<=? OR (attempt>=max_attempts AND lease_until<=?))`

const claimableNodeTask = `SELECT t.id FROM tasks t JOIN nodes n ON n.id=t.node_id WHERE t.node_id=? AND n.state='online' AND ((?=1 AND t.task_type='node.inspect') OR (?=1 AND n.agent_update_capable=1 AND t.task_type='agent.update' AND t.created_at>=coalesce(n.enrollment_used_at,'') AND ((?=1 AND n.agent_update_delivery=1) OR json_extract(t.payload_json,'$.delivery.proxy') IS NULL)) OR (?=1 AND t.task_type='traffic.calibrate') OR (t.task_type='engine.recover' AND n.agent_management_connected=1 AND n.engine_capable=1 AND n.engine_recovery_capable=1)) AND t.state IN ('queued','dispatched','accepted','running') AND (t.lease_until IS NULL OR t.lease_until<=?) AND (t.task_type='agent.update' AND t.attempt>0 OR (t.attempt<t.max_attempts AND t.deadline_at>?)) AND NOT EXISTS(SELECT 1 FROM tasks u WHERE u.node_id=t.node_id AND u.task_type='agent.update' AND u.state IN ('dispatched','accepted','running') AND u.id!=t.id)
 AND (t.task_type!='agent.update' OR (t.attempt>0 AND t.deadline_at<=?)
 OR (t.idempotency_key NOT LIKE 'rollout-%' AND coalesce(json_extract(t.payload_json,'$.source'),'')!='rollout')
 OR EXISTS(SELECT 1 FROM agent_rollout_members m JOIN agent_rollout r ON r.id=m.plan_id JOIN users u ON u.id=r.actor
 LEFT JOIN agent_release_assets a ON a.arch=m.arch
 WHERE m.task_id=t.id AND ` + rolloutTaskMatch + ` AND m.arch=n.arch AND m.enrolled_at=coalesce(n.enrollment_used_at,'')
 AND t.deadline_at<=r.ends_at AND r.starts_at<=? AND r.state='running' AND u.role='admin' AND u.disabled=0 AND n.agent_management_connected=1
 AND (t.attempt>0 OR (` + rolloutQueuedMatch + `))))`

func (s *Store) ClaimNodeOperations(ctx context.Context, node string, inspect, traffic, updates, delivery bool) (*v1.TaskDispatch, error) {
	clock := now()
	var pending bool
	// Expiry also settles engine operations which this session cannot dispatch.
	if err := s.reader().QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM tasks WHERE `+exhaustedNodeTask+`)
		OR (NOT EXISTS(SELECT 1 FROM tasks WHERE node_id=? AND state IN ('dispatched','accepted','running') AND lease_until>?)
		AND EXISTS(`+claimableNodeTask+`))`, node, clock, clock, node, clock, node, inspect, updates, delivery, traffic, clock, clock, clock, clock, at(time.Now().Add(-agentReleaseMaxAge))).Scan(&pending); err != nil || !pending {
		return nil, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `UPDATE nodes SET state=state WHERE id=?`, node); err != nil {
		return nil, err
	}
	result, err := tx.ExecContext(ctx, `UPDATE tasks SET state='failed',last_error=CASE WHEN state='queued' AND attempt=0 AND last_error IN ('engine_profile_mismatch','engine_unavailable') THEN last_error ELSE 'deadline_or_attempts_exhausted' END,updated_at=? WHERE `+exhaustedNodeTask, now(), node, now(), now())
	if err != nil {
		return nil, err
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return nil, err
	}
	expired := changed > 0
	if expired {
		if err := settleFailedEngineTasks(ctx, tx, node); err != nil {
			return nil, err
		}
	}
	claimedID := ""
	rolloutPaused := false
	commit := func() error {
		if err := tx.Commit(); err != nil {
			return err
		}
		if rolloutPaused {
			s.events.Publish(realtime.Change{Kind: rolloutChange})
		}
		if expired {
			s.events.Publish(realtime.Change{Kind: "engines", NodeID: node})
		}
		if changed > 0 {
			s.events.Publish(realtime.Change{Kind: "tasks", NodeID: node, TaskID: claimedID})
		}
		return nil
	}
	var active int
	var queuedRollout bool
	if err = tx.QueryRowContext(ctx, `SELECT count(*), EXISTS(
		SELECT 1 FROM agent_rollout_members m JOIN agent_rollout r ON r.id=m.plan_id JOIN tasks t ON t.id=m.task_id
		WHERE ?=1 AND m.node_id=? AND r.state='running' AND t.state='queued' AND t.attempt=0)
		FROM tasks WHERE node_id=? AND state IN ('dispatched','accepted','running') AND lease_until>?`,
		updates, node, node, now()).Scan(&active, &queuedRollout); err != nil {
		return nil, err
	}
	if active > 0 {
		return nil, commit()
	}
	if queuedRollout {
		// A canary may have lost telemetry since enqueue or a manual resume.
		// Recheck before the task trigger records its first attempt.
		p, err := readRollout(ctx, tx)
		if err != nil {
			return nil, err
		}
		if p == nil {
			return nil, errors.New("queued Agent rollout has no plan")
		}
		for _, m := range p.nodes {
			if m.State != "recovered" {
				continue
			}
			if reason := m.recoveryProblem(s.rolloutObserver, time.Now(), p.heartbeatTimeout); reason != "" {
				if err := pauseRollout(ctx, tx, p.ID, reason); err != nil {
					return nil, err
				}
				rolloutPaused = true
				return nil, commit()
			}
		}
	}
	var d v1.TaskDispatch
	var attempt uint64
	var deadline, payload string
	err = tx.QueryRowContext(ctx, `UPDATE tasks SET
 state=CASE WHEN task_type='agent.update' AND state='accepted' THEN state ELSE 'dispatched' END,
 attempt=CASE WHEN task_type='agent.update' AND attempt>0 THEN attempt ELSE attempt+1 END,lease_until=?,
 updated_at=CASE WHEN task_type='agent.update' AND attempt>0 THEN updated_at ELSE ? END WHERE id=(`+claimableNodeTask+` ORDER BY t.created_at,t.id LIMIT 1) RETURNING id,task_type,idempotency_key,attempt,deadline_at,coalesce(payload_json,'null')`, at(time.Now().Add(30*time.Second)), now(), node, inspect, updates, delivery, traffic, now(), now(), now(), now(), at(time.Now().Add(-agentReleaseMaxAge))).Scan(&d.TaskID, &d.Operation, &d.IdempotencyKey, &attempt, &deadline, &payload)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, commit()
	}
	if err != nil {
		return nil, err
	}
	if d.Operation == v1.AgentUpdateOperation {
		var r agentupdate.TaskInfo
		if err = json.Unmarshal([]byte(payload), &r); err != nil {
			return nil, err
		}
		d.AgentUpdate = &r.Target
		d.UpdateDelivery = r.Delivery
	}
	if d.Operation == "traffic.calibrate" {
		if err = json.Unmarshal([]byte(payload), &d.TrafficCalibration); err != nil {
			return nil, err
		}
	}
	d.Attempt = &attempt
	d.DeadlineAt, err = time.Parse(time.RFC3339Nano, deadline)
	if err != nil {
		return nil, err
	}
	d.ResourceKind = "node"
	d.ResourceID = node
	if d.Operation == v1.EngineRecoverOperation {
		var request managedRecoveryTask
		if err = json.Unmarshal([]byte(payload), &request); err != nil {
			return nil, err
		}
		d.ResourceKind = "engine"
		d.Engine = &v1.EngineCommand{Name: request.Name, Version: v1.EngineMinimumVersion(request.Name), RunIntent: "running", Services: []*v1.EngineService{}}
		raw, err := json.Marshal(d.Engine)
		if err != nil {
			return nil, err
		}
		hash := sha256.Sum256(raw)
		d.ConfigSHA256 = hex.EncodeToString(hash[:])
	}
	if changed == 0 {
		claimedID = d.TaskID
	}
	changed++
	return &d, commit()
}
func (s *Store) Reply(ctx context.Context, node, kind string, v v1.TaskReply) error {
	if (kind != "task.ack" && kind != "task.result") || v.TaskID == "" || len(v.TaskID) > 128 || v.Attempt == 0 {
		return auth.ErrInvalid
	}
	if v.CertificateSyncResult != nil || v.CertificateInspectResult != nil || strings.HasPrefix(v.ResourceID, "cert_") {
		var certificateTask bool
		if err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM tasks WHERE id=? AND node_id=? AND task_type IN ('certificate.sync','certificate.inspect'))`, v.TaskID, node).Scan(&certificateTask); err != nil {
			return err
		}
		if certificateTask {
			return s.replyCertificate(ctx, node, kind, v)
		}
	}
	if v.CertificateSyncResult != nil || v.CertificateInspectResult != nil {
		return auth.ErrInvalid
	}
	if v.UpdateDiagnostic != nil && (v.AgentUpdate == nil || v.ResourceID != node) {
		return auth.ErrInvalid
	}
	if v.ResourceID != node {
		return s.ReplyEngine(ctx, node, kind, v)
	}
	if kind == "task.ack" && v.State != "accepted" {
		return auth.ErrInvalid
	}
	if kind == "task.result" && (v.State != "succeeded" && v.State != "failed") {
		return auth.ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Serialize preview replies across repeated deliveries and enforce the deadline.
	if _, err = tx.ExecContext(ctx, `UPDATE tasks SET state=state WHERE id=? AND node_id=? AND task_type=?`, v.TaskID, node, v1.EngineRecoverOperation); err != nil {
		return err
	}
	var state, operation, payload string
	var fresh, sameEnrollment bool
	var attempt uint64
	err = tx.QueryRowContext(ctx, `SELECT state,attempt,task_type,coalesce(payload_json,'null'),coalesce(deadline_at,'')>?,
		task_type!='agent.update' OR created_at>=coalesce((SELECT enrollment_used_at FROM nodes WHERE id=tasks.node_id),'')
		FROM tasks WHERE id=? AND node_id=? AND task_type IN ('node.inspect','traffic.calibrate','engine.recover','agent.update')`, now(), v.TaskID, node).Scan(&state, &attempt, &operation, &payload, &fresh, &sameEnrollment)
	if errors.Is(err, sql.ErrNoRows) {
		return auth.ErrNotFound
	}
	if err != nil {
		return err
	}
	if v.AgentUpdate != nil && operation != v1.AgentUpdateOperation {
		return auth.ErrInvalid
	}
	if operation == v1.EngineRecoverOperation {
		if !fresh {
			return auth.ErrConflict
		}
		return s.replyManagedRecovery(ctx, tx, node, kind, state, payload, attempt, v)
	}
	if operation == v1.AgentUpdateOperation {
		if !sameEnrollment {
			return auth.ErrConflict
		}
		return s.replyAgentUpdate(ctx, tx, node, kind, state, attempt, payload, v)
	}
	if v.Engine != nil {
		return auth.ErrInvalid
	}
	if attempt != v.Attempt {
		return auth.ErrConflict
	}
	terminal := state == "succeeded" || state == "failed" || state == "cancelled"
	if terminal && kind == "task.ack" {
		// Ignore a late ACK, even if it echoes the original inspection.
		// It cannot replace the result or advance the timeline.
		return tx.Commit()
	}
	if v.State != "failed" && v.ErrorCode != "" ||
		(v.State != "succeeded" || operation != "node.inspect") && v.Inspection != nil ||
		(v.State != "succeeded" || operation != "traffic.calibrate") && (v.TrafficBefore != nil || v.TrafficCalibration != nil) {
		return auth.ErrInvalid
	}
	if v.State == "succeeded" {
		if operation == "node.inspect" {
			if v.Inspection == nil || len(v.Inspection.Hostname) > 255 || len(v.Inspection.OS) > 64 || len(v.Inspection.Arch) > 64 {
				return auth.ErrInvalid
			}
		} else {
			var expected v1.TrafficCalibration
			if json.Unmarshal([]byte(payload), &expected) != nil || expected.Validate() != nil ||
				v.TrafficCalibration == nil || v.TrafficBefore == nil || v.TrafficBefore.Validate() != nil ||
				!v.TrafficCalibration.PeriodStart.Equal(expected.PeriodStart) || !v.TrafficBefore.PeriodStart.Equal(expected.PeriodStart) ||
				v.TrafficCalibration.RXBytes != expected.RXBytes || v.TrafficCalibration.TXBytes != expected.TXBytes {
				return auth.ErrInvalid
			}
			// The same instant can be encoded with a different offset after
			// a restart. Canonicalize only after validating the full receipt.
			before := *v.TrafficBefore
			before.PeriodStart = expected.PeriodStart
			v.TrafficBefore, v.TrafficCalibration = &before, &expected
		}
	}
	if v.State == "failed" && v.ErrorCode != "deadline_exceeded" {
		if operation == "node.inspect" && v.ErrorCode != "inspection_failed" || operation == "traffic.calibrate" && !calibrationErrorCode(v.ErrorCode) {
			return auth.ErrInvalid
		}
	}
	if !terminal && state != "dispatched" && state != "accepted" {
		return auth.ErrConflict
	}
	if !terminal && !fresh {
		if err := s.expireLateReply(ctx, tx, node, v.TaskID); err != nil {
			return err
		}
		if kind == "task.result" {
			return auth.ErrConflict // Same as replay after the expiry worker.
		}
		return nil
	}
	if kind == "task.ack" {
		return s.commitTaskAck(ctx, tx, node, v.TaskID, state)
	}
	result, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if terminal {
		var saved sql.NullString
		if err := tx.QueryRowContext(ctx, `SELECT result_json FROM tasks WHERE id=?`, v.TaskID).Scan(&saved); err != nil {
			return err
		}
		if !saved.Valid || saved.String != string(result) {
			return auth.ErrConflict
		}
		return tx.Commit()
	}
	if _, err = tx.ExecContext(ctx, `UPDATE tasks SET state=?,result_json=?,updated_at=? WHERE id=?`, v.State, string(result), now(), v.TaskID); err != nil {
		return err
	}
	return s.commitChanges(tx, realtime.Change{Kind: "tasks", NodeID: node, TaskID: v.TaskID})
}

// Call after checking the task's node, resource, attempt and ACK payload.
// Repeated receipts do not change the task or invalidate its subscribers.
func (s *Store) commitTaskAck(ctx context.Context, tx *sql.Tx, node, task, state string, changes ...realtime.Change) error {
	if state == "accepted" {
		return tx.Commit()
	}
	if _, err := tx.ExecContext(ctx, `UPDATE tasks SET state='accepted',updated_at=? WHERE id=?`, now(), task); err != nil {
		return err
	}
	return s.commitChanges(tx, append(changes, realtime.Change{Kind: "tasks", NodeID: node, TaskID: task})...)
}

const deferredRelayRemoval = `NOT EXISTS(SELECT 1 FROM relay_publications p JOIN engine_operations o ON o.task_id=p.task_id WHERE p.task_id=tasks.id AND p.operation='withdraw' AND o.active=0 AND tasks.state='queued')`

// Tasks returns this node's tasks newest first, using an exclusive task ID cursor.
func (s *Store) Tasks(ctx context.Context, node string, limit int, after string) ([]scheduler.Task, error) {
	var created string
	if after != "" {
		err := s.reader().QueryRowContext(ctx, `SELECT created_at FROM tasks WHERE id=? AND node_id=?`, after, node).Scan(&created)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, auth.ErrInvalid
		}
		if err != nil {
			return nil, err
		}
	}
	query := `SELECT ` + taskColumns + ` FROM tasks t JOIN nodes n ON n.id=t.node_id WHERE t.node_id=? AND ` + visibleTask
	args := []any{node}
	if after != "" {
		query += " AND (t.created_at,t.id)<(?,?)"
		args = append(args, created, after)
	}
	rows, err := s.reader().QueryContext(ctx, query+" ORDER BY t.created_at DESC,t.id DESC LIMIT ?", append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []scheduler.Task{}
	for rows.Next() {
		task, err := scanTask(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, task)
	}
	return items, rows.Err()
}

// Keep this predicate identical to tasks_visible_created_id. An Agent can
// successfully report an unreachable port. Missing results stay visible.
const visibleTask = `CASE
  WHEN t.relay_probe_source NOT IN ('auto','legacy_auto') THEN 1
  WHEN t.state IN ('queued','dispatched','accepted','running') THEN 0
  WHEN t.state='succeeded' AND json_extract(t.result_json,'$.engine.relay_probe.listen')='passed'
    AND json_extract(t.result_json,'$.engine.relay_probe.dial')='passed' THEN 0
  ELSE 1 END=1`

const relayProbeColumns = `t.relay_probe_source,
 CASE WHEN t.relay_probe_source<>'' AND t.state='succeeded' THEN coalesce(json_extract(t.result_json,'$.engine.relay_probe.listen'),'') ELSE '' END,
 CASE WHEN t.relay_probe_source<>'' AND t.state='succeeded' THEN coalesce(json_extract(t.result_json,'$.engine.relay_probe.dial'),'') ELSE '' END`

// Only the typed Agent release target is selected from payload_json. Other payloads and arbitrary last_error text
// are never exposed. The error code is restricted to known scheduler/protocol codes.
const taskColumns = `t.id,t.node_id,t.task_type,t.idempotency_key,t.state,t.attempt,coalesce(t.deadline_at,''),t.result_json,n.name,t.max_attempts,t.created_at,t.updated_at,coalesce(t.last_error,''),CASE WHEN t.task_type='agent.update' THEN t.payload_json END,` + relayProbeColumns

func scanTask(row interface{ Scan(...any) error }) (scheduler.Task, error) {
	var task scheduler.Task
	var result, updatePayload sql.NullString
	var lastError string
	var probe scheduler.TaskRelayProbe
	err := row.Scan(&task.ID, &task.NodeID, &task.Operation, &task.IdempotencyKey, &task.State, &task.Attempt, &task.DeadlineAt, &result, &task.NodeName, &task.MaxAttempts, &task.CreatedAt, &task.UpdatedAt, &lastError, &updatePayload, &probe.Source, &probe.Listen, &probe.Dial)
	if err != nil {
		return task, err
	}
	if probe.Source != "" {
		task.RelayProbe = &probe
	}
	if task.State == "queued" && (lastError == "waiting_certificate_staging" || lastError == "engine_profile_mismatch" || lastError == "engine_unavailable") {
		task.BlockedReason = lastError
	}
	if updatePayload.Valid {
		var info agentupdate.TaskInfo
		if err = json.Unmarshal([]byte(updatePayload.String), &info); err != nil {
			return task, err
		}
		task.AgentUpdate = &info
	}
	if result.Valid {
		task.Result = json.RawMessage(result.String)
	}
	if task.State == "failed" || task.State == "rolled_back" {
		if result.Valid {
			var reply v1.TaskReply
			if err := json.Unmarshal(task.Result, &reply); err != nil {
				return task, err
			}
			lastError = reply.ErrorCode
		}
		if v1.EngineErrorCode(lastError) || v1.CertificateErrorCode(lastError) || task.Operation == "traffic.calibrate" && calibrationErrorCode(lastError) {
			task.ErrorCode = lastError
		}
		switch lastError {
		case "engine_profile_mismatch", "engine_unavailable", "update_result_unknown", "update_failed", "update_rolled_back", "update_rollback_failed", "inspection_failed", "deadline_exceeded", "deadline_or_attempts_exhausted":
			task.ErrorCode = lastError
		}
	}
	return task, nil
}

func calibrationErrorCode(code string) bool {
	switch code {
	case "traffic_unavailable", "traffic_period_changed", // Legacy ambiguous rejections.
		"traffic_ledger_unavailable", "traffic_cycle_changed", "traffic_calibration_limit":
		return true
	}
	return false
}

func escapeLikeTerm(raw string) string {
	return "%" + strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(strings.ToLower(raw)) + "%"
}

func (s *Store) TaskPage(ctx context.Context, limit, offset int, state string) (scheduler.Page, error) {
	return s.TaskPageFiltered(ctx, limit, offset, state, scheduler.TaskFilter{})
}

func (s *Store) TaskPageFiltered(ctx context.Context, limit, offset int, state string, f scheduler.TaskFilter) (scheduler.Page, error) {
	clean, err := scheduler.ValidateTaskFilter(f)
	if err != nil {
		return scheduler.Page{}, err
	}
	query := ` FROM tasks t JOIN nodes n ON n.id=t.node_id WHERE 1=1`
	var args []any
	if state != "all" {
		query += " AND t.state=?"
		args = append(args, state)
	}
	if clean.NodeID != "" {
		query += " AND t.node_id=?"
		args = append(args, clean.NodeID)
	}
	switch clean.Operation {
	case "relay.probe":
		// Explicitly requesting probes includes the full diagnostic history.
		query += " AND t.relay_probe_source<>''"
	case "engine.inspect":
		query += " AND t.task_type='engine.inspect' AND t.relay_probe_source=''"
	case "":
		query += " AND " + visibleTask
	default:
		query += " AND t.task_type=?"
		args = append(args, clean.Operation)
	}
	if clean.Query != "" {
		query += ` AND lower(t.id||' '||t.node_id||' '||n.name||' '||
			CASE WHEN t.relay_probe_source<>'' THEN 'relay.probe 中转线路探测' ELSE t.task_type END) LIKE ? ESCAPE '!'`
		args = append(args, escapeLikeTerm(clean.Query))
	}
	if clean.Since != "" {
		query += " AND t.created_at>=?"
		args = append(args, clean.Since)
	}
	if clean.Until != "" {
		query += " AND t.created_at<=?"
		args = append(args, clean.Until)
	}
	var countSQL, pageSQL string
	page := scheduler.Page{Items: []scheduler.Task{}}
	countFields := []any{&page.Total}
	var oldest string
	if state == "all" && clean == (scheduler.TaskFilter{}) {
		// The unscoped list has no node predicate and every task references a
		// node (ON DELETE CASCADE). Skip joins while counting and paging IDs.
		countSQL = "SELECT count(*) FROM tasks t WHERE " + visibleTask
		join := " CROSS JOIN " // Keep the tasks_created_id page outermost on SQLite.
		if s.postgres {
			join = " JOIN "
		}
		pageSQL = "SELECT " + taskColumns + `
			FROM (SELECT id FROM tasks t WHERE ` + visibleTask + ` ORDER BY created_at DESC,id DESC LIMIT ? OFFSET ?) p` +
			join + "tasks t ON t.id=p.id" + join + "nodes n ON n.id=t.node_id ORDER BY t.created_at DESC,t.id DESC"
	} else {
		countSQL = "SELECT count(*)"
		if clean.Since != "" {
			// An off-page task expiring still changes the matching total.
			countSQL += ",coalesce(min(t.created_at),'')"
			countFields = append(countFields, &oldest)
		}
		countSQL += query
		pageSQL = "SELECT " + taskColumns + query + " ORDER BY t.created_at DESC,t.id DESC LIMIT ? OFFSET ?"
	}
	tx, err := s.reader().BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return scheduler.Page{}, err
	}
	defer tx.Rollback()
	if err := tx.QueryRowContext(ctx, countSQL, args...).Scan(countFields...); err != nil {
		return scheduler.Page{}, err
	}
	if oldest != "" {
		if page.OldestCreatedAt, err = time.Parse(time.RFC3339Nano, oldest); err != nil {
			return scheduler.Page{}, err
		}
	}
	rows, err := tx.QueryContext(ctx, pageSQL, append(args, limit, offset)...)
	if err != nil {
		return scheduler.Page{}, err
	}
	defer rows.Close()
	for rows.Next() {
		task, err := scanTask(rows)
		if err != nil {
			return scheduler.Page{}, err
		}
		page.Items = append(page.Items, task)
	}
	if err := rows.Err(); err != nil {
		return scheduler.Page{}, err
	}
	return page, nil
}
func (s *Store) TaskSummary(ctx context.Context) (scheduler.Summary, error) {
	result, expires, err := s.taskSummaryWindow(ctx)
	result.NextChange = expires
	return result, err
}

func (s *Store) taskSummaryWindow(ctx context.Context) (scheduler.Summary, time.Time, error) {
	var first string
	until := time.Now().UTC()
	result := scheduler.Summary{Since: at(until.Add(-24 * time.Hour)), Until: at(until)}
	err := s.reader().QueryRowContext(ctx, `SELECT coalesce(min(created_at),''),count(*),
 count(*) FILTER (WHERE state='succeeded'),
 count(*) FILTER (WHERE state='failed'),(SELECT count(*) FROM tasks WHERE state IN ('queued','dispatched','accepted','running')) FROM tasks WHERE created_at>=? AND created_at<=?`, result.Since, result.Until).Scan(&first, &result.Total, &result.Succeeded, &result.Failed, &result.Active)
	if err != nil {
		return scheduler.Summary{}, time.Time{}, err
	}
	if completed := result.Succeeded + result.Failed; completed > 0 {
		rate := float64(result.Succeeded) * 100 / float64(completed)
		result.SuccessRate = &rate
	}
	var expires time.Time
	if first != "" {
		created, err := time.Parse(time.RFC3339Nano, first)
		if err != nil {
			return scheduler.Summary{}, time.Time{}, err
		}
		expires = created.Add(24*time.Hour + time.Nanosecond)
	}
	return result, expires, nil
}
