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

type engineQuery interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// Engine permissions are resource-scoped. An installation administrator remains
// the explicit owner; operator/viewer roles alone never grant node access.
func engineAccess(ctx context.Context, q engineQuery, actor, node string, manage bool) error {
	var role string
	var disabled bool
	if err := q.QueryRowContext(ctx, `SELECT role,disabled FROM users WHERE id=?`, actor).Scan(&role, &disabled); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return proxy.ErrForbidden
		}
		return err
	}
	if disabled || role == "member" {
		return proxy.ErrForbidden
	}
	if role == "admin" {
		return nil
	}
	if manage && role != "operator" {
		return proxy.ErrForbidden
	}
	var granted bool
	if err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM engine_node_grants WHERE user_id=? AND node_id=? AND (?=0 OR can_manage=1))`, actor, node, manage).Scan(&granted); err != nil {
		return err
	}
	if !granted {
		return proxy.ErrForbidden
	}
	return nil
}

const latestEngineError = `coalesce((SELECT json_extract(t.result_json,'$.error_code') FROM engine_operations eo JOIN tasks t ON t.id=eo.task_id WHERE eo.engine_id=e.id ORDER BY eo.revision DESC,t.created_at DESC,t.id DESC LIMIT 1),'')`

const engineSyncDiagnostic = `coalesce((SELECT json_extract(t.result_json,'$.engine.diagnostic.message') FROM engine_operations eo JOIN tasks t ON t.id=eo.task_id JOIN engine_targets et ON et.engine_id=eo.engine_id WHERE eo.engine_id=e.id AND et.sync_error!='' AND json_extract(t.result_json,'$.error_code')=et.sync_error AND (eo.revision=et.revision OR (eo.revision=et.revision-1 AND eo.operation IN ('engine.start','engine.stop'))) ORDER BY eo.revision DESC,t.created_at DESC,t.id DESC LIMIT 1),'')`

const engineColumns = recoverySlotAvailable + `,(SELECT shared_users_capable FROM nodes WHERE id=e.node_id),(SELECT singbox_users_capable FROM nodes WHERE id=e.node_id),e.singbox_metering,(SELECT realm_udp_capable FROM nodes WHERE id=e.node_id),(SELECT certificate_capable FROM nodes WHERE id=e.node_id),(SELECT outbound_ip_mode_capable FROM nodes WHERE id=e.node_id),(SELECT ss_outbound_capable FROM nodes WHERE id=e.node_id),(SELECT ss_inbound_capable FROM nodes WHERE id=e.node_id),(SELECT hysteria2_options_capable FROM nodes WHERE id=e.node_id),(SELECT hopping_capable FROM nodes WHERE id=e.node_id),(SELECT hysteria2_capable FROM nodes WHERE id=e.node_id),(SELECT tuic_capable FROM nodes WHERE id=e.node_id),(SELECT socks5_capable FROM nodes WHERE id=e.node_id),(SELECT http_capable FROM nodes WHERE id=e.node_id),coalesce((SELECT CASE WHEN r.state='mismatch' THEN 'mismatch'
 WHEN n.state='online' AND (n.engine_capable=0 OR (n.engine_profile!='' AND n.engine_profile!=e.name) OR n.os!='linux' OR n.arch NOT IN ('amd64','arm64')) THEN 'unsupported'
 WHEN t.state IN ('failed','cancelled') THEN 'failed' ELSE 'pending' END
 FROM subscription_restore_engines r JOIN nodes n ON n.id=e.node_id LEFT JOIN tasks t ON t.id=r.task_id
 WHERE r.engine_id=e.id AND r.reason!='restore' AND r.state!='matched'),''),
 coalesce((SELECT coalesce(json_extract(t.result_json,'$.error_code'),t.last_error,'') FROM subscription_restore_engines r LEFT JOIN tasks t ON t.id=r.task_id
 WHERE r.engine_id=e.id AND r.reason!='restore' AND r.state!='matched'),''),
 coalesce((SELECT t.last_error FROM engine_operations o JOIN tasks t ON t.id=o.task_id WHERE o.engine_id=e.id AND o.active=1 AND t.state='queued' AND t.last_error IN ('waiting_certificate_staging','engine_profile_mismatch','engine_unavailable')),''),
 coalesce((SELECT t.state FROM engine_operations eo JOIN tasks t ON t.id=eo.task_id WHERE eo.engine_id=e.id AND eo.active=1 ORDER BY eo.revision DESC,t.created_at DESC,t.id DESC LIMIT 1),''),` + latestEngineError + `,(CASE WHEN EXISTS(SELECT 1 FROM engine_targets et WHERE et.engine_id=e.id AND et.sync_error!='') THEN 'failed' WHEN EXISTS(SELECT 1 FROM engine_operations eo WHERE eo.engine_id=e.id AND eo.active=1) THEN 'syncing' WHEN EXISTS(SELECT 1 FROM engine_targets et WHERE et.engine_id=e.id AND et.revision>e.observed_revision) THEN 'pending' WHEN EXISTS(SELECT 1 FROM engine_targets et WHERE et.engine_id=e.id) THEN 'synced' ELSE 'unpublished' END),coalesce((SELECT sync_error FROM engine_targets et WHERE et.engine_id=e.id),''),e.observed_at,e.id,e.node_id,e.name,coalesce(e.version,''),e.ownership,e.status,e.run_intent,e.desired_revision,e.observed_revision,coalesce(d.version,0),coalesce(d.services_json,'[]'),coalesce(d.updated_by,''),coalesce(d.updated_at,''),coalesce(d.routing_json,'null'),coalesce(d.outbound_ip_mode,''),` + engineSyncDiagnostic + `,coalesce((SELECT public_snapshot FROM engine_targets et WHERE et.engine_id=e.id),''),coalesce((SELECT revision FROM engine_targets et WHERE et.engine_id=e.id),0)`

func scanEngine(row interface{ Scan(...any) error }) (proxy.Engine, error) {
	var e proxy.Engine
	var raw, routing, published, checkError string
	err := row.Scan(&e.RecoverySlotFree, &e.SharedUsersCapable, &e.SingboxUsersCapable, &e.SingboxMetering, &e.RealmUDPCapable, &e.CertificateCapable, &e.OutboundIPModeCapable, &e.SSOutboundCapable, &e.SSInboundCapable, &e.Hysteria2OptionsCapable, &e.HoppingCapable, &e.Hysteria2Capable, &e.TUICCapable, &e.SOCKS5Capable, &e.HTTPCapable, &e.ReenrollmentCheck, &checkError, &e.BlockedReason, &e.ActiveTaskState, &e.LastError, &e.SyncState, &e.SyncError, &e.ObservedAt, &e.ID, &e.NodeID, &e.Name, &e.Version, &e.Ownership, &e.Status, &e.RunIntent, &e.DesiredRevision, &e.ObservedRevision, &e.Draft.Version, &raw, &e.Draft.UpdatedBy, &e.Draft.UpdatedAt, &routing, &e.Draft.OutboundIPMode, &e.SyncErrorMessage, &published, &e.PublishedRevision)
	if errors.Is(err, sql.ErrNoRows) {
		return e, auth.ErrNotFound
	}
	if err != nil {
		return e, err
	}
	err = json.Unmarshal([]byte(raw), &e.Draft.Services)
	// Legacy empty drafts may store JSON null. The editor expects a list.
	if err == nil && e.Draft.Services == nil {
		e.Draft.Services = []proxy.Service{}
	}
	if err == nil {
		err = json.Unmarshal([]byte(routing), &e.Draft.Routing)
	}
	if err == nil && published != "" {
		err = json.Unmarshal([]byte(published), &e.PublishedDraft)
		if err == nil && e.PublishedDraft != nil && e.PublishedDraft.Services == nil {
			e.PublishedDraft.Services = []proxy.Service{}
		}
	}
	if e.ReenrollmentCheck != "" {
		if e.ReenrollmentCheck != "mismatch" {
			e.Status, e.Version, e.ObservedAt, e.ObservedRevision = "unknown", "", "", 0
		}
		e.LastError = checkError
		e.SyncError, e.SyncErrorMessage = "", ""
		e.SyncState = "unverified"
		if e.ActiveTaskState != "" {
			e.SyncState = "syncing"
		}
	}
	e.ExternalConnectivity = "unverified"
	return e, err
}
func (s *Store) Engines(ctx context.Context, actor, node string) ([]proxy.Engine, error) {
	tx, err := s.reader().BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err := engineAccess(ctx, tx, actor, node, false); err != nil {
		return nil, err
	}
	var exists bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM nodes WHERE id=?)`, node).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		return nil, auth.ErrNotFound
	}
	rows, err := tx.QueryContext(ctx, `SELECT `+engineColumns+` FROM engines e LEFT JOIN engine_drafts d ON d.engine_id=e.id WHERE e.node_id=? ORDER BY e.name LIMIT 3`, node)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []proxy.Engine{}
	for rows.Next() {
		e, err := scanEngine(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, e)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	for i := range items {
		if err = s.readEngineDetails(ctx, tx, &items[i]); err != nil {
			return nil, err
		}
	}
	return items, tx.Commit()
}
func (s *Store) Engine(ctx context.Context, actor, id string) (proxy.Engine, error) {
	tx, err := s.reader().BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return proxy.Engine{}, err
	}
	defer tx.Rollback()
	e, err := scanEngine(tx.QueryRowContext(ctx, `SELECT `+engineColumns+` FROM engines e LEFT JOIN engine_drafts d ON d.engine_id=e.id WHERE e.id=?`, id))
	if err != nil {
		return e, err
	}
	if err = engineAccess(ctx, tx, actor, e.NodeID, false); err != nil {
		return proxy.Engine{}, err
	}
	if err = s.readEngineDetails(ctx, tx, &e); err != nil {
		return proxy.Engine{}, err
	}
	return e, tx.Commit()
}
func (s *Store) readEngineDetails(ctx context.Context, tx *sql.Tx, engine *proxy.Engine) error {
	if err := resolveDraftReferences(ctx, tx, &engine.Draft); err != nil {
		return err
	}
	if err := s.engineQuotaState(ctx, tx, engine); err != nil {
		return err
	}
	if engine.Name != "xray" && !engine.SingboxMetering {
		return nil
	}
	if engine.Name == "sing-box" && engine.SingboxMetering {
		return s.readSingboxGrantDetails(ctx, tx, engine)
	}
	// Count only identities attached to a personal subscription. A quota
	// suspension confirmed by the node is neither an active nor a pending grant.
	rows, err := tx.QueryContext(ctx, `SELECT svc.service_id,
 count(CASE WHEN g.desired_present=1 AND g.observed_present=1 AND g.observed_version=g.version AND g.observed_revision=? AND g.restore_pending=0 AND g.last_error='' THEN 1 END),
 count(CASE WHEN g.id IS NOT NULL AND (g.version!=g.observed_version OR g.desired_present!=g.observed_present OR g.observed_revision!=? OR g.restore_pending=1 OR g.last_error!='') THEN 1 END)
 FROM shared_user_services svc LEFT JOIN shared_user_grants g ON g.engine_id=svc.engine_id AND g.service_id=svc.service_id AND g.linked=1
 WHERE svc.engine_id=? GROUP BY svc.service_id`, engine.ObservedRevision, engine.ObservedRevision, engine.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	engine.SharedGrants = make(map[string]proxy.SharedGrantCount)
	for rows.Next() {
		var service string
		var count proxy.SharedGrantCount
		if err := rows.Scan(&service, &count.Confirmed, &count.Pending); err != nil {
			return err
		}
		engine.SharedGrants[service] = count
	}
	return rows.Err()
}

func (s *Store) readSingboxGrantDetails(ctx context.Context, tx *sql.Tx, engine *proxy.Engine) error {
	pending, err := singboxGrantsPending(ctx, tx, engine.ID, "")
	if err != nil {
		return err
	}
	engine.SingboxMeteringDrained = !pending
	rows, err := tx.QueryContext(ctx, `WITH grant_state AS (
	 SELECT svc.service_id, g.linked=1 AND g.desired_present=1 AS wanted,
	   g.observed_present=1 AND g.observed_version=g.version AND g.observed_revision=? AND g.restore_pending=0 AND g.last_error='' AS applied,
	   m.sampled_at>=? AS measured,
	   (g.observed_present=1 AND (g.desired_present=0 OR g.linked=0)) OR EXISTS (
	      SELECT 1 FROM singbox_grant_meters tail WHERE tail.grant_id=g.id AND tail.retired=1 AND tail.settled=0) AS withdrawing
	 FROM shared_user_services svc
	 LEFT JOIN shared_user_grants g ON g.engine_id=svc.engine_id AND g.service_id=svc.service_id
	 LEFT JOIN singbox_grant_meters m ON m.grant_id=g.id AND m.active=1 AND m.credential_version=g.credential_version AND m.intent_version=g.version AND m.base_revision=?
	 WHERE svc.engine_id=?
	)
	SELECT service_id, count(CASE WHEN wanted AND applied AND measured THEN 1 END),
	 count(CASE WHEN wanted AND NOT applied THEN 1 END),
	 count(CASE WHEN wanted AND applied AND NOT coalesce(measured,false) THEN 1 END),
	 count(CASE WHEN withdrawing THEN 1 END) FROM grant_state GROUP BY service_id`,
		engine.ObservedRevision, at(time.Now().Add(-quotaMeterMaxAge)), engine.ObservedRevision, engine.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	engine.SharedGrants = make(map[string]proxy.SharedGrantCount)
	for rows.Next() {
		var service string
		var count proxy.SharedGrantCount
		if err := rows.Scan(&service, &count.Confirmed, &count.Pending, &count.MeterPending, &count.WithdrawPending); err != nil {
			return err
		}
		engine.SharedGrants[service] = count
	}
	return rows.Err()
}

func (s *Store) SaveEngineDraft(ctx context.Context, actor, id string, d proxy.Draft) (proxy.Draft, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return proxy.Draft{}, err
	}
	defer tx.Rollback()
	// Acquire the SQLite writer before reading reservations or the CAS version.
	if _, err = tx.ExecContext(ctx, `UPDATE engines SET id=id WHERE id=?`, id); err != nil {
		return proxy.Draft{}, err
	}
	e, err := scanEngine(tx.QueryRowContext(ctx, `SELECT `+engineColumns+` FROM engines e LEFT JOIN engine_drafts d ON d.engine_id=e.id WHERE e.id=?`, id))
	if err != nil {
		return proxy.Draft{}, err
	}
	if err = engineAccess(ctx, tx, actor, e.NodeID, true); err != nil {
		return proxy.Draft{}, err
	}
	if e.ReenrollmentCheck != "" || e.Ownership != "managed" || e.Status == "not_installed" || e.Version == "" || d.Version != e.Draft.Version {
		return proxy.Draft{}, proxy.ErrConflict
	}
	var uninstalling bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM engine_operations WHERE engine_id=? AND operation='engine.uninstall' AND active=1)`, id).Scan(&uninstalling); err != nil {
		return proxy.Draft{}, err
	}
	if uninstalling {
		return proxy.Draft{}, proxy.ErrConflict
	}
	// Older editors omit the mode. Only an explicit dual_stack may clear a restriction.
	if d.OutboundIPMode == "" {
		d.OutboundIPMode = e.Draft.OutboundIPMode
	}
	for i, service := range d.Services {
		if service.PresetID == "" {
			continue
		}
		p, err := scanPreset(tx.QueryRowContext(ctx, `SELECT id,config_json,created_at FROM protocol_presets WHERE id=?`, service.PresetID))
		if err != nil {
			return proxy.Draft{}, err
		}
		if proxy.PresetReferenceIssue(e.Name, p.Config) != "" {
			return proxy.Draft{}, proxy.ErrPresetUnsupported
		}
		if err = proxy.ValidatePresetCertificate(p.Config, service); err != nil {
			return proxy.Draft{}, err
		}
		d.Services[i] = proxy.ResolvePreset(service, p.Config)
	}
	for _, svc := range d.Services {
		if svc.CertificateSource == "panel" && !svc.PendingDelete {
			if err := validateDraftCertificate(ctx, tx, e, svc); err != nil {
				return proxy.Draft{}, err
			}
		}
		if !svc.PendingDelete && svc.Protocol == "udp" && !e.RealmUDPCapable {
			return proxy.Draft{}, proxy.ErrRealmUDPUnavailable
		}
		if !svc.PendingDelete && v1.IsPlainProxyInbound(svc.Protocol) && !e.SupportsPlainProxyInbound(svc.Protocol) {
			return proxy.Draft{}, proxy.ErrPlainProxyInboundUnavailable
		}
		if (svc.Masquerade != "" || svc.Obfs != "") && !svc.PendingDelete && !e.Hysteria2OptionsCapable {
			return proxy.Draft{}, proxy.ErrHysteria2OptionsUnavailable
		}
		if svc.HoppingPorts != "" && !svc.PendingDelete && !e.HoppingCapable {
			return proxy.Draft{}, proxy.ErrHoppingUnavailable
		}
		if !svc.PendingDelete && (svc.Protocol == "hysteria2" && !e.Hysteria2Capable || svc.Protocol == "tuic" && !e.TUICCapable) {
			return proxy.Draft{}, proxy.ErrQUICUnavailable
		}
	}
	if e.Name == "realm" {
		if err = protectRelayRules(ctx, tx, id, d); err != nil {
			return proxy.Draft{}, err
		}
	}
	if err = proxy.ValidateDraft(e.Name, d); err != nil {
		return proxy.Draft{}, err
	}
	if d.OutboundIPMode == v1.OutboundIPv4Only && !e.OutboundIPModeCapable {
		return proxy.Draft{}, proxy.ErrOutboundIPModeUnavailable
	}
	d.OutboundIPMode = canonicalOutboundIPMode(d.OutboundIPMode)
	if err = s.lockPublicEndpoints(ctx, tx, d.Services); err != nil {
		return proxy.Draft{}, err
	}
	if err = protectRelayPublicEndpoints(ctx, tx, id, d); err != nil {
		return proxy.Draft{}, err
	}
	if err = checkUDPPublicEndpoints(ctx, tx, id, d); err != nil {
		return proxy.Draft{}, err
	}
	if err = checkHoppingPorts(ctx, tx, e.NodeID, id, d.Services, nil); err != nil {
		return proxy.Draft{}, err
	}
	if err = recordSharedModes(ctx, tx, actor, e, d); err != nil {
		return proxy.Draft{}, err
	}
	if d.Routing != nil {
		command := v1.EngineCommand{Name: e.Name}
		for _, service := range d.Services {
			if !service.PendingDelete {
				command.Services = append(command.Services, &v1.EngineService{ID: service.ID})
			}
		}
		if err = s.resolveOutbounds(ctx, tx, d, &command); err != nil {
			return proxy.Draft{}, err
		}
		if command.ValidateRouting("engine.apply") != nil {
			return proxy.Draft{}, proxy.ErrInvalid
		}
	}
	// Preserve listeners that are still applied or captured by an in-flight snapshot.
	reserved := append([]proxy.Service{}, d.Services...)
	snapshots, err := tx.QueryContext(ctx, `SELECT public_snapshot FROM engine_operations o JOIN tasks t ON t.id=o.task_id WHERE o.engine_id=? AND o.operation='engine.apply' AND `+currentInstallationOperation+` AND NOT `+supersededHoppingSnapshot+` AND NOT EXISTS(SELECT 1 FROM subscription_restore_engines r WHERE r.engine_id=o.engine_id AND r.state='matched' AND o.revision<=r.observed_revision) AND (o.active=1 OR o.revision>(SELECT observed_revision FROM engines WHERE id=o.engine_id) OR o.revision=(SELECT max(p.revision) FROM engine_operations p JOIN tasks pt ON pt.id=p.task_id WHERE p.engine_id=? AND p.operation='engine.apply' AND pt.state='succeeded')) UNION ALL SELECT public_snapshot FROM engine_targets WHERE engine_id=?`, id, id, id)
	if err != nil {
		return proxy.Draft{}, err
	}
	protected := []proxy.Service{}
	for snapshots.Next() {
		var raw string
		if err = snapshots.Scan(&raw); err != nil {
			break
		}
		var prior proxy.Draft
		if err = json.Unmarshal([]byte(raw), &prior); err != nil {
			break
		}
		for _, service := range prior.Services {
			if !service.PendingDelete {
				protected = append(protected, service)
			}
		}
	}
	if err == nil {
		err = snapshots.Err()
	}
	snapshots.Close()
	if err != nil {
		return proxy.Draft{}, err
	}
	for _, old := range protected {
		present := false
		for _, next := range d.Services {
			if next.ID == old.ID {
				present = true
			} else if v1.InboundNetwork(next.Protocol) == v1.InboundNetwork(old.Protocol) && proxy.PortsConflict(next.ListenHost, next.ListenPort, old.ListenHost, old.ListenPort) {
				return proxy.Draft{}, proxy.ErrConflict
			}
		}
		if !present {
			return proxy.Draft{}, proxy.ErrConflict
		}
		reserved = append(reserved, old)
	}
	rows, err := tx.QueryContext(ctx, `SELECT listen_host,listen_port,network FROM engine_port_reservations WHERE node_id=? AND engine_id!=?`, e.NodeID, id)
	if err != nil {
		return proxy.Draft{}, err
	}
	conflict := false
	for rows.Next() {
		var host string
		var port int
		var network string
		if err = rows.Scan(&host, &port, &network); err != nil {
			break
		}
		for _, v := range d.Services {
			if network == v1.InboundNetwork(v.Protocol) && proxy.PortsConflict(host, port, v.ListenHost, v.ListenPort) {
				conflict = true
			}
		}
	}
	if err == nil {
		err = rows.Err()
	}
	rows.Close()
	if err != nil {
		return proxy.Draft{}, err
	}
	if conflict {
		return proxy.Draft{}, proxy.ErrConflict
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM engine_port_reservations WHERE engine_id=?`, id); err != nil {
		return proxy.Draft{}, err
	}
	for _, v := range reserved {
		if _, err = tx.ExecContext(ctx, `INSERT INTO engine_port_reservations(node_id,engine_id,service_id,listen_host,listen_port,network) VALUES(?,?,?,?,?,?) ON CONFLICT DO NOTHING`, e.NodeID, id, v.ID, v.ListenHost, v.ListenPort, v1.InboundNetwork(v.Protocol)); err != nil {
			return proxy.Draft{}, err
		}
	}
	if err = reserveHopping(ctx, tx, e.NodeID, id, reserved); err != nil {
		return proxy.Draft{}, err
	}
	if d.Services == nil {
		d.Services = []proxy.Service{}
	}
	raw, err := json.Marshal(d.Services)
	if err != nil {
		return proxy.Draft{}, err
	}
	routingRaw, err := json.Marshal(d.Routing)
	if err != nil {
		return proxy.Draft{}, err
	}
	d.Version++
	d.UpdatedBy = actor
	d.UpdatedAt = now()
	if _, err = tx.ExecContext(ctx, `INSERT INTO engine_drafts(engine_id,version,services_json,updated_by,updated_at,routing_json,outbound_ip_mode) VALUES(?,?,?,?,?,?,?) ON CONFLICT(engine_id) DO UPDATE SET version=excluded.version,services_json=excluded.services_json,updated_by=excluded.updated_by,updated_at=excluded.updated_at,routing_json=excluded.routing_json,outbound_ip_mode=excluded.outbound_ip_mode`, id, d.Version, string(raw), actor, d.UpdatedAt, string(routingRaw), d.OutboundIPMode); err != nil {
		return proxy.Draft{}, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE subscription_restore_engines SET draft_needs_review=0 WHERE engine_id=? AND state='matched'`, id); err != nil {
		return proxy.Draft{}, err
	}
	if err = audit(ctx, tx, actor, "engine.draft.save", "engine", id); err != nil {
		return proxy.Draft{}, err
	}
	if err = s.commitChanges(tx, realtime.Change{Kind: "node", NodeID: e.NodeID}, realtime.Change{Kind: "engines", NodeID: e.NodeID, EngineID: e.ID}); err != nil {
		return proxy.Draft{}, err
	}
	return d, nil
}

type EngineGrant = proxy.Grant

func (s *Store) SetEngineGrant(ctx context.Context, actor, node string, g EngineGrant) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = activeAdmin(ctx, tx, actor); err != nil {
		return err
	}
	var role string
	err = tx.QueryRowContext(ctx, `SELECT role FROM users WHERE id=? AND disabled=0 AND EXISTS(SELECT 1 FROM nodes WHERE id=?)`, g.UserID, node).Scan(&role)
	if errors.Is(err, sql.ErrNoRows) {
		return auth.ErrNotFound
	}
	if err != nil {
		return err
	}
	if role != "operator" && role != "viewer" || role == "viewer" && g.CanManage {
		return auth.ErrInvalid
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO engine_node_grants(user_id,node_id,can_manage,can_export) VALUES(?,?,?,?) ON CONFLICT(user_id,node_id) DO UPDATE SET can_manage=excluded.can_manage,can_export=excluded.can_export`, g.UserID, node, g.CanManage, g.CanExport); err != nil {
		return err
	}
	if err = s.syncMemberGrants(ctx, tx); err != nil {
		return err
	}
	if err = audit(ctx, tx, actor, "engine.access.grant", "node", node, map[string]any{"user_id": g.UserID, "can_manage": g.CanManage, "can_export": g.CanExport}); err != nil {
		return err
	}
	return s.commitChanges(tx, realtime.Change{Kind: "access", UserID: g.UserID}, realtime.Change{Kind: "engines", NodeID: node})
}
