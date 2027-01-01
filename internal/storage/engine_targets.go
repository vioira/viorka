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
	"github.com/vioira/viorka/internal/proxy"
	v1 "github.com/vioira/viorka/protocol/v1"
)

type engineTarget struct {
	preserveCertificates   bool // only run intent/version or already-verified certificate metadata changed
	recovered              bool // authenticated node observation; records a restore fence before any future mutation
	ID, Node, Actor, Error string
	Revision               int64
	Command                v1.EngineCommand
	Draft                  proxy.Draft
	Credentials            map[string]engineCredential
}

func (s *Store) readTarget(ctx context.Context, q engineQuery, id string) (engineTarget, error) {
	cache := cachedExportReads(ctx, q)
	var candidate *candidateEngine
	if cache != nil {
		candidate = cache.candidates[id]
		if t, ok := cache.targets[id]; ok {
			return t, nil
		}
	}
	t := engineTarget{ID: id}
	var command, snapshot, credentials string
	if candidate != nil {
		c := candidate
		if c.engine.PublishedRevision == 0 {
			return t, sql.ErrNoRows
		}
		t.Node, t.Revision, t.Actor, t.Error = c.engine.NodeID, c.engine.PublishedRevision, c.targetActor, c.engine.SyncError
		command, snapshot, credentials = c.targetCommand, c.targetRaw, c.targetCredentials
	} else {
		err := q.QueryRowContext(ctx, `SELECT e.node_id,t.revision,t.command_encrypted,t.public_snapshot,t.credential_encrypted,t.updated_by,t.sync_error FROM engine_targets t JOIN engines e ON e.id=t.engine_id WHERE t.engine_id=?`, id).Scan(&t.Node, &t.Revision, &command, &snapshot, &credentials, &t.Actor, &t.Error)
		if err != nil {
			return t, err
		}
	}
	b, err := s.openEngine(id, command)
	if err != nil {
		return t, err
	}
	if err = json.Unmarshal(b, &t.Command); err != nil {
		return t, err
	}
	b, err = s.openEngine(id, credentials)
	if err != nil {
		return t, err
	}
	if err = json.Unmarshal(b, &t.Credentials); err != nil {
		return t, err
	}
	if candidate != nil && candidate.engine.PublishedDraft != nil {
		// The read-only candidate batch already decoded this exact snapshot.
		t.Draft = *candidate.engine.PublishedDraft
	} else {
		err = json.Unmarshal([]byte(snapshot), &t.Draft)
	}
	if cache != nil && err == nil {
		cache.targets[id] = t
	}
	return t, err
}

func digestJSON(v any) string {
	b, _ := json.Marshal(v)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func requiresRelayAdmission(cmd v1.EngineCommand) bool {
	if cmd.RelayAdmissionOnly {
		return true
	}
	for _, service := range cmd.Services {
		if service.AdmissionBlocked {
			return true
		}
	}
	return false
}

func requiresSSInbound(cmd v1.EngineCommand) bool { return requiresInbound(cmd, "shadowsocks") }
func requiresInbound(cmd v1.EngineCommand, protocol string) bool {
	for _, s := range cmd.Services {
		if s.Protocol == protocol {
			return true
		}
	}
	return false
}
func requiresShadowsocks(cmd v1.EngineCommand) bool {
	for _, o := range cmd.Outbounds {
		if o != nil && o.Type == "shadowsocks" {
			return true
		}
	}
	return false
}

func requiresSingboxUserRuntime(ctx context.Context, tx *sql.Tx, engine string, c v1.EngineCommand) (bool, error) {
	if c.Name != "sing-box" {
		return false, nil
	}
	if c.SingboxMetering || c.UsesSharedUsers() {
		return true, nil
	}
	var enabled bool
	err := tx.QueryRowContext(ctx, `SELECT singbox_metering FROM engines WHERE id=?`, engine).Scan(&enabled)
	return enabled, err
}

func (s *Store) writeTarget(ctx context.Context, tx *sql.Tx, t engineTarget, revisionRecord bool) error {
	if !v1.EngineVersionSupported(t.Command.Name, t.Command.Version) {
		return proxy.ErrUnavailable
	}
	requiresSingbox, err := requiresSingboxUserRuntime(ctx, tx, t.ID, t.Command)
	if err != nil {
		return err
	}
	if requiresSingbox && !t.recovered {
		prior, err := s.readTarget(ctx, tx, t.ID)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err == nil && prior.Command.SingboxMetering {
			if err = guardSingboxListenerChanges(ctx, tx, t.ID, prior.Command.Services, t.Command.Services); err != nil {
				return err
			}
		}
	}
	if t.Command.UsesSharedUsers() {
		for _, service := range t.Command.Services {
			if service.SharedUsers {
				if _, err := tx.ExecContext(ctx, `INSERT INTO shared_user_services(engine_id,service_id) VALUES(?,?) ON CONFLICT DO NOTHING`, t.ID, service.ID); err != nil {
					return err
				}
			}
		}
	}
	if !t.preserveCertificates && !t.recovered {
		if err := maskPublishedCommand(ctx, tx, &t); err != nil {
			return err
		}
	}
	// Validate material even on inherited preset updates and recovery adoption,
	// which build targets without passing through the browser draft editor.
	for _, svc := range t.Command.Services {
		if t.preserveCertificates || svc.CertificateSource != "panel" {
			continue
		}
		if svc.CertificateVersion == nil {
			return proxy.ErrInvalid
		}
		if t.recovered {
			// Adoption records what the node runs, including a version missing from
			// the snapshot. It must never grant this node access to material.
			if _, err := tx.ExecContext(ctx, `INSERT INTO certificate_deployments(certificate_id,node_id,desired_version,state,updated_at)
 SELECT id,?,target_version,'restore_pending',? FROM certificates WHERE id=?
 ON CONFLICT(certificate_id,node_id) DO UPDATE SET state='restore_pending',staged_version=0,observed_version=0,observed_leaf_sha256='',service_results_json='[]',last_error_code='',last_error_message='',next_retry_at='',attempts=0,updated_at=excluded.updated_at`, t.Node, now(), svc.CertificateID); err != nil {
				return err
			}
			continue
		}
		if err := validateTargetCertificate(ctx, tx, t.Node, svc); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO certificate_deployments(certificate_id,node_id,desired_version,state,updated_at) SELECT id,?,target_version,'restore_pending',? FROM certificates WHERE id=? ON CONFLICT(certificate_id,node_id) DO NOTHING`, t.Node, now(), svc.CertificateID); err != nil {
			return err
		}
	}
	t.Command.Revision = uint64(t.Revision)
	// A batch of long page bodies can fit in the REST request but overflow
	// the authenticated recovery reply. Check before even an offline publish.
	if t.Command.UsesHysteria2Options() {
		if err := t.Command.Validate("engine.apply"); err != nil {
			return proxy.ErrInvalid
		}
		observation := &v1.EngineRecovery{EngineID: t.ID, Command: &t.Command, Status: "running"}
		if err := v1.ValidateRecoveryObservation(t.ID, observation); err != nil {
			return proxy.ErrHysteria2OptionsTooLarge
		}
	}
	raw, err := json.Marshal(t.Command)
	if err != nil {
		return err
	}
	command, err := s.sealEngine(t.ID, raw)
	if err != nil {
		return err
	}
	rawCredentials, err := json.Marshal(t.Credentials)
	if err != nil {
		return err
	}
	credentials, err := s.sealEngine(t.ID, rawCredentials)
	if err != nil {
		return err
	}
	snapshot, err := json.Marshal(t.Draft)
	if err != nil {
		return err
	}
	exportMetadata, err := s.publicExportMetadata(t)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO engine_targets(export_metadata,engine_id,revision,command_encrypted,public_snapshot,credential_encrypted,updated_by,sync_error,requires_outbound_ip_mode,requires_ss_outbound,requires_ss_inbound,requires_hysteria2,requires_hysteria2_options,requires_hopping,requires_tuic,requires_socks5,requires_http,requires_realm_udp,requires_certificate,requires_shared_users,requires_relay_admission,requires_singbox_users) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(engine_id) DO UPDATE SET export_metadata=excluded.export_metadata,revision=excluded.revision,command_encrypted=excluded.command_encrypted,public_snapshot=excluded.public_snapshot,credential_encrypted=excluded.credential_encrypted,updated_by=excluded.updated_by,sync_error=excluded.sync_error,requires_outbound_ip_mode=excluded.requires_outbound_ip_mode,requires_ss_outbound=excluded.requires_ss_outbound,requires_ss_inbound=excluded.requires_ss_inbound,requires_hysteria2=excluded.requires_hysteria2,requires_hysteria2_options=excluded.requires_hysteria2_options,requires_hopping=excluded.requires_hopping,requires_tuic=excluded.requires_tuic,requires_socks5=excluded.requires_socks5,requires_http=excluded.requires_http,requires_realm_udp=excluded.requires_realm_udp,requires_certificate=excluded.requires_certificate,requires_shared_users=excluded.requires_shared_users,requires_relay_admission=excluded.requires_relay_admission,requires_singbox_users=excluded.requires_singbox_users`, exportMetadata, t.ID, t.Revision, command, string(snapshot), credentials, t.Actor, t.Error, t.Command.OutboundIpMode != "", requiresShadowsocks(t.Command), requiresSSInbound(t.Command), requiresInbound(t.Command, "hysteria2"), t.Command.UsesHysteria2Options(), t.Command.UsesHopping(), requiresInbound(t.Command, "tuic"), requiresInbound(t.Command, "socks5"), requiresInbound(t.Command, "http"), requiresInbound(t.Command, "udp"), t.Command.UsesPanelCertificate(), t.Command.Name == "xray" && t.Command.UsesSharedUsers(), requiresRelayAdmission(t.Command), requiresSingbox); err != nil {
		return err
	}
	if revisionRecord {
		if _, err = tx.ExecContext(ctx, `INSERT INTO config_revisions(id,node_id,resource_kind,resource_id,revision,sha256,desired_json,created_by,created_at) VALUES(?,?,'engine',?,?,?,?,?,?)`, auth.Random(), t.Node, t.ID, t.Revision, digestJSON(t.Command), command, t.Actor, now()); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE engines SET desired_revision=? WHERE id=?`, t.Revision, t.ID)
	}
	return err
}

// checkTargetPorts checks the complete target and retains existing reservations
// until successful application. No network operations occur in this transaction.
func checkTargetPorts(ctx context.Context, tx *sql.Tx, t engineTarget) error {
	if err := proxy.ValidateDraft(t.Command.Name, t.Draft); err != nil {
		return err
	}
	if err := checkHoppingPorts(ctx, tx, t.Node, t.ID, t.Draft.Services, &t.Command); err != nil {
		return err
	}
	if err := checkUDPPublicEndpoints(ctx, tx, t.ID, t.Draft); err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, `SELECT engine_id,service_id,listen_host,listen_port,network FROM engine_port_reservations WHERE node_id=?`, t.Node)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var engine, service, host string
		var port int
		var network string
		if err = rows.Scan(&engine, &service, &host, &port, &network); err != nil {
			return err
		}
		for _, v := range t.Draft.Services {
			if engine == t.ID && service == v.ID {
				continue
			}
			if network == v1.InboundNetwork(v.Protocol) && proxy.PortsConflict(host, port, v.ListenHost, v.ListenPort) {
				return proxy.ErrConflict
			}
		}
	}
	return rows.Err()
}

func reserveTarget(ctx context.Context, tx *sql.Tx, t engineTarget) error {
	for _, v := range t.Draft.Services {
		if _, err := tx.ExecContext(ctx, `INSERT INTO engine_port_reservations(node_id,engine_id,service_id,listen_host,listen_port,network) VALUES(?,?,?,?,?,?) ON CONFLICT DO NOTHING`, t.Node, t.ID, v.ID, v.ListenHost, v.ListenPort, v1.InboundNetwork(v.Protocol)); err != nil {
			return err
		}
	}
	return reserveHopping(ctx, tx, t.Node, t.ID, t.Draft.Services)
}

// reconcileEngineTargets runs only inside the authenticated online gateway claim.
// There is at most one active operation per engine. Offline edits create no tasks.
func (s *Store) reconcileEngineTargets(ctx context.Context, tx *sql.Tx, node string) (bool, error) {
	rows, err := tx.QueryContext(ctx, `SELECT t.engine_id FROM engine_targets t JOIN engines e ON e.id=t.engine_id JOIN nodes n ON n.id=e.node_id WHERE e.node_id=? AND n.state='online' AND n.engine_capable=1 AND (n.engine_profile='' OR n.engine_profile=e.name) AND (t.requires_socks5=0 OR n.socks5_capable=1) AND (t.requires_realm_udp=0 OR n.realm_udp_capable=1) AND (t.requires_http=0 OR n.http_capable=1) AND (t.requires_certificate=0 OR n.certificate_capable=1) AND (t.requires_hysteria2=0 OR n.hysteria2_capable=1) AND (t.requires_hysteria2_options=0 OR n.hysteria2_options_capable=1) AND (n.hopping_capable=1 OR (t.requires_hopping=0 AND NOT EXISTS (SELECT 1 FROM engine_hopping_reservations h WHERE h.engine_id=e.id))) AND (t.requires_tuic=0 OR n.tuic_capable=1) AND (t.requires_ss_inbound=0 OR n.ss_inbound_capable=1) AND (t.requires_outbound_ip_mode=0 OR n.outbound_ip_mode_capable=1) AND (t.requires_ss_outbound=0 OR n.ss_outbound_capable=1) AND (t.requires_shared_users=0 OR n.shared_users_capable=1) AND (t.requires_singbox_users=0 OR n.singbox_users_capable=1) AND (t.requires_relay_admission=0 OR n.relay_admission_capable=1) AND n.os='linux' AND e.ownership='managed' AND t.revision>e.observed_revision AND t.sync_error='' AND NOT EXISTS(SELECT 1 FROM subscription_restore_engines r WHERE r.engine_id=e.id AND r.state!='matched') AND NOT EXISTS(SELECT 1 FROM engine_operations o WHERE o.engine_id=e.id AND o.active=1) AND NOT EXISTS(SELECT 1 FROM singbox_user_jobs j WHERE j.engine_id=e.id AND j.action='sync' AND j.reconciled=0) ORDER BY e.id LIMIT 3`, node)
	if err != nil {
		return false, err
	}
	ids := []string{}
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			break
		}
		ids = append(ids, id)
	}
	if err == nil {
		err = rows.Err()
	}
	rows.Close()
	if err != nil {
		return false, err
	}
	for _, id := range ids {
		t, err := s.readTarget(ctx, tx, id)
		if err != nil {
			return false, err
		}
		var status, arch, installedVersion string
		if err = tx.QueryRowContext(ctx, `SELECT e.status,n.arch,coalesce(e.version,'') FROM engines e JOIN nodes n ON n.id=e.node_id WHERE e.id=?`, id).Scan(&status, &arch, &installedVersion); err != nil {
			return false, err
		}
		issue := ""
		if status == "unknown" || status == "degraded" || status == "not_installed" {
			issue = "engine_result_unknown"
		}
		if t.Command.Version != installedVersion || !v1.EngineVersionSupported(t.Command.Name, t.Command.Version) || arch != "amd64" && arch != "arm64" {
			issue = "engine_unsupported"
		}
		for _, service := range t.Draft.Services {
			if service.PresetID == "" {
				continue
			}
			p, presetErr := scanPreset(tx.QueryRowContext(ctx, `SELECT id,config_json,created_at FROM protocol_presets WHERE id=?`, service.PresetID))
			if presetErr != nil {
				return false, presetErr
			}
			if proxy.PresetReferenceIssue(t.Command.Name, p.Config) != "" {
				issue = "engine_unsupported"
			}
		}
		if t.Command.Validate("engine.apply") != nil {
			issue = "engine_invalid_config"
		}
		if err = checkTargetPorts(ctx, tx, t); err != nil {
			if !errors.Is(err, proxy.ErrConflict) && !errors.Is(err, proxy.ErrInvalid) {
				return false, err
			}
			issue = "engine_port_conflict"
		}
		if issue != "" {
			if _, err = tx.ExecContext(ctx, `UPDATE engine_targets SET sync_error=? WHERE engine_id=?`, issue, id); err != nil {
				return false, err
			}
			continue
		}
		if err = reserveTarget(ctx, tx, t); err != nil {
			return false, err
		}
		task := auth.Random()
		if _, err = tx.ExecContext(ctx, `INSERT INTO tasks(id,node_id,task_type,idempotency_key,revision,state,payload_json,created_at,updated_at,deadline_at,max_attempts) VALUES(?,?,'engine.apply',?,?,'queued','{}',?,?,?,10)`, task, node, "sync-"+task, t.Revision, now(), now(), at(time.Now().Add(5*time.Minute))); err != nil {
			return false, err
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO engine_operations(task_id,export_metadata,engine_id,draft_version,command_encrypted,public_snapshot,credential_encrypted,operation,revision,request_json,requires_outbound_ip_mode,requires_ss_outbound,requires_ss_inbound,requires_hysteria2,requires_hysteria2_options,requires_hopping,requires_tuic,requires_socks5,requires_http,requires_realm_udp,requires_certificate,requires_shared_users,requires_relay_admission,requires_singbox_users) SELECT ?,export_metadata,engine_id,-1,command_encrypted,public_snapshot,credential_encrypted,'engine.apply',revision,'{}',requires_outbound_ip_mode,requires_ss_outbound,requires_ss_inbound,requires_hysteria2,requires_hysteria2_options,requires_hopping,requires_tuic,requires_socks5,requires_http,requires_realm_udp,requires_certificate,requires_shared_users,requires_relay_admission,requires_singbox_users FROM engine_targets WHERE engine_id=?`, task, id); err != nil {
			return false, err
		}
		if err = audit(ctx, tx, t.Actor, "engine.sync", "engine", id); err != nil {
			return false, err
		}
	}
	return len(ids) > 0, nil
}

// resolveDraftReferences refreshes inherited fields without publishing draft edits.
func resolveDraftReferences(ctx context.Context, q engineQuery, d *proxy.Draft) error {
	for i, v := range d.Services {
		if v.PresetID == "" {
			continue
		}
		p, err := scanPreset(q.QueryRowContext(ctx, `SELECT id,config_json,created_at FROM protocol_presets WHERE id=?`, v.PresetID))
		if err != nil {
			return err
		}
		if proxy.PresetReferenceable(p.Config) {
			d.Services[i] = proxy.ResolvePreset(v, p.Config)
		}
	}
	return nil
}

// Drop obsolete reservations only after success; retain drafts, latest desired,
// actual applied listeners and any operation still executing.
func refreshEngineReservations(ctx context.Context, tx *sql.Tx, id, node string) error {
	var raw string
	err := tx.QueryRowContext(ctx, `SELECT services_json FROM engine_drafts WHERE engine_id=?`, id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var draft proxy.Draft
	if err = json.Unmarshal([]byte(raw), &draft.Services); err != nil {
		return err
	}
	if err = resolveDraftReferences(ctx, tx, &draft); err != nil {
		return err
	}
	services := append([]proxy.Service{}, draft.Services...)
	rows, err := tx.QueryContext(ctx, `SELECT public_snapshot FROM engine_targets WHERE engine_id=? UNION ALL SELECT o.public_snapshot FROM engine_operations o JOIN tasks t ON t.id=o.task_id WHERE o.engine_id=? AND o.operation='engine.apply' AND `+currentInstallationOperation+` AND NOT `+supersededHoppingSnapshot+` AND (o.active=1 OR o.revision=(SELECT max(o2.revision) FROM engine_operations o2 JOIN tasks t2 ON t2.id=o2.task_id WHERE o2.engine_id=? AND o2.operation='engine.apply' AND t2.state='succeeded'))`, id, id, id)
	if err != nil {
		return err
	}
	for rows.Next() {
		var snapshot string
		if err = rows.Scan(&snapshot); err != nil {
			break
		}
		var d proxy.Draft
		if err = json.Unmarshal([]byte(snapshot), &d); err != nil {
			break
		}
		for _, v := range d.Services {
			if !v.PendingDelete {
				services = append(services, v)
			}
		}
	}
	if err == nil {
		err = rows.Err()
	}
	rows.Close()
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM engine_port_reservations WHERE engine_id=?`, id); err != nil {
		return err
	}
	// Draft edits can have become invalid after a shared preset change. Reserve
	// what is still free, while target validation continues to reject conflicts.
	for _, v := range services {
		if _, err = tx.ExecContext(ctx, `INSERT INTO engine_port_reservations(node_id,engine_id,service_id,listen_host,listen_port,network) VALUES(?,?,?,?,?,?) ON CONFLICT DO NOTHING`, node, id, v.ID, v.ListenHost, v.ListenPort, v1.InboundNetwork(v.Protocol)); err != nil {
			return err
		}
	}
	return reserveHopping(ctx, tx, node, id, services)
}
