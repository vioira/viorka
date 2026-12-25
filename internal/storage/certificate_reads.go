package storage

import (
	"context"
	"crypto/x509"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/proxy"
	v1 "github.com/vioira/viorka/protocol/v1"
)

func certificateRole(ctx context.Context, q engineQuery, actor string, write bool) (string, error) {
	var role string
	err := q.QueryRowContext(ctx, "SELECT role FROM users WHERE id=? AND disabled=0", actor).Scan(&role)
	if errors.Is(err, sql.ErrNoRows) || err == nil && write && role != "admin" {
		return "", proxy.ErrForbidden
	}
	return role, err
}

const certificateSelect = `SELECT c.id,c.name,c.source,coalesce(c.source_dir_key,''),c.latest_version,c.target_version,
 c.last_scan_error,c.last_scanned_at,c.updated_at,v.san_json,v.issuer,v.not_before,v.not_after,v.leaf_sha256,v.revoked_at,
 (SELECT count(*) FROM certificate_node_grants g WHERE g.certificate_id=c.id AND (?=1 OR EXISTS(SELECT 1 FROM engine_node_grants a WHERE a.node_id=g.node_id AND a.user_id=?)))
 FROM certificates c JOIN certificate_versions v ON v.certificate_id=c.id AND v.version=c.latest_version`

func readCertRow(row interface{ Scan(...any) error }) (proxy.CertificateSummary, error) {
	var c proxy.CertificateSummary
	var domains, revoked string
	err := row.Scan(&c.ID, &c.Name, &c.Source, &c.SourceDirKey, &c.LatestVersion, &c.TargetVersion, &c.LastScanError, &c.LastScannedAt, &c.UpdatedAt, &domains, &c.Issuer, &c.NotBefore, &c.NotAfter, &c.LatestFingerprint, &revoked, &c.GrantedNodeCount)
	if errors.Is(err, sql.ErrNoRows) {
		return c, proxy.CertMissing
	}
	if err != nil {
		return c, err
	}
	if err = json.Unmarshal([]byte(domains), &c.Domains); err != nil {
		return c, err
	}
	expiry, err := time.Parse(time.RFC3339Nano, c.NotAfter)
	if err != nil {
		return c, err
	}
	remaining := time.Until(expiry)
	c.DaysRemaining = int64(math.Floor(remaining.Hours() / 24))
	c.ExpiringSoon = remaining <= 14*24*time.Hour
	c.LatestRevoked = revoked != ""
	return c, nil
}

// Read published service references separately from unpublished drafts.
func certificateServices(ctx context.Context, tx *sql.Tx, id, actor string, admin bool) ([]proxy.CertificateServiceDeployment, error) {
	rows, err := tx.QueryContext(ctx, `SELECT n.id,n.name,n.state,n.certificate_capable,e.id,e.name,e.status,e.run_intent,
 coalesce(d.version,0)>CAST(coalesce(json_extract(t.public_snapshot,'$.version'),'0') AS BIGINT),
 j.value,coalesce(p.observed_version,0),coalesce(nullif(p.queued_version,0),p.desired_version,c.target_version),coalesce(p.observed_leaf_sha256,''),
 t.revision,coalesce(p.service_results_json,'[]'),coalesce(p.state,'pending'),coalesce(p.last_error_code,''),coalesce(p.last_error_message,''),coalesce(p.active_task_id,''),coalesce(p.updated_at,'')
 FROM engine_targets t JOIN engines e ON e.id=t.engine_id JOIN nodes n ON n.id=e.node_id
 CROSS JOIN json_each(t.public_snapshot,'$.services') j JOIN certificates c ON c.id=?
 LEFT JOIN certificate_deployments p ON p.node_id=n.id AND p.certificate_id=c.id
 LEFT JOIN engine_drafts d ON d.engine_id=e.id WHERE t.requires_certificate=1 AND json_extract(j.value,'$.certificate_source')='panel'
 AND json_extract(j.value,'$.certificate_id')=c.id AND (?=1 OR EXISTS(SELECT 1 FROM engine_node_grants a WHERE a.node_id=n.id AND a.user_id=?))
 ORDER BY n.id,e.id,json_extract(j.value,'$.id')`, id, admin, actor)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []proxy.CertificateServiceDeployment{}
	for rows.Next() {
		var d proxy.CertificateServiceDeployment
		var raw, results string
		var revision uint64
		if err = rows.Scan(&d.NodeID, &d.NodeName, &d.NodeState, &d.CertificateCapable, &d.EngineID, &d.EngineName, &d.EngineStatus, &d.EngineRunIntent, &d.HasUnpublishedDraft, &raw, &d.CurrentVersion, &d.PendingVersion, &d.ObservedFingerprint, &revision, &results, &d.State, &d.ErrorCode, &d.ErrorMessage, &d.ActiveTaskID, &d.UpdatedAt); err != nil {
			return nil, err
		}
		var service proxy.Service
		if err = json.Unmarshal([]byte(raw), &service); err != nil {
			return nil, err
		}
		d.ServiceID, d.ServiceName, d.Protocol, d.ListenPort, d.ServerName = service.ID, service.Name, service.Protocol, int64(service.ListenPort), service.ServerName
		if err := applyCertificateServiceEvidence(&d, revision, results, service.Enabled); err != nil {
			return nil, err
		}
		if (d.State == "active" || d.State == "stopped_ready") && d.PendingVersion == d.CurrentVersion {
			d.PendingVersion = 0
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// Node-level staging alone cannot attest a running service's handshake.
func applyCertificateServiceEvidence(d *proxy.CertificateServiceDeployment, revision uint64, raw string, enabled bool) error {
	var results []v1.CertificateSyncEngineResult
	if err := json.Unmarshal([]byte(raw), &results); err != nil {
		return err
	}
	observed := d.ObservedFingerprint
	d.ObservedFingerprint = ""
	for _, e := range results {
		if e.EngineID != d.EngineID || e.Name != d.EngineName || e.Revision != revision || (!e.Applied || e.RolledBack) && !(d.State == "failed" && e.RolledBack) {
			continue
		}
		for _, svc := range e.Services {
			if svc == nil || svc.ServiceID != d.ServiceID || svc.Sni != d.ServerName {
				continue
			}
			if svc.HandshakeVerified && svc.ObservedLeafSHA256 != "" && svc.ObservedLeafSHA256 == observed {
				d.ObservedFingerprint = observed
				return nil
			}
			if (d.State == "active" || d.State == "stopped_ready") && (e.Status == "stopped" || !enabled) {
				d.State = "stopped_ready"
				return nil
			}
		}
	}
	d.CurrentVersion = 0
	if d.State == "active" || d.State == "stopped_ready" {
		d.State = "unknown"
	}
	return nil
}

func certificateProgress(refs []proxy.CertificateServiceDeployment) proxy.CertificateDeploymentProgress {
	p := proxy.CertificateDeploymentProgress{TotalServices: int64(len(refs))}
	// A node is active only if every referenced service has reached its target.
	type progress int
	const (
		active progress = iota
		pending
		unknown
		failed
	)
	nodes := map[string]progress{}
	for _, r := range refs {
		state := pending
		switch {
		case (r.State == "active" || r.State == "stopped_ready") && r.PendingVersion == 0:
			state = active
			p.ActiveServices++
		case r.State == "failed":
			state = failed
		case r.State == "unknown" || r.State == "restore_pending":
			state = unknown
		}
		nodes[r.NodeID] = max(nodes[r.NodeID], state)
	}
	p.TotalNodes = int64(len(nodes))
	for _, state := range nodes {
		switch state {
		case active:
			p.ActiveNodes++
		case pending:
			p.PendingNodes++
		case unknown:
			p.UnknownNodes++
		case failed:
			p.FailedNodes++
		}
	}
	return p
}

func (s *Store) ListCertificates(ctx context.Context, actor string, f proxy.ListCertificatesParams) (proxy.CertificateList, error) {
	out := proxy.CertificateList{Items: []proxy.CertificateSummary{}}
	if f.Limit == 0 {
		f.Limit = 50
	}
	if f.Limit < 1 || f.Limit > 100 || f.Status == "available" && f.NodeID == "" || f.Status == "preset" && f.NodeID != "" {
		return out, auth.ErrInvalid
	}
	tx, err := s.reader().BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	role, err := certificateRole(ctx, tx, actor, false)
	if err != nil {
		return out, err
	}
	admin := role == "admin"
	if f.NodeID != "" {
		if err = engineAccess(ctx, tx, actor, f.NodeID, false); err != nil {
			return out, err
		}
	}
	after := ""
	for {
		rows, err := tx.QueryContext(ctx, certificateSelect+` WHERE c.id>? AND (?='' OR c.source=?)
 AND (?='' OR EXISTS(SELECT 1 FROM certificate_node_grants g WHERE g.node_id=? AND g.certificate_id=c.id))
 AND (?!='unreferenced' OR NOT EXISTS(SELECT 1 FROM protocol_presets p WHERE json_extract(p.config_json,'$.certificate_id')=c.id))
 ORDER BY c.id LIMIT 100`, admin, actor, after, f.Source, f.Source, f.NodeID, f.NodeID, f.Status)
		if err != nil {
			return out, err
		}
		batch := []proxy.CertificateSummary{}
		for rows.Next() {
			c, e := readCertRow(rows)
			if e != nil {
				rows.Close()
				return out, e
			}
			batch = append(batch, c)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return out, err
		}
		for _, c := range batch {
			after = c.ID
			if f.Status == "preset" || f.NodeID != "" && (f.Status == "available" || f.SNI != "") {
				var leaf *x509.Certificate
				var version int64
				if f.Status == "preset" {
					version, _, leaf, err = certificateVersionFor(ctx, tx, c.ID, c.TargetVersion)
				} else {
					version, _, leaf, err = nodeCertificateVersion(ctx, tx, f.NodeID, c.ID)
				}
				if errors.Is(err, proxy.CertExpired) || errors.Is(err, proxy.CertRevoked) || errors.Is(err, proxy.ErrConflict) {
					continue
				}
				if err != nil {
					return out, err
				}
				c.Domains = proxy.CertificateDNSNames(leaf.DNSNames)
				if len(c.Domains) == 0 || f.SNI != "" && leaf.VerifyHostname(f.SNI) != nil {
					continue
				}
				c.TargetVersion = version
				if version != c.LatestVersion {
					if err = tx.QueryRowContext(ctx, `SELECT leaf_sha256,issuer,not_before,not_after FROM certificate_versions WHERE certificate_id=? AND version=?`, c.ID, version).Scan(&c.LatestFingerprint, &c.Issuer, &c.NotBefore, &c.NotAfter); err != nil {
						return out, err
					}
					expires, err := time.Parse(time.RFC3339Nano, c.NotAfter)
					if err != nil {
						return out, err
					}
					remaining := time.Until(expires)
					c.DaysRemaining = int64(math.Floor(remaining.Hours() / 24))
					c.ExpiringSoon = remaining <= 14*24*time.Hour
				}
			} else if f.SNI != "" {
				before, err := time.Parse(time.RFC3339Nano, c.NotBefore)
				if err != nil {
					return out, err
				}
				if c.LatestRevoked || c.DaysRemaining < 0 || time.Now().Before(before) || (&x509.Certificate{DNSNames: c.Domains}).VerifyHostname(f.SNI) != nil {
					continue
				}
			}
			if f.Query != "" && !strings.Contains(strings.ToLower(strings.Join([]string{c.Name, c.SourceDirKey, c.Issuer, strings.Join(c.Domains, " "), c.LatestFingerprint}, " ")), strings.ToLower(f.Query)) {
				continue
			}
			if f.Status == "expiring" && !c.ExpiringSoon {
				continue
			}
			refs, e := certificateServices(ctx, tx, c.ID, actor, admin)
			if e != nil {
				return out, e
			}
			c.DeploymentSummary = certificateProgress(refs)
			c.ReferencedServiceCount = int64(len(refs))
			p := c.DeploymentSummary
			if f.Status == "unreferenced" && len(refs) != 0 || f.Status == "issue" && p.FailedNodes+p.PendingNodes+p.UnknownNodes == 0 && c.LastScanError == "" && !c.LatestRevoked {
				continue
			}
			out.Total++
			if out.Total > f.Offset && len(out.Items) < f.Limit {
				out.Items = append(out.Items, c)
			}
		}
		if len(batch) < 100 {
			return out, tx.Commit()
		}
	}
}
func (s *Store) Certificate(ctx context.Context, actor, id string) (proxy.CertificateDetail, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return proxy.CertificateDetail{}, err
	}
	defer tx.Rollback()
	role, err := certificateRole(ctx, tx, actor, false)
	if err != nil {
		return proxy.CertificateDetail{}, err
	}
	return readCertificateDetail(ctx, tx, id, actor, role == "admin")
}
func readCertificateDetail(ctx context.Context, tx *sql.Tx, id, actor string, admin bool) (proxy.CertificateDetail, error) {
	out := proxy.CertificateDetail{NodeDeploymentAvailable: true, Versions: []proxy.CertificateVersionMeta{}, GrantedNodes: []proxy.CertificateGrantedNode{}}
	c, err := readCertRow(tx.QueryRowContext(ctx, certificateSelect+" WHERE c.id=?", admin, actor, id))
	if err != nil {
		return out, err
	}
	out.Deployments, err = certificateServices(ctx, tx, id, actor, admin)
	if err != nil {
		return out, err
	}
	out.Certificate = c
	out.Certificate.DeploymentSummary = certificateProgress(out.Deployments)
	out.Certificate.ReferencedServiceCount = int64(len(out.Deployments))
	counts := map[string]int64{}
	for _, d := range out.Deployments {
		counts[d.NodeID]++
	}
	rows, err := tx.QueryContext(ctx, `SELECT n.id,n.name,n.state,n.certificate_capable,g.granted_at FROM certificate_node_grants g JOIN nodes n ON n.id=g.node_id WHERE g.certificate_id=? AND (?=1 OR EXISTS(SELECT 1 FROM engine_node_grants a WHERE a.node_id=n.id AND a.user_id=?)) ORDER BY n.id`, id, admin, actor)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var g proxy.CertificateGrantedNode
		if err = rows.Scan(&g.NodeID, &g.NodeName, &g.NodeState, &g.CertificateCapable, &g.GrantedAt); err != nil {
			rows.Close()
			return out, err
		}
		g.ReferencedServices = counts[g.NodeID]
		out.GrantedNodes = append(out.GrantedNodes, g)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return out, err
	}
	rows, err = tx.QueryContext(ctx, `SELECT version,leaf_sha256,subject_cn,san_json,issuer,serial_number,not_before,not_after,revoked_at,source_note,created_by,created_at FROM certificate_versions WHERE certificate_id=? ORDER BY version DESC`, id)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var v proxy.CertificateVersionMeta
		var raw string
		if err = rows.Scan(&v.Version, &v.LeafSHA256, &v.SubjectCN, &raw, &v.Issuer, &v.SerialNumber, &v.NotBefore, &v.NotAfter, &v.RevokedAt, &v.SourceNote, &v.CreatedBy, &v.CreatedAt); err != nil {
			return out, err
		}
		if err = json.Unmarshal([]byte(raw), &v.Domains); err != nil {
			return out, err
		}
		v.Revoked = v.RevokedAt != ""
		out.Versions = append(out.Versions, v)
	}
	return out, rows.Err()
}
func certNotFound(err error) error {
	if errors.Is(err, sql.ErrNoRows) || errors.Is(err, auth.ErrNotFound) {
		return proxy.CertMissing
	}
	return err
}

// A saved renewal can have different SANs from the version a node will actually use.
func nodeCertificateVersion(ctx context.Context, tx *sql.Tx, node, id string) (int64, string, *x509.Certificate, error) {
	var version int64
	var state string
	err := tx.QueryRowContext(ctx, `SELECT coalesce(d.desired_version,c.target_version),coalesce(d.state,'') FROM certificates c JOIN certificate_node_grants g ON g.certificate_id=c.id AND g.node_id=? LEFT JOIN certificate_deployments d ON d.node_id=g.node_id AND d.certificate_id=c.id WHERE c.id=?`, node, id).Scan(&version, &state)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, "", nil, proxy.CertNotGranted
	}
	if err != nil {
		return 0, "", nil, err
	}
	if state == "restore_pending" {
		return 0, "", nil, proxy.ErrConflict
	}
	return certificateVersionFor(ctx, tx, id, version)
}

func availableCertificate(ctx context.Context, tx *sql.Tx, node, id, sni string) (int64, string, error) {
	version, fingerprint, leaf, err := nodeCertificateVersion(ctx, tx, node, id)
	if err != nil {
		return 0, "", err
	}
	if leaf.VerifyHostname(sni) != nil {
		return 0, "", proxy.CertSNIMismatch
	}
	return version, fingerprint, nil
}
func validateDraftCertificate(ctx context.Context, tx *sql.Tx, e proxy.Engine, svc proxy.Service) error {
	if !e.CertificateCapable {
		return proxy.CertUnsupported
	}
	_, _, err := availableCertificate(ctx, tx, e.NodeID, svc.CertificateID, svc.ServerName)
	return err
}
