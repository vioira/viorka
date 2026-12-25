package storage

import (
	"context"
	"crypto/x509"
	"database/sql"
	"encoding/json"
	"slices"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/proxy"
	"github.com/vioira/viorka/internal/realtime"
	v1 "github.com/vioira/viorka/protocol/v1"
)

// Task payloads contain only public expectations. PEM material is opened at dispatch.
type certificateTaskPlan struct {
	AwaitingApply bool                    `json:"awaiting_apply,omitempty"`
	ID            string                  `json:"certificate_id"`
	Version       int64                   `json:"version"`
	Fingerprint   string                  `json:"leaf_sha256"`
	Engines       []certificateEnginePlan `json:"engines"`
}
type certificateEnginePlan struct {
	ID       string                   `json:"engine_id"`
	Name     string                   `json:"name"`
	Revision uint64                   `json:"revision"`
	Intent   string                   `json:"run_intent"`
	Services []certificateServicePlan `json:"services"`
}
type certificateServicePlan struct {
	ID      string `json:"id"`
	SNI     string `json:"sni"`
	Enabled bool   `json:"enabled"`
}

func certificateVersionFor(ctx context.Context, tx *sql.Tx, id string, version int64) (int64, string, *x509.Certificate, error) {
	var fingerprint, sans, before, after, revoked string
	err := tx.QueryRowContext(ctx, `SELECT v.version,v.leaf_sha256,v.san_json,v.not_before,v.not_after,v.revoked_at FROM certificates c JOIN certificate_versions v ON v.certificate_id=c.id AND v.version=CASE WHEN ?=0 THEN c.latest_version ELSE ? END WHERE c.id=?`, version, version, id).Scan(&version, &fingerprint, &sans, &before, &after, &revoked)
	if err != nil {
		return 0, "", nil, certNotFound(err)
	}
	start, err := time.Parse(time.RFC3339Nano, before)
	if err != nil {
		return 0, "", nil, err
	}
	end, err := time.Parse(time.RFC3339Nano, after)
	if err != nil {
		return 0, "", nil, err
	}
	t := time.Now()
	if revoked != "" {
		return 0, "", nil, proxy.CertRevoked
	}
	if t.Before(start) || !t.Before(end) {
		return 0, "", nil, proxy.CertExpired
	}
	var leaf x509.Certificate
	if err = json.Unmarshal([]byte(sans), &leaf.DNSNames); err != nil {
		return 0, "", nil, err
	}
	return version, fingerprint, &leaf, nil
}

func validateTargetCertificate(ctx context.Context, tx *sql.Tx, node string, svc *v1.EngineService) error {
	if svc.CertificateVersion == nil {
		return proxy.ErrInvalid
	}
	var allowed bool
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM certificate_node_grants WHERE certificate_id=? AND node_id=?)", svc.CertificateID, node).Scan(&allowed); err != nil {
		return err
	}
	if !allowed {
		return proxy.CertNotGranted
	}
	_, fingerprint, leaf, err := certificateVersionFor(ctx, tx, svc.CertificateID, int64(*svc.CertificateVersion))
	if err != nil {
		return err
	}
	if fingerprint != svc.CertificateSHA256 || leaf.VerifyHostname(svc.ServerName) != nil {
		return proxy.CertSNIMismatch
	}
	return nil
}

func bindPanelCertificate(ctx context.Context, tx *sql.Tx, e proxy.Engine, svc proxy.Service, wire *v1.EngineService) error {
	if !e.CertificateCapable {
		return proxy.CertUnsupported
	}
	version, fingerprint, err := availableCertificate(ctx, tx, e.NodeID, svc.CertificateID, svc.ServerName)
	if err != nil {
		return err
	}
	pinPanelCertificate(wire, svc.CertificateID, version, fingerprint)
	return reservePanelCertificate(ctx, tx, e.NodeID, wire)
}

func pinPanelCertificate(wire *v1.EngineService, id string, version int64, fingerprint string) {
	pinned := uint64(version)
	wire.CertificateID, wire.CertificateSource = id, "panel"
	wire.CertificateVersion, wire.CertificateSHA256 = &pinned, fingerprint
}

func reservePanelCertificate(ctx context.Context, tx *sql.Tx, node string, wire *v1.EngineService) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO certificate_deployments(certificate_id,node_id,desired_version,state,updated_at) VALUES(?,?,?,'pending',?) ON CONFLICT(certificate_id,node_id) DO NOTHING`, wire.CertificateID, node, *wire.CertificateVersion, now())
	return err
}

// A certificate rotation can change the certificate reference of a confirmed
// publication. A draft or an in-flight apply is never a rotation template.
func certificatePlan(ctx context.Context, tx *sql.Tx, node, id string, version int64) (certificateTaskPlan, bool, error) {
	p := certificateTaskPlan{ID: id, Version: version, Engines: []certificateEnginePlan{}}
	if err := tx.QueryRowContext(ctx, `SELECT leaf_sha256 FROM certificate_versions WHERE certificate_id=? AND version=?`, id, version).Scan(&p.Fingerprint); err != nil {
		return p, false, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT e.id,e.name,e.run_intent,t.revision,e.observed_revision,t.public_snapshot,
 EXISTS(SELECT 1 FROM engine_operations o JOIN tasks k ON k.id=o.task_id WHERE o.engine_id=e.id AND o.active=1 AND o.operation!='engine.inspect' AND k.state IN ('queued','dispatched','accepted','running'))
 FROM engine_targets t JOIN engines e ON e.id=t.engine_id WHERE e.node_id=? AND t.requires_certificate=1 AND e.ownership='managed' ORDER BY e.name`, node)
	if err != nil {
		return p, false, err
	}
	defer rows.Close()
	waiting := false
	for rows.Next() {
		var engine certificateEnginePlan
		var raw string
		var observed uint64
		var busy bool
		if err = rows.Scan(&engine.ID, &engine.Name, &engine.Intent, &engine.Revision, &observed, &raw, &busy); err != nil {
			return p, false, err
		}
		var d proxy.Draft
		if err = json.Unmarshal([]byte(raw), &d); err != nil {
			return p, false, err
		}
		for _, svc := range d.Services {
			if svc.CertificateID == id && svc.CertificateSource == "panel" && !svc.PendingDelete {
				engine.Services = append(engine.Services, certificateServicePlan{svc.ID, svc.ServerName, svc.Enabled})
			}
		}
		if len(engine.Services) == 0 {
			continue
		}
		if observed != engine.Revision || busy {
			waiting = true
			continue
		}
		p.Engines = append(p.Engines, engine)
	}
	p.AwaitingApply = waiting
	return p, waiting, rows.Err()
}

func queueCertificateTask(ctx context.Context, tx *sql.Tx, node, operation string, p certificateTaskPlan) (string, error) {
	raw, err := json.Marshal(p)
	if err != nil {
		return "", err
	}
	task := auth.Random()
	_, err = tx.ExecContext(ctx, `INSERT INTO tasks(id,node_id,task_type,idempotency_key,revision,state,payload_json,created_at,updated_at,deadline_at,max_attempts) VALUES(?,?,?,?,?,'queued',?,?,?,?,1)`, task, node, operation, "cert-"+task, p.Version, string(raw), now(), now(), at(time.Now().Add(3*time.Minute)))
	if err != nil {
		return "", err
	}
	_, err = tx.ExecContext(ctx, `UPDATE certificate_deployments SET active_task_id=?,updated_at=? WHERE certificate_id=? AND node_id=?`, task, now(), p.ID, node)
	return task, err
}

func (s *Store) deployCertificateVersion(ctx context.Context, tx *sql.Tx, id string, version int64, nodeIDs []string) (proxy.DeployCertificateResponse, []realtime.Change, error) {
	var changes []realtime.Change
	out := proxy.DeployCertificateResponse{CertificateID: id}
	version, _, leaf, err := certificateVersionFor(ctx, tx, id, version)
	if err != nil {
		return out, nil, err
	}
	if err = checkPresetCertificateDomains(ctx, tx, id, leaf.DNSNames); err != nil {
		return out, nil, err
	}
	out.TargetVersion = version
	if err = validateCertNodes(ctx, tx, nodeIDs); err != nil {
		return out, nil, err
	}
	refs, err := certificateServices(ctx, tx, id, "", true)
	if err != nil {
		return out, nil, err
	}
	selected := map[string]bool{}
	for _, r := range refs {
		if len(nodeIDs) > 0 && !slices.Contains(nodeIDs, r.NodeID) {
			continue
		}
		if leaf.VerifyHostname(r.ServerName) != nil {
			return out, nil, proxy.CertSNI
		}
		selected[r.NodeID] = true
	}
	if len(nodeIDs) > 0 && len(selected) != len(nodeIDs) {
		return out, nil, proxy.CertMissing
	}
	if len(nodeIDs) == 0 {
		drafts, err := certificateDrafts(ctx, tx, id)
		if err != nil {
			return out, nil, err
		}
		for _, d := range drafts {
			if leaf.VerifyHostname(d.SNI) != nil {
				return out, nil, proxy.CertSNI
			}
		}
		_, err = tx.ExecContext(ctx, `UPDATE certificates SET target_version=?,updated_at=? WHERE id=?`, version, now(), id)
		if err != nil {
			return out, nil, err
		}
	}
	for node := range selected {
		var online, capable, granted bool
		if err = tx.QueryRowContext(ctx, `SELECT state='online',certificate_capable,EXISTS(SELECT 1 FROM certificate_node_grants WHERE node_id=? AND certificate_id=?) FROM nodes WHERE id=?`, node, id, node).Scan(&online, &capable, &granted); err != nil {
			return out, nil, err
		}
		if !granted {
			if len(nodeIDs) > 0 {
				return out, nil, proxy.CertNotGranted
			}
			// An authenticated recovery can reveal a binding for a node the restored
			// database never authorized. Record it without granting or sending a key.
			if _, err = tx.ExecContext(ctx, `INSERT INTO certificate_deployments(certificate_id,node_id,desired_version,state,last_error_code,last_error_message,updated_at) VALUES(?,?,?,'restore_pending',?,?,?) ON CONFLICT(certificate_id,node_id) DO UPDATE SET desired_version=excluded.desired_version,state='restore_pending',staged_version=0,updated_at=excluded.updated_at`, id, node, version, string(proxy.CertNotGranted), proxy.CertNotGranted.Message(), now()); err != nil {
				return out, nil, err
			}
			if online {
				out.PendingNodes++
			} else {
				out.PendingOfflineNodes++
			}
			continue
		}

		_, err = tx.ExecContext(ctx, `INSERT INTO certificate_deployments(certificate_id,node_id,desired_version,state,updated_at) VALUES(?,?,?,'restore_pending',?) ON CONFLICT(certificate_id,node_id) DO NOTHING`, id, node, version, now())
		if err != nil {
			return out, nil, err
		}
		var state, task, code string
		var desired, observed int64
		if err = tx.QueryRowContext(ctx, `SELECT state,active_task_id,desired_version,observed_version,last_error_code FROM certificate_deployments WHERE node_id=? AND certificate_id=?`, node, id).Scan(&state, &task, &desired, &observed, &code); err != nil {
			return out, nil, err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE certificate_deployments SET queued_version=0 WHERE certificate_id=? AND node_id=?`, id, node); err != nil {
			return out, nil, err
		}
		plan, waiting, err := certificatePlan(ctx, tx, node, id, version)
		if err != nil {
			return out, nil, err
		}
		if (task != "" || waiting) && desired != version {
			// Complete or reconcile the older immutable operation before promoting the
			// newest request. Other nodes can commit and deploy independently.
			if _, err = tx.ExecContext(ctx, `UPDATE certificate_deployments SET queued_version=?,updated_at=? WHERE certificate_id=? AND node_id=?`, version, now(), id, node); err != nil {
				return out, nil, err
			}
			if !online {
				out.PendingOfflineNodes++
			} else {
				out.PendingNodes++
			}
			continue
		}
		if desired == version && (state == "active" || state == "stopped_ready") && observed == version || task != "" {
			out.SkippedUnchangedNodes++
			continue
		}
		if online && !capable {
			out.PendingNodes++
			if _, err = tx.ExecContext(ctx, `UPDATE certificate_deployments SET desired_version=?,state=CASE WHEN state='restore_pending' THEN state ELSE 'failed' END,last_error_code=?,last_error_message=?,updated_at=? WHERE certificate_id=? AND node_id=?`, version, string(proxy.CertUnsupported), proxy.CertUnsupported.Message(), now(), id, node); err != nil {
				return out, nil, err
			}
			if err = recordCertificateDeploymentAlert(ctx, tx, id, node); err != nil {
				return out, nil, err
			}
			continue
		}
		op := v1.CertificateSyncOperation
		if state == "unknown" || state == "restore_pending" || code == "cert_result_unknown" || code == "cert_rollback_failed" {
			op = v1.CertificateInspectOperation
		} else {
			state = "pending"
		}
		if _, err = tx.ExecContext(ctx, `UPDATE certificate_deployments SET desired_version=?,state=?,next_retry_at='',attempts=0,updated_at=? WHERE certificate_id=? AND node_id=?`, version, state, now(), id, node); err != nil {
			return out, nil, err
		}
		if !online {
			out.PendingOfflineNodes++
			continue
		}
		taskID, err := queueCertificateTask(ctx, tx, node, op, plan)
		if err != nil {
			return out, nil, err
		}
		changes = append(changes, realtime.Change{Kind: "tasks", NodeID: node, TaskID: taskID})
		out.DispatchedNodes++
	}
	return out, changes, nil
}

func (s *Store) ReconcileCertificateNode(ctx context.Context, actor, id, node string, request proxy.CertificateReconcile) (proxy.ReconcileCertificateNodeResponse, error) {
	var out proxy.ReconcileCertificateNodeResponse
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if _, err = certificateRole(ctx, tx, actor, true); err != nil {
		return out, err
	}
	var version int64
	var state, code string
	var capable, online bool
	err = tx.QueryRowContext(ctx, `SELECT d.desired_version,d.active_task_id,d.state,n.certificate_capable,n.state='online',d.last_error_code FROM certificate_deployments d JOIN nodes n ON n.id=d.node_id JOIN certificate_node_grants g ON g.certificate_id=d.certificate_id AND g.node_id=d.node_id WHERE d.node_id=? AND d.certificate_id=?`, node, id).Scan(&version, &out.TaskID, &state, &capable, &online, &code)
	if err != nil {
		return out, certNotFound(err)
	}
	if out.TaskID != "" {
		err = tx.QueryRowContext(ctx, "SELECT task_type FROM tasks WHERE id=?", out.TaskID).Scan(&out.Operation)
		return out, err
	}
	if !online {
		return out, proxy.ErrUnavailable
	}
	if !capable {
		return out, proxy.CertUnsupported
	}
	p, _, err := certificatePlan(ctx, tx, node, id, version)
	if err != nil {
		return out, err
	}
	// A known failure can be explicitly retried. Unknown and restored states always inspect first.
	out.Operation = v1.CertificateInspectOperation
	if request.ForceRetry && state == "failed" && code != "cert_result_unknown" && code != "cert_rollback_failed" {
		out.Operation = v1.CertificateSyncOperation
	}
	out.TaskID, err = queueCertificateTask(ctx, tx, node, out.Operation, p)
	if err != nil {
		return out, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE certificate_deployments SET attempts=0,next_retry_at='' WHERE certificate_id=? AND node_id=?`, id, node); err != nil {
		return out, err
	}
	if err = audit(ctx, tx, actor, "certificate.reconcile", "certificate", id); err != nil {
		return out, err
	}
	return out, s.commitChanges(tx, certChanged(id), realtime.Change{Kind: "tasks", NodeID: node, TaskID: out.TaskID})
}
