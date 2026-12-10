package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/proxy"
	"github.com/vioira/viorka/internal/realtime"
	v1 "github.com/vioira/viorka/protocol/v1"
)

// Do not redeliver a mutation after its lease expires. Inspect the node before
// authorizing another write. This also handles general task expiry and cancellation.
func expireCertificateClaims(ctx context.Context, tx *sql.Tx, node string) (bool, error) {
	if _, err := tx.ExecContext(ctx, `UPDATE tasks SET state='failed',last_error='cert_result_unknown',updated_at=? WHERE node_id=? AND task_type IN ('certificate.inspect','certificate.sync') AND state IN ('dispatched','accepted') AND (lease_until<=? OR deadline_at<=?)`, now(), node, now(), now()); err != nil {
		return false, err
	}
	rows, err := tx.QueryContext(ctx, `UPDATE certificate_deployments SET state=CASE WHEN state='restore_pending' THEN state WHEN attempts>=10 THEN 'failed' ELSE 'unknown' END,active_task_id='',staged_version=0,last_error_code='cert_result_unknown',next_retry_at=?,updated_at=? WHERE node_id=? AND active_task_id IN (SELECT id FROM tasks WHERE node_id=? AND state IN ('failed','cancelled')) RETURNING certificate_id`, at(time.Now().Add(time.Second)), now(), node, node)
	if err != nil {
		return false, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return false, err
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return false, err
	}
	for _, id := range ids {
		if err = recordCertificateDeploymentAlert(ctx, tx, id, node); err != nil {
			return false, err
		}
	}
	return len(ids) > 0, nil
}

// Process offline nodes as well, so a lost result cannot remain "syncing"
// until the next authenticated connection.
func expireCertificateTasks(ctx context.Context, tx *sql.Tx) (bool, error) {
	rows, err := tx.QueryContext(ctx, `SELECT DISTINCT d.node_id FROM certificate_deployments d JOIN tasks t ON t.id=d.active_task_id
 WHERE t.state IN ('failed','cancelled') OR (t.state IN ('dispatched','accepted') AND (t.lease_until<=? OR t.deadline_at<=?)) LIMIT 64`, now(), now())
	if err != nil {
		return false, err
	}
	var nodes []string
	for rows.Next() {
		var node string
		if err = rows.Scan(&node); err != nil {
			rows.Close()
			return false, err
		}
		nodes = append(nodes, node)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return false, err
	}
	if len(nodes) == 0 {
		return false, nil
	}
	for _, node := range nodes {
		if _, err = expireCertificateClaims(ctx, tx, node); err != nil {
			return false, err
		}
	}
	return true, nil
}

func (s *Store) ClaimCertificate(ctx context.Context, node string) (*v1.TaskDispatch, error) {
	var pending bool
	clock := now()
	err := s.reader().QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM certificate_deployments d
		LEFT JOIN tasks t ON t.id=d.active_task_id WHERE d.node_id=? AND (
		  d.queued_version>0 OR t.state IN ('queued','failed','cancelled') OR
		  (t.state IN ('accepted','dispatched') AND (t.lease_until<=? OR t.deadline_at<=?)) OR
		  (d.state='failed' AND d.last_error_code=?) OR
		  (d.active_task_id='' AND d.attempts<10 AND d.next_retry_at<=? AND
		   (d.state IN ('pending','unknown') OR (d.state='failed' AND d.next_retry_at!='')
		     OR (d.state='restore_pending' AND d.last_error_code!='cert_node_ahead')))))
		OR (EXISTS(SELECT 1 FROM certificate_deployments WHERE node_id=?) AND
		    EXISTS(SELECT 1 FROM tasks WHERE node_id=? AND task_type IN ('certificate.inspect','certificate.sync')
		      AND state IN ('accepted','dispatched') AND (lease_until<=? OR deadline_at<=?)))`,
		node, clock, clock, string(proxy.CertUnsupported), clock, node, node, clock, clock).Scan(&pending)
	if err != nil || !pending {
		return nil, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	expired, err := expireCertificateClaims(ctx, tx, node)
	if err != nil {
		return nil, err
	}
	commit := func() error {
		if expired {
			return s.commitChanges(tx, certChanged(""), realtime.Change{Kind: "tasks", NodeID: node})
		}
		return tx.Commit()
	}
	var ready bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM nodes WHERE id=? AND state='online' AND certificate_capable=1 AND engine_capable=1 AND os='linux') AND NOT EXISTS(SELECT 1 FROM tasks WHERE node_id=? AND state IN ('accepted','dispatched','running') AND (lease_until>? OR task_type='agent.update'))`, node, node, now()).Scan(&ready)
	if err != nil {
		return nil, err
	}
	if !ready {
		return nil, commit()
	}
	// Preserve the initial pinned engine.apply until it has finished. Once it has,
	// promote the newest requested version and inspect an uncertain node first.
	if _, err = tx.ExecContext(ctx, `UPDATE certificate_deployments AS d SET desired_version=queued_version,queued_version=0,
 state=CASE WHEN state='restore_pending' THEN state ELSE 'unknown' END,next_retry_at='',attempts=0,updated_at=?
 WHERE d.node_id=? AND queued_version>0 AND active_task_id='' AND NOT EXISTS(SELECT 1 FROM engine_operations o JOIN engines e ON e.id=o.engine_id JOIN tasks k ON k.id=o.task_id WHERE e.node_id=d.node_id AND o.active=1 AND k.state IN ('queued','dispatched','accepted','running') AND o.operation!='engine.inspect')`, now(), node); err != nil {
		return nil, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE certificate_deployments SET state='unknown',next_retry_at='',attempts=0 WHERE node_id=? AND state='failed' AND last_error_code=?`, node, string(proxy.CertUnsupported)); err != nil {
		return nil, err
	}
	var id, task, state string
	var version int64
	err = tx.QueryRowContext(ctx, `SELECT d.certificate_id,d.desired_version,d.state,d.active_task_id FROM certificate_deployments d JOIN certificate_node_grants g USING(certificate_id,node_id) LEFT JOIN tasks k ON k.id=d.active_task_id
 WHERE d.node_id=? AND (k.state='queued' OR (d.active_task_id='' AND d.attempts<10 AND d.next_retry_at<=? AND (d.state IN ('pending','unknown') OR (d.state='failed' AND d.next_retry_at!='') OR (d.state='restore_pending' AND d.last_error_code!='cert_node_ahead'))))
 AND (d.state IN ('unknown','restore_pending') OR NOT EXISTS(SELECT 1 FROM subscription_restore_engines r JOIN engines e ON e.id=r.engine_id WHERE e.node_id=d.node_id AND r.state!='matched'))
 AND EXISTS(SELECT 1 FROM engine_targets t JOIN engines e ON e.id=t.engine_id CROSS JOIN json_each(t.public_snapshot,'$.services') j WHERE e.node_id=d.node_id AND json_extract(j.value,'$.certificate_source')='panel' AND json_extract(j.value,'$.certificate_id')=d.certificate_id)
 ORDER BY CASE WHEN k.state='queued' THEN 0 ELSE 1 END,d.updated_at,d.certificate_id LIMIT 1`, node, now()).Scan(&id, &version, &state, &task)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, commit()
	}
	if err != nil {
		return nil, err
	}
	plan, waiting, err := certificatePlan(ctx, tx, node, id, version)
	if err != nil {
		return nil, err
	}
	op := v1.CertificateSyncOperation
	if state == "restore_pending" || state == "unknown" || state == "failed" {
		op = v1.CertificateInspectOperation
	}
	if task != "" {
		if err = tx.QueryRowContext(ctx, "SELECT task_type FROM tasks WHERE id=? AND node_id=? AND state='queued'", task, node).Scan(&op); err != nil {
			return nil, err
		}
		if state == "restore_pending" && op == v1.CertificateSyncOperation {
			if _, err = tx.ExecContext(ctx, "UPDATE tasks SET state='cancelled',updated_at=? WHERE id=?", now(), task); err != nil {
				return nil, err
			}
			op = v1.CertificateInspectOperation
			task, err = queueCertificateTask(ctx, tx, node, op, plan)
			if err != nil {
				return nil, err
			}
		}
		// The plan was never sent. Refresh it against current published revisions.
	} else {
		task, err = queueCertificateTask(ctx, tx, node, op, plan)
		if err != nil {
			return nil, err
		}
	}
	if waiting && op == v1.CertificateSyncOperation {
		// Stage before engine.apply. A later inspection will pick up every service.
		plan.Engines = []certificateEnginePlan{}
	}
	d := &v1.TaskDispatch{TaskID: task, Operation: op, ResourceKind: "certificate", ResourceID: id, IdempotencyKey: "cert-" + task}
	if op == v1.CertificateInspectOperation {
		d.CertificateInspect = &v1.CertificateInspectCommand{CertificateIds: []string{id}, ProbeHandshakes: true}
	} else {
		// Recheck validity after offline queuing. No expired/revoked key leaves the Panel.
		_, _, leaf, err := certificateVersionFor(ctx, tx, id, version)
		if errors.Is(err, proxy.CertExpired) || errors.Is(err, proxy.CertRevoked) {
			return nil, s.failCertificateClaim(ctx, tx, node, id, task, err.Error())
		}
		if err != nil {
			return nil, err
		}
		command := &v1.CertificateSyncCommand{CertificateID: id, Version: uint64(version), LeafSHA256: plan.Fingerprint, Engines: []*v1.CertificateEngineTarget{}}
		for _, e := range plan.Engines {
			target := &v1.CertificateEngineTarget{EngineID: e.ID, Name: e.Name, ExpectedRevision: e.Revision, RunIntent: e.Intent}
			for _, svc := range e.Services {
				if leaf.VerifyHostname(svc.SNI) != nil {
					return nil, s.failCertificateClaim(ctx, tx, node, id, task, string(proxy.CertSNI))
				}
				target.ServiceIds = append(target.ServiceIds, svc.ID)
			}
			command.Engines = append(command.Engines, target)
		}
		var sealed string
		if err = tx.QueryRowContext(ctx, `SELECT fullchain_pem,privkey_encrypted FROM certificate_versions WHERE certificate_id=? AND version=?`, id, version).Scan(&command.FullchainPem, &sealed); err != nil {
			return nil, err
		}
		raw, err := s.openCertificate(id, version, sealed)
		if err != nil {
			return nil, err
		}
		command.PrivkeyPem = string(raw)
		rows, err := tx.QueryContext(ctx, `SELECT version FROM certificate_versions WHERE certificate_id=? AND revoked_at!='' ORDER BY version`, id)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var v uint64
			if err = rows.Scan(&v); err != nil {
				rows.Close()
				return nil, err
			}
			command.RevokedVersions = append(command.RevokedVersions, v)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
		d.CertificateSync = command
	}
	encoded, err := json.Marshal(plan)
	if err != nil {
		return nil, err
	}
	var deadline string
	var attempt uint64
	err = tx.QueryRowContext(ctx, `UPDATE tasks SET state='dispatched',attempt=attempt+1,payload_json=?,lease_until=?,updated_at=? WHERE id=? AND node_id=? AND state='queued' AND deadline_at>? RETURNING deadline_at,attempt`, string(encoded), at(time.Now().Add(2*time.Minute)), now(), task, node, now()).Scan(&deadline, &attempt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, commit()
	}
	if err != nil {
		return nil, err
	}
	d.Attempt = &attempt
	d.DeadlineAt, err = time.Parse(time.RFC3339Nano, deadline)
	if err != nil {
		return nil, err
	}
	if err := d.ValidateCertificateDispatch(time.Now()); err != nil {
		return nil, s.failCertificateClaim(ctx, tx, node, id, task, "cert_invalid_payload")
	}
	_, err = tx.ExecContext(ctx, `UPDATE certificate_deployments SET state=CASE WHEN state='restore_pending' THEN state ELSE 'syncing' END,attempts=CASE WHEN attempts<10 THEN attempts+1 ELSE attempts END,updated_at=? WHERE node_id=? AND certificate_id=?`, now(), node, id)
	if err != nil {
		return nil, err
	}
	return d, s.commitChanges(tx, certChanged(id), realtime.Change{Kind: "tasks", NodeID: node, TaskID: task})
}
func (s *Store) failCertificateClaim(ctx context.Context, tx *sql.Tx, node, id, task, code string) error {
	if _, err := tx.ExecContext(ctx, `UPDATE tasks SET state='failed',last_error=?,updated_at=? WHERE id=?`, code, now(), task); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE certificate_deployments SET state='failed',active_task_id='',last_error_code=?,updated_at=? WHERE node_id=? AND certificate_id=?`, code, now(), node, id); err != nil {
		return err
	}
	if err := recordCertificateDeploymentAlert(ctx, tx, id, node); err != nil {
		return err
	}
	return s.commitChanges(tx, certChanged(id), realtime.Change{Kind: "tasks", NodeID: node, TaskID: task})
}

func (s *Store) replyCertificate(ctx context.Context, node, kind string, v v1.TaskReply) error {
	if v.Attempt == 0 || v.Engine != nil || v.Inspection != nil || v.TrafficCalibration != nil || v.TrafficBefore != nil || v.AgentUpdate != nil || v.UpdateDiagnostic != nil {
		return auth.ErrInvalid
	}
	if kind != "task.ack" && kind != "task.result" {
		return auth.ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var state, op, raw string
	var attempt uint64
	var fresh bool
	err = tx.QueryRowContext(ctx, `SELECT state,task_type,attempt,payload_json,deadline_at>? FROM tasks WHERE node_id=? AND id=?`, now(), node, v.TaskID).Scan(&state, &op, &attempt, &raw, &fresh)
	if err != nil {
		return err
	}
	var plan certificateTaskPlan
	if err = json.Unmarshal([]byte(raw), &plan); err != nil {
		return err
	}
	if v.ResourceID != plan.ID || v.Attempt != attempt {
		return auth.ErrConflict
	}
	if state == "succeeded" || state == "failed" || state == "rolled_back" || state == "cancelled" {
		return tx.Commit()
	}
	if !fresh || state != "accepted" && state != "dispatched" {
		return auth.ErrConflict
	}
	var active, prior string
	var desired int64
	var tries int
	if err = tx.QueryRowContext(ctx, `SELECT active_task_id,desired_version,state,attempts FROM certificate_deployments WHERE node_id=? AND certificate_id=?`, node, plan.ID).Scan(&active, &desired, &prior, &tries); err != nil {
		return certNotFound(err)
	}
	if active != v.TaskID || desired != plan.Version {
		return auth.ErrConflict
	}
	if kind == "task.ack" {
		if v.State != "accepted" || v.CertificateSyncResult != nil || v.CertificateInspectResult != nil || v.ErrorCode != "" {
			return auth.ErrInvalid
		}
		if _, err = tx.ExecContext(ctx, "UPDATE tasks SET state='accepted',updated_at=? WHERE id=?", now(), v.TaskID); err != nil {
			return err
		}
		return tx.Commit()
	}
	if v.State == "rolled_back" && (op != v1.CertificateSyncOperation || v.CertificateSyncResult == nil || !v.CertificateSyncResult.RolledBack) {
		return auth.ErrInvalid
	}
	if v.State != "succeeded" && v.State != "failed" && v.State != "rolled_back" || v.State == "succeeded" && v.ErrorCode != "" || v.State != "succeeded" && !v1.CertificateErrorCode(v.ErrorCode) {
		return auth.ErrInvalid
	}
	if op == v1.CertificateSyncOperation && v.CertificateInspectResult != nil || op == v1.CertificateInspectOperation && v.CertificateSyncResult != nil {
		return auth.ErrInvalid
	}
	status, err := certificateOutcome(v, op, plan, prior)
	if err != nil {
		return err
	}
	current, _, err := certificatePlan(ctx, tx, node, plan.ID, plan.Version)
	if err != nil {
		return err
	}
	if len(plan.Engines) > 0 && digestJSON(current) != digestJSON(plan) {
		// The result can finish its own task but cannot attest a different publication.
		status = certificateObservation{state: "unknown"}
		if prior == "restore_pending" {
			status.state = prior
		}
	}
	// A recovery/adoption may race a previously dispatched mutation. Its
	// response cannot clear a restore fence established after dispatch.
	if prior == "restore_pending" && op == v1.CertificateSyncOperation {
		status = certificateObservation{state: "restore_pending"}
	}
	if status.observed > 0 && status.state == "failed" {
		// A reported rollback can attest only a known, still-usable version whose
		// fingerprint agrees with all of the reported rollback handshakes.
		_, fp, _, err := certificateVersionFor(ctx, tx, plan.ID, status.observed)
		if err != nil || fp != status.fingerprint {
			return auth.ErrInvalid
		}
	}
	if status.state == "active" || status.state == "stopped_ready" {
		// A sync sent before revocation can still attest the installed leaf;
		// preserve its evidence without adopting it as a usable engine target.
		var revoked bool
		if err = tx.QueryRowContext(ctx, `SELECT revoked_at!='' FROM certificate_versions WHERE certificate_id=? AND version=?`, plan.ID, plan.Version).Scan(&revoked); err != nil {
			return err
		}
		if revoked {
			status.state, status.code = "failed", string(proxy.CertRevoked)
		} else if err = s.adoptCertificateVersion(ctx, tx, node, plan); err != nil {
			return err
		}
	}
	if status.engines == nil {
		status.engines = []*v1.CertificateSyncEngineResult{}
	}
	evidence, err := json.Marshal(status.engines)
	if err != nil {
		return err
	}
	retry := ""
	if status.state == "pending" || status.state == "unknown" || status.state == "restore_pending" && status.code != "cert_node_ahead" || status.needsInspection {
		retry = at(time.Now().Add(time.Duration(1<<min(tries, 6)) * time.Second))
	}
	if tries >= 10 && (status.state == "unknown" || status.state == "pending") {
		status.state, status.code, retry = "failed", "cert_result_unknown", ""
	}
	if status.state == "syncing" || status.state == "active" || status.state == "stopped_ready" {
		tries = 0
	}
	_, err = tx.ExecContext(ctx, `UPDATE certificate_deployments SET active_task_id='',state=?,staged_version=CASE WHEN ?=1 THEN ? ELSE staged_version END,observed_version=?,observed_leaf_sha256=?,service_results_json=?,last_error_code=?,last_error_message=?,next_retry_at=?,attempts=?,updated_at=? WHERE certificate_id=? AND node_id=?`, status.state, status.knowsStaging, status.staged, status.observed, status.fingerprint, string(evidence), status.code, certificateErrorMessage(status.code), retry, tries, now(), plan.ID, node)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE tasks SET state=?,last_error=?,updated_at=? WHERE id=?", v.State, v.ErrorCode, now(), v.TaskID); err != nil {
		return err
	}
	if err = recordCertificateDeploymentAlert(ctx, tx, plan.ID, node); err != nil {
		return err
	}
	if err = audit(ctx, tx, "", op+"."+status.state, "certificate", plan.ID); err != nil {
		return err
	}
	return s.commitChanges(tx, certChanged(plan.ID), realtime.Change{Kind: "tasks", NodeID: node, TaskID: v.TaskID})
}

func (s *Store) adoptCertificateVersion(ctx context.Context, tx *sql.Tx, node string, p certificateTaskPlan) error {
	for _, ref := range p.Engines {
		t, err := s.readTarget(ctx, tx, ref.ID)
		if err != nil {
			return err
		}
		if t.Node != node || uint64(t.Revision) != ref.Revision {
			return auth.ErrConflict
		}
		for _, svc := range t.Command.Services {
			if svc.CertificateSource == "panel" && svc.CertificateID == p.ID {
				version := uint64(p.Version)
				svc.CertificateVersion = &version
				svc.CertificateSHA256 = p.Fingerprint
			}
		}
		t.preserveCertificates = true
		if err = s.writeTarget(ctx, tx, t, false); err != nil {
			return err
		}
	}
	return nil
}
