package storage

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/proxy"
	"github.com/vioira/viorka/internal/realtime"
)

func certChanged(id string) realtime.Change {
	return realtime.Change{Kind: "certificate.updated", CertificateID: id}
}
func newCertificateID() string { return "cert_" + auth.Random()[:32] }
func createCertRow(ctx context.Context, tx *sql.Tx, id, name, actor string, directory any) error {
	source := "manual"
	if directory != nil {
		source = "directory"
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO certificates(id,name,source,source_dir_key,created_by,created_at,updated_at) VALUES(?,?,?,?,?,?,?)`, id, name, source, directory, actor, now(), now())
	if errors.Is(constraint(err), auth.ErrConflict) {
		return proxy.CertName
	}
	return err
}
func (s *Store) insertCertificateVersion(ctx context.Context, tx *sql.Tx, id string, version int64, m proxy.CertificateMaterial, actor, note string) error {
	sealed, err := s.sealCertificate(id, version, m.Key)
	if err != nil {
		return err
	}
	v := m.Meta
	domains, err := json.Marshal(v.Domains)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO certificate_versions(certificate_id,version,leaf_sha256,content_sha256,subject_cn,san_json,issuer,serial_number,not_before,not_after,fullchain_pem,privkey_encrypted,source_note,created_by,created_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, id, version, v.LeafSHA256, m.ContentSHA256, v.SubjectCN, string(domains), v.Issuer, v.SerialNumber, v.NotBefore, v.NotAfter, string(m.Chain), sealed, note, actor, now())
	return err
}
func validateCertNodes(ctx context.Context, tx *sql.Tx, nodes []string) error {
	if len(nodes) > 512 {
		return auth.ErrInvalid
	}
	seen := map[string]bool{}
	for _, n := range nodes {
		if !proxy.ValidID(n) || seen[n] {
			return auth.ErrInvalid
		}
		seen[n] = true
		var exists bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM nodes WHERE id=?)", n).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return proxy.CertMissing
		}
	}
	return nil
}
func saveCertGrants(ctx context.Context, tx *sql.Tx, actor, id string, nodes []string) error {
	if err := validateCertNodes(ctx, tx, nodes); err != nil {
		return err
	}
	// Keep attribution and timestamps for grants that survive the replacement.
	old, err := tx.QueryContext(ctx, "SELECT node_id FROM certificate_node_grants WHERE certificate_id=?", id)
	if err != nil {
		return err
	}
	var removed []string
	for old.Next() {
		var n string
		if err = old.Scan(&n); err != nil {
			old.Close()
			return err
		}
		if !slices.Contains(nodes, n) {
			removed = append(removed, n)
		}
	}
	err = old.Err()
	old.Close()
	if err != nil {
		return err
	}
	for _, n := range removed {
		var busy bool
		if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM certificate_deployments d JOIN tasks t ON t.id=d.active_task_id WHERE d.certificate_id=? AND d.node_id=? AND t.state IN ('dispatched','accepted','running'))`, id, n).Scan(&busy); err != nil {
			return err
		}
		if busy {
			return proxy.CertGrantInUse
		}
		if _, err = tx.ExecContext(ctx, `UPDATE tasks SET state='cancelled',updated_at=? WHERE state='queued' AND id IN (SELECT active_task_id FROM certificate_deployments WHERE certificate_id=? AND node_id=?)`, now(), id, n); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `DELETE FROM certificate_deployments WHERE certificate_id=? AND node_id=?`, id, n); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "DELETE FROM certificate_node_grants WHERE certificate_id=? AND node_id=?", id, n); err != nil {
			return err
		}
	}
	for _, n := range nodes {
		var available bool
		if err = tx.QueryRowContext(ctx, `SELECT certificate_capable=1 OR EXISTS(SELECT 1 FROM certificate_node_grants WHERE certificate_id=? AND node_id=?) FROM nodes WHERE id=?`, id, n, n).Scan(&available); err != nil {
			return err
		}
		if !available {
			return proxy.CertUnsupported
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO certificate_node_grants(certificate_id,node_id,granted_by,granted_at) VALUES(?,?,?,?) ON CONFLICT(certificate_id,node_id) DO NOTHING`, id, n, actor, now()); err != nil {
			return err
		}
	}
	return nil
}
func (s *Store) CreateCertificate(ctx context.Context, actor, name string, nodes []string, m proxy.CertificateMaterial) (proxy.CertificateDetail, error) {
	var out proxy.CertificateDetail
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > 128 {
		return out, auth.ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if _, err = certificateRole(ctx, tx, actor, true); err != nil {
		return out, err
	}
	id := newCertificateID()
	if err = createCertRow(ctx, tx, id, name, actor, nil); err != nil {
		return out, err
	}
	if err = s.insertCertificateVersion(ctx, tx, id, 1, m, actor, "manual_upload"); err != nil {
		return out, err
	}
	if err = saveCertGrants(ctx, tx, actor, id, nodes); err != nil {
		return out, err
	}
	return s.finishCertificate(ctx, tx, actor, id, "certificate.create")
}
func (s *Store) finishCertificate(ctx context.Context, tx *sql.Tx, actor, id, action string, changes ...realtime.Change) (proxy.CertificateDetail, error) {
	var out proxy.CertificateDetail
	if err := audit(ctx, tx, actor, action, "certificate", id); err != nil {
		return out, err
	}
	out, err := readCertificateDetail(ctx, tx, id, actor, true)
	if err != nil {
		return out, err
	}
	return out, s.commitChanges(tx, append(changes, certChanged(id))...)
}

type certDraftRef struct {
	Node, Engine, Service, SNI string
	Version                    int64
}

func certificateDrafts(ctx context.Context, tx *sql.Tx, id string) ([]certDraftRef, error) {
	rows, err := tx.QueryContext(ctx, `SELECT e.node_id,e.id,json_extract(j.value,'$.id'),json_extract(j.value,'$.server_name'),d.version
 FROM engine_drafts d JOIN engines e ON e.id=d.engine_id CROSS JOIN json_each(d.services_json) j
 LEFT JOIN protocol_presets p ON p.id=json_extract(j.value,'$.preset_id')
 WHERE json_extract(j.value,'$.certificate_source')='panel'
 AND coalesce(json_extract(p.config_json,'$.certificate_id'),json_extract(j.value,'$.certificate_id'))=?
 UNION SELECT e.node_id,e.id,json_extract(j.value,'$.id'),json_extract(j.value,'$.server_name'),o.revision
 FROM engine_operations o JOIN engines e ON e.id=o.engine_id JOIN tasks t ON t.id=o.task_id CROSS JOIN json_each(o.public_snapshot,'$.services') j
 WHERE o.operation='engine.apply' AND o.requires_certificate=1 AND e.status!='not_installed' AND `+currentInstallationOperation+`
 AND NOT EXISTS(SELECT 1 FROM subscription_restore_engines r WHERE r.engine_id=e.id AND r.state='matched' AND r.observed_revision>=o.revision)
 AND (o.active=1 OR (t.state='succeeded' AND o.revision=(SELECT max(p.revision) FROM engine_operations p JOIN tasks k ON k.id=p.task_id WHERE p.engine_id=e.id AND p.operation='engine.apply' AND k.state='succeeded')))
 AND CAST(coalesce(json_extract(j.value,'$.pending_delete'),'0') AS BIGINT)=0 AND json_extract(j.value,'$.certificate_source')='panel' AND json_extract(j.value,'$.certificate_id')=? ORDER BY 2,3,5`, id, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var refs []certDraftRef
	for rows.Next() {
		var r certDraftRef
		if err = rows.Scan(&r.Node, &r.Engine, &r.Service, &r.SNI, &r.Version); err != nil {
			return nil, err
		}
		refs = append(refs, r)
	}
	return refs, rows.Err()
}
func certificateImpact(refs []proxy.CertificateServiceDeployment) proxy.CertificateImpact {
	out := proxy.CertificateImpact{Items: []proxy.CertificateVersionImpactItem{}}
	nodes, engines := map[string]bool{}, map[string]bool{}
	for _, r := range refs {
		action := "apply_running_engine"
		if r.NodeState != "online" {
			action = "queue_offline_node"
			if !nodes[r.NodeID] {
				out.OfflineNodes++
			}
		} else if r.EngineRunIntent == "stopped" {
			action = "stage_stopped_engine"
			if !engines[r.EngineID] {
				out.StoppedEngines++
			}
		} else if !engines[r.EngineID] {
			out.OnlineRunningEngines++
		}
		nodes[r.NodeID], engines[r.EngineID] = true, true
		out.Items = append(out.Items, proxy.CertificateVersionImpactItem{NodeID: r.NodeID, NodeName: r.NodeName, NodeState: r.NodeState, EngineID: r.EngineID, EngineName: r.EngineName, EngineRunIntent: r.EngineRunIntent, HasUnpublishedDraft: r.HasUnpublishedDraft, ServiceID: r.ServiceID, ServiceName: r.ServiceName, Protocol: r.Protocol, ServerName: r.ServerName, ExpectedAction: action})
	}
	out.NodeCount = int64(len(nodes))
	out.ServiceCount = int64(len(refs))
	return out
}
func (s *Store) certPreview(ctx context.Context, tx *sql.Tx, id string, base int64, m proxy.CertificateMaterial, manual bool) (proxy.CertificateVersionPreview, error) {
	var out proxy.CertificateVersionPreview
	var source, content, chain, revoked string
	err := tx.QueryRowContext(ctx, `SELECT c.source,c.latest_version,v.content_sha256,v.fullchain_pem,v.revoked_at FROM certificates c JOIN certificate_versions v ON v.certificate_id=c.id AND v.version=c.latest_version WHERE c.id=?`, id).Scan(&source, &out.BaseVersion, &content, &chain, &revoked)
	if err != nil {
		return out, certNotFound(err)
	}
	if manual && source != "manual" {
		return out, proxy.CertReadonly
	}
	if manual && base != out.BaseVersion {
		return out, proxy.CertStale
	}
	if err = checkPresetCertificateDomains(ctx, tx, id, m.Meta.Domains); err != nil {
		return out, err
	}
	draft, err := certificateDrafts(ctx, tx, id)
	if err != nil {
		return out, err
	}
	refs, err := certificateServices(ctx, tx, id, "", true)
	if err != nil {
		return out, err
	}
	for _, r := range draft {
		if m.Leaf.VerifyHostname(r.SNI) != nil {
			return out, proxy.CertSNI
		}
	}
	for _, r := range refs {
		if m.Leaf.VerifyHostname(r.ServerName) != nil {
			return out, proxy.CertSNI
		}
	}
	var revokedLeaf bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM certificate_versions WHERE certificate_id=? AND leaf_sha256=? AND revoked_at!='')`, id, m.Meta.LeafSHA256).Scan(&revokedLeaf); err != nil {
		return out, err
	}
	if revokedLeaf || revoked != "" && (content == m.ContentSHA256 || chain == string(m.Chain)) {
		return out, proxy.CertInvalid
	}
	out.NodeDeploymentAvailable = true
	out.Impact = certificateImpact(refs)
	out.Unchanged = m.ContentSHA256 == content || chain == string(m.Chain)
	out.NextVersion = out.BaseVersion
	if !out.Unchanged {
		out.NextVersion++
	}
	var ahead int64
	if err := tx.QueryRowContext(ctx, `SELECT coalesce(max(observed_version),0) FROM certificate_deployments WHERE certificate_id=? AND state='restore_pending' AND last_error_code='cert_node_ahead' AND observed_leaf_sha256=?`, id, m.Meta.LeafSHA256).Scan(&ahead); err != nil {
		return out, err
	}
	if ahead > out.BaseVersion {
		out.NextVersion = max(out.NextVersion, ahead)
		out.Unchanged = false
	}
	v := m.Meta
	out.Parsed = proxy.CertificateParsedMeta{LeafSHA256: v.LeafSHA256, Issuer: v.Issuer, Domains: v.Domains, SubjectCN: v.SubjectCN, NotBefore: v.NotBefore, NotAfter: v.NotAfter}
	mac := hmac.New(sha256.New, s.engineKey)
	fmt.Fprintf(mac, "certificate-preview:%s:%d:%s:%s:%s", id, out.NextVersion, m.ContentSHA256, digestJSON(refs), digestJSON(draft))
	out.Confirmation = "sha256:" + hex.EncodeToString(mac.Sum(nil))
	return out, nil
}
func (s *Store) PreviewCertificateVersion(ctx context.Context, actor, id string, base int64, m proxy.CertificateMaterial) (proxy.CertificateVersionPreview, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return proxy.CertificateVersionPreview{}, err
	}
	defer tx.Rollback()
	if _, err = certificateRole(ctx, tx, actor, true); err != nil {
		return proxy.CertificateVersionPreview{}, err
	}
	return s.certPreview(ctx, tx, id, base, m, true)
}
func (s *Store) UploadCertificateVersion(ctx context.Context, actor, id string, base int64, confirmation string, deploy bool, m proxy.CertificateMaterial) (proxy.CertificateDetail, error) {
	var out proxy.CertificateDetail
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if _, err = certificateRole(ctx, tx, actor, true); err != nil {
		return out, err
	}
	p, err := s.certPreview(ctx, tx, id, base, m, true)
	if err != nil {
		return out, err
	}
	if !hmac.Equal([]byte(p.Confirmation), []byte(confirmation)) {
		return out, proxy.CertStale
	}
	if !p.Unchanged {
		if err = s.insertCertificateVersion(ctx, tx, id, p.NextVersion, m, actor, "manual_upload"); err != nil {
			return out, err
		}
	}
	_, err = tx.ExecContext(ctx, `UPDATE certificates SET latest_version=?,updated_at=? WHERE id=?`, p.NextVersion, now(), id)
	if err != nil {
		return out, err
	}
	var changes []realtime.Change
	if deploy {
		if _, changes, err = s.deployCertificateVersion(ctx, tx, id, p.NextVersion, nil); err != nil {
			return out, err
		}
	}
	return s.finishCertificate(ctx, tx, actor, id, "certificate.upload", changes...)
}
func (s *Store) RevokeCertificateVersion(ctx context.Context, actor, id string, version int64) (proxy.CertificateDetail, error) {
	var out proxy.CertificateDetail
	if version < 1 || version > 1<<53-1 {
		return out, auth.ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if _, err = certificateRole(ctx, tx, actor, true); err != nil {
		return out, err
	}
	var revoked string
	if err = tx.QueryRowContext(ctx, `SELECT revoked_at FROM certificate_versions WHERE certificate_id=? AND version=?`, id, version).Scan(&revoked); err != nil {
		return out, certNotFound(err)
	}
	if revoked != "" {
		return readCertificateDetail(ctx, tx, id, actor, true)
	}
	// Every future sync carries the entire list; preserve the wire bound.
	var count int
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM certificate_versions WHERE certificate_id=? AND revoked_at!=''`, id).Scan(&count); err != nil {
		return out, err
	}
	if count >= 1024 {
		return out, auth.ErrConflict
	}
	stamp := now()
	if _, err = tx.ExecContext(ctx, `UPDATE certificate_versions SET revoked_at=? WHERE certificate_id=? AND version=?`, stamp, id, version); err != nil {
		return out, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE certificates SET updated_at=? WHERE id=?`, stamp, id); err != nil {
		return out, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE certificate_deployments SET state='failed',last_error_code=?,last_error_message=?,next_retry_at='',updated_at=? WHERE certificate_id=? AND desired_version=? AND active_task_id='' AND state!='restore_pending'`, string(proxy.CertRevoked), proxy.CertRevoked.Message(), stamp, id, version); err != nil {
		return out, err
	}
	if err = audit(ctx, tx, actor, "certificate.version.revoke", "certificate", id, map[string]any{"version": version}); err != nil {
		return out, err
	}
	out, err = readCertificateDetail(ctx, tx, id, actor, true)
	if err != nil {
		return out, err
	}
	return out, s.commitChanges(tx, certChanged(id))
}

func (s *Store) SetCertificateGrants(ctx context.Context, actor, id string, nodes []string) (proxy.CertificateDetail, error) {
	var out proxy.CertificateDetail
	if nodes == nil {
		return out, auth.ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if _, err = certificateRole(ctx, tx, actor, true); err != nil {
		return out, err
	}
	var found string
	if err = tx.QueryRowContext(ctx, "SELECT id FROM certificates WHERE id=?", id).Scan(&found); err != nil {
		return out, certNotFound(err)
	}
	draft, err := certificateDrafts(ctx, tx, id)
	if err != nil {
		return out, err
	}
	// A recovered published binding can exist before the administrator grants its node.
	published := map[string]bool{}
	for _, r := range draft {
		published[r.Node] = false
	}
	refs, err := certificateServices(ctx, tx, id, actor, true)
	if err != nil {
		return out, err
	}
	for _, r := range refs {
		published[r.NodeID] = true
	}
	var changes []realtime.Change
	for node, hasPublishedBinding := range published {
		selected := slices.Contains(nodes, node)
		if selected && !hasPublishedBinding {
			continue
		}
		var granted bool
		if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM certificate_node_grants WHERE node_id=? AND certificate_id=?)`, node, id).Scan(&granted); err != nil {
			return out, err
		}
		if granted && !selected {
			return out, proxy.CertGrantInUse
		}
		if !granted && selected {
			changes = append(changes, realtime.Change{Kind: "tasks", NodeID: node})
		}
	}
	if err = saveCertGrants(ctx, tx, actor, id, nodes); err != nil {
		return out, err
	}
	return s.finishCertificate(ctx, tx, actor, id, "certificate.grants", changes...)
}
func (s *Store) DeleteCertificate(ctx context.Context, actor, id string) error {
	var source, dir string
	if _, err := certificateRole(ctx, s.db, actor, true); err != nil {
		return err
	}
	err := s.db.QueryRowContext(ctx, "SELECT source,coalesce(source_dir_key,'') FROM certificates WHERE id=?", id).Scan(&source, &dir)
	if err != nil {
		return certNotFound(err)
	}
	if source == "directory" {
		if s.certificateDir == "" || !certDirKey.MatchString(dir) {
			return proxy.CertReadonly
		}
		if _, err = os.Lstat(filepath.Join(s.certificateDir, dir)); err == nil {
			return proxy.CertDirectoryPresent
		} else if !os.IsNotExist(err) {
			return proxy.CertScanIO
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = certificateRole(ctx, tx, actor, true); err != nil {
		return err
	}
	draft, err := certificateDrafts(ctx, tx, id)
	if err != nil {
		return err
	}
	refs, err := certificateServices(ctx, tx, id, actor, true)
	if err != nil {
		return err
	}
	var bound bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM protocol_presets WHERE json_extract(config_json,'$.certificate_id')=?)`, id).Scan(&bound); err != nil {
		return err
	}
	if bound || len(draft)+len(refs) > 0 {
		return proxy.CertInUse
	}
	res, err := tx.ExecContext(ctx, "DELETE FROM certificates WHERE id=?", id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return proxy.CertMissing
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM certificate_alerts WHERE (kind='certificate_expiring' AND subject=?) OR (kind='certificate_deploy_failed' AND substr(subject,1,length(?)+1)=?||'/') OR (kind='certificate_import_failed' AND subject=? AND ?='directory')`, id, id, id, dir, source); err != nil {
		return err
	}
	if err = audit(ctx, tx, actor, "certificate.delete", "certificate", id); err != nil {
		return err
	}
	return s.commitChanges(tx, certChanged(id))
}

func (s *Store) DeployCertificate(ctx context.Context, actor, id string, r proxy.DeployCertificateRequest) (proxy.DeployCertificateResponse, error) {
	var out proxy.DeployCertificateResponse
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if _, err = certificateRole(ctx, tx, actor, true); err != nil {
		return out, err
	}
	out, changes, err := s.deployCertificateVersion(ctx, tx, id, r.Version, r.NodeIDs)
	if err != nil {
		return out, err
	}
	if err = audit(ctx, tx, actor, "certificate.target", "certificate", id); err != nil {
		return out, err
	}
	out.CertificateID = id
	return out, s.commitChanges(tx, append(changes, certChanged(id))...)
}
