package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/vioira/viorka/internal/agentupdate"
	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/inventory"
	"github.com/vioira/viorka/internal/monitoring"
	"github.com/vioira/viorka/internal/realtime"
	v1 "github.com/vioira/viorka/protocol/v1"
)

const nodeSelect = `SELECT id,name,domain,kind,state,coalesce(last_seen_at,''),coalesce(os,''),
  coalesce(arch,''),coalesce(agent_version,''),coalesce(inventory_json,''),
  geo_country_code,geo_subdivision,geo_city,origin_migration,uptime_seconds,uptime_sampled_at,
  billing_revision,price_minor,coalesce(currency,''),period_months,rental_expires_at,observed_cpu_cores,certificate_capable,singbox_users_capable,
  CASE WHEN state='online' AND agent_management_connected=1 THEN engine_capable END,
  CASE WHEN state='online' AND agent_management_connected=1 AND engine_capable=1 THEN engine_profile ELSE '' END,
  CASE WHEN coalesce(os,'')!='linux' OR engine_capable=0 OR engine_recovery_capable=0 THEN 'unsupported'
    WHEN state!='online' OR agent_management_connected=0 THEN 'disconnected' ELSE 'ready' END FROM nodes`

func scanNode(row interface{ Scan(...any) error }) (inventory.Node, error) {
	var n inventory.Node
	var raw string
	var minor *int64
	err := row.Scan(&n.ID, &n.Name, &n.Domain, &n.Kind, &n.State, &n.LastSeenAt, &n.OS, &n.Arch, &n.AgentVersion, &raw,
		&n.Location.CountryCode, &n.Location.Subdivision, &n.Location.City, &n.OriginMigration,
		&n.UptimeSeconds, &n.UptimeSampledAt, &n.Billing.Revision, &minor, &n.Billing.Currency, &n.Billing.PeriodMonths, &n.Billing.ExpiresAt, &n.CPUCores, &n.CertificateCapable, &n.SingboxUsersCapable, &n.EngineCapable, &n.EngineProfile, &n.RecoveryState)
	if err == nil {
		n.Billing.SetMinorUnits(minor)
		if raw != "" {
			err = json.Unmarshal([]byte(raw), &n.Inventory)
		}
	}
	return n, err
}

func (s *Store) Nodes(ctx context.Context, limit, offset int) ([]inventory.Node, int, error) {
	tx, err := s.reader().BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return nil, 0, err
	}
	defer tx.Rollback()
	var total int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM nodes`).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := tx.QueryContext(ctx, nodeSelect+` ORDER BY id LIMIT ? OFFSET ?`, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	items := []inventory.Node{}
	for rows.Next() {
		n, err := scanNode(rows)
		if err != nil {
			return nil, 0, err
		}
		items = append(items, n)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	if err := rows.Close(); err != nil {
		return nil, 0, err
	}
	if err := tx.Commit(); err != nil {
		return nil, 0, err
	}
	return items, total, s.loadNodeCategories(ctx, items)
}

// NodeOptions uses the same viewer scope and ordering as Nodes, without loading
// inventory, engine access, categories or telemetry for a picker.
func (s *Store) NodeOptions(ctx context.Context, query string, limit, offset int) (inventory.NodeOptions, error) {
	page := inventory.NodeOptions{Items: []inventory.NodeOption{}}
	if !validSubscriptionSearch(query) || limit < 1 || limit > 20 || offset < 0 {
		return page, auth.ErrInvalid
	}
	from := " FROM nodes"
	var args []any
	if query = strings.TrimSpace(query); query != "" {
		// Let the database fold both sides. SQLite lower() only folds ASCII.
		term := "%" + strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(query) + "%"
		from += " WHERE lower(id) LIKE lower(?) ESCAPE '!' OR lower(name) LIKE lower(?) ESCAPE '!'"
		args = []any{term, term}
	}
	tx, err := s.reader().BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return page, err
	}
	defer tx.Rollback()
	if err = tx.QueryRowContext(ctx, "SELECT count(*)"+from, args...).Scan(&page.Total); err != nil {
		return page, err
	}
	rows, err := tx.QueryContext(ctx, "SELECT id,name"+from+" ORDER BY id LIMIT ? OFFSET ?", append(args, limit, offset)...)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	for rows.Next() {
		var item inventory.NodeOption
		if err = rows.Scan(&item.ID, &item.Name); err != nil {
			return page, err
		}
		page.Items = append(page.Items, item)
	}
	if err = rows.Err(); err != nil {
		return page, err
	}
	return page, tx.Commit()
}

// MetricNodeStates selects management state for the nodes visible to the client.
func (s *Store) MetricNodeStates(ctx context.Context, ids []string) ([]inventory.NodeState, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	if len(ids) > monitoring.MaxNodes {
		return nil, auth.ErrInvalid
	}
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	rows, err := s.db.QueryContext(ctx, "SELECT id,state FROM nodes WHERE id IN ("+placeholders(len(ids))+") ORDER BY id", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []inventory.NodeState
	for rows.Next() {
		var n inventory.NodeState
		if err := rows.Scan(&n.ID, &n.State); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

func (s *Store) Online(ctx context.Context, node string, h v1.Hello) error {
	supportsOrigin := slices.Contains(h.Capabilities, v1.OriginMigrationCapability)
	canUpdate := agentupdate.Supported(h)
	engineCapable := h.OS == "linux" && (h.Arch == "amd64" || h.Arch == "arm64") && slices.Contains(h.Capabilities, v1.EngineCapability)
	profile, err := sessionEngineProfile(h.Capabilities)
	if err != nil {
		return err
	}
	if !engineCapable {
		profile = ""
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	certificates := v1.SupportsCertificateManagement(h)
	hy2Options := engineCapable && certificates && slices.Contains(h.Capabilities, v1.Hysteria2Capability) && slices.Contains(h.Capabilities, v1.Hysteria2OptionsCapability)
	outboundIPMode := engineCapable && slices.Contains(h.Capabilities, v1.EngineOutboundIPModeCapability)
	singboxAdmission := engineCapable && (profile == "" || profile == "sing-box") && slices.Contains(h.Capabilities, v1.EngineSingboxAdmissionCapability)
	// A capability change or pending re-enrollment may affect an open engine
	// editor even if no task will be dispatched after this hello.
	var enginesChanged bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM engines e JOIN nodes n ON n.id=e.node_id
		LEFT JOIN subscription_restore_engines r ON r.engine_id=e.id
		WHERE e.node_id=? AND (n.engine_profile!=? OR n.engine_capable!=? OR n.singbox_admission_capable!=? OR (r.reason!='restore' AND r.state='pending') OR
		(e.name IN ('sing-box','xray') AND (n.outbound_ip_mode_capable!=? OR n.hysteria2_options_capable!=?))))`, node, profile, engineCapable, singboxAdmission, outboundIPMode, hy2Options).Scan(&enginesChanged); err != nil {
		return err
	}
	// Finish the outage in this transaction before the hello clears its timers.
	changed, err := s.recoverOfflineRules(ctx, tx, node, time.Now())
	if err != nil {
		return err
	}
	r, err := tx.ExecContext(ctx, `UPDATE nodes SET engine_profile=?,engine_download_proxy_capable=?,engine_musl=?,relay_admission_capable=?,singbox_admission_capable=?,shared_users_capable=?,singbox_users_capable=?,state='online',agent_management_connected=1,outage_since=NULL,offline_alert_since=NULL,last_seen_at=?,os=?,arch=?,agent_version=?,agent_update_capable=?,agent_update_delivery=?,engine_capable=?,outbound_ip_mode_capable=?,ss_outbound_capable=?,ss_inbound_capable=?,hysteria2_capable=?,hysteria2_options_capable=?,hopping_capable=?,tuic_capable=?,socks5_capable=?,http_capable=?,certificate_capable=?,relay_probe_capable=?,realm_udp_capable=?,engine_recovery_capable=?,origin_capable=?,
 origin_migration=CASE WHEN origin_migration='' THEN '' WHEN ?=0 THEN 'upgrade_required'
 WHEN origin_migration='upgrade_required' THEN 'pending' ELSE origin_migration END WHERE id=? AND state!='disabled'`, profile, engineCapable && slices.Contains(h.Capabilities, v1.EngineDownloadProxyCapability), engineCapable && slices.Contains(h.Capabilities, v1.EngineMuslCapability), engineCapable && slices.Contains(h.Capabilities, v1.EngineRelayAdmissionCapability), singboxAdmission, engineCapable && slices.Contains(h.Capabilities, v1.EngineUserCapability), engineCapable && slices.Contains(h.Capabilities, v1.EngineSingboxUserCapability), now(), h.OS, h.Arch, h.AgentVersion, canUpdate, canUpdate && slices.Contains(h.Capabilities, v1.UpdateDeliveryCapability), engineCapable, outboundIPMode, slices.Contains(h.Capabilities, v1.ShadowsocksOutboundCapability), slices.Contains(h.Capabilities, v1.ShadowsocksInboundCapability), slices.Contains(h.Capabilities, v1.Hysteria2Capability), hy2Options, engineCapable && slices.Contains(h.Capabilities, v1.Hysteria2HoppingCapability), slices.Contains(h.Capabilities, v1.TUICCapability), slices.Contains(h.Capabilities, v1.SOCKS5InboundCapability), slices.Contains(h.Capabilities, v1.HTTPInboundCapability), certificates, slices.Contains(h.Capabilities, v1.RelayProbeCapability), slices.Contains(h.Capabilities, v1.RealmUDPCapability), slices.Contains(h.Capabilities, v1.EngineRecoveryCapability), supportsOrigin, supportsOrigin, node)
	if err != nil {
		return err
	}
	n, _ := r.RowsAffected()
	if n != 1 {
		return auth.ErrUnauthorized
	}
	// A reconnecting worker can immediately reconcile the immutable update
	// receipt. Re-delivery preserves the original attempt and deadline.
	if _, err = tx.ExecContext(ctx, `UPDATE tasks SET lease_until=NULL WHERE node_id=? AND task_type='agent.update' AND state IN ('dispatched','accepted')`, node); err != nil {
		return err
	}
	// Recheck persisted deny lists on reconnect, even if the process never changed.
	if _, err = tx.ExecContext(ctx, `UPDATE tasks SET lease_until=? WHERE node_id=? AND task_type=? AND state IN ('accepted','dispatched')`, now(), node, v1.EngineSingboxAdmissionOperation); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE singbox_admission SET phase='inspect',next_check='' WHERE engine_id IN (SELECT id FROM engines WHERE node_id=?)
 AND (phase!='confirmed' OR EXISTS(SELECT 1 FROM singbox_admission_blocks b WHERE b.engine_id=singbox_admission.engine_id))`, node); err != nil {
		return err
	}
	// A new session rechecks the live identities and their meter before export.
	// An identical sing-box batch proves the current configuration without a restart.
	if _, err = tx.ExecContext(ctx, `UPDATE shared_user_grants SET observed_revision=0,next_check='' WHERE engine_id IN (SELECT id FROM engines WHERE node_id=?) AND (linked=1 OR observed_present=1)`, node); err != nil {
		return err
	}
	// Reconnects fence an interrupted certificate mutation. The current
	// authenticated Agent must report its actual files and published services.
	if _, err = tx.ExecContext(ctx, `UPDATE tasks SET lease_until=? WHERE node_id=? AND task_type IN ('certificate.sync','certificate.inspect') AND state IN ('dispatched','accepted')`, now(), node); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE tasks SET state='cancelled',updated_at=? WHERE node_id=? AND task_type='certificate.sync' AND state='queued'`, now(), node); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE certificate_deployments SET state=CASE WHEN state='restore_pending' THEN state ELSE 'unknown' END,staged_version=0,next_retry_at='',attempts=0,updated_at=? WHERE node_id=? AND active_task_id=''`, now(), node); err != nil {
		return err
	}
	changes := []realtime.Change{{Kind: "node", NodeID: node}}
	blocksChanged, err := updateEngineBlocks(ctx, tx, node)
	if err != nil {
		return err
	}
	if blocksChanged {
		changes = append(changes, realtime.Change{Kind: "tasks", NodeID: node})
	}
	if enginesChanged || blocksChanged {
		changes = append(changes, realtime.Change{Kind: "engines", NodeID: node})
	}
	return s.commitAlertEvents(tx, changed, changes...)
}
func (s *Store) Heartbeat(ctx context.Context, node string) error {
	r, err := s.db.ExecContext(ctx, `UPDATE nodes SET last_seen_at=? WHERE id=? AND state='online'`, now(), node)
	if err != nil {
		return err
	}
	n, _ := r.RowsAffected()
	if n != 1 {
		return auth.ErrUnauthorized
	}
	// Heartbeats persist liveness only. Actual state changes publish node events.
	return nil
}

// AgentStopped also covers VPS shutdown. The stop frame bypasses the heartbeat
// timeout, but the normal offline window still applies.
func (s *Store) AgentStopped(ctx context.Context, node string) error {
	return s.Offline(ctx, node)
}

func (s *Store) Offline(ctx context.Context, node string) error {
	since := now()
	result, err := s.db.ExecContext(ctx, `UPDATE nodes SET state='offline',outage_since=?,offline_alert_since=CASE WHEN (SELECT offline_alert_minutes FROM system_settings WHERE id=1)>0 THEN ? END WHERE id=? AND state='online'`, since, since, node)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n > 0 {
		s.events.Publish(realtime.Change{Kind: "node", NodeID: node})
	}
	return err
}
func (s *Store) Recover(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = settleFailedEngineTasks(ctx, tx, ""); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE nodes SET agent_management_connected=0,engine_profile='' WHERE agent_management_connected=1 OR engine_profile!=''`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE tasks SET last_error=NULL WHERE state='queued' AND last_error IN ('engine_profile_mismatch','engine_unavailable')`); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	return s.ExpireOffline(ctx, time.Now())
}

func (s *Store) Node(ctx context.Context, id string) (inventory.Node, error) {
	n, err := scanNode(s.db.QueryRowContext(ctx, nodeSelect+` WHERE id=?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return n, auth.ErrNotFound
	}
	if err != nil {
		return n, err
	}
	nodes := []inventory.Node{n}
	err = s.loadNodeCategories(ctx, nodes)
	return nodes[0], err
}

const nodeUnfinishedTasks = `SELECT EXISTS(SELECT 1 FROM tasks WHERE node_id=? AND state IN ('queued','dispatched','accepted','running'))`

func (s *Store) NodeHasUnfinishedTasks(ctx context.Context, node string) (bool, error) {
	var busy bool
	err := s.db.QueryRowContext(ctx, nodeUnfinishedTasks, node).Scan(&busy)
	return busy, err
}

// DeleteNode removes Panel records only, after the usual dependency checks.
func (s *Store) DeleteNode(ctx context.Context, actor, id string) error {
	return s.deleteNodes(ctx, actor, []string{id}, false)
}

// RetireOfflineNodes discards Panel-side services and outstanding tasks without
// claiming a remote result. Mutually dependent relay nodes must be retired in
// one transaction. The caller holds the disconnected-node gates until commit.
func (s *Store) RetireOfflineNodes(ctx context.Context, actor string, ids []string) error {
	return s.deleteNodes(ctx, actor, ids, true)
}

func checkNodeDependencies(ctx context.Context, tx *sql.Tx, id string) error {
	var busy, referenced bool
	if err := tx.QueryRowContext(ctx, nodeUnfinishedTasks, id).Scan(&busy); err != nil {
		return err
	}
	if busy {
		return inventory.ErrNodeBusy
	}
	if err := tx.QueryRowContext(ctx, `SELECT
		EXISTS(SELECT 1 FROM engines WHERE node_id=? AND ownership!='managed') OR
		EXISTS(SELECT 1 FROM config_revisions WHERE node_id=? AND resource_kind!='engine') OR
		EXISTS(SELECT 1 FROM (`+relayBillingPaths+`) p JOIN relay_routes r ON r.id=p.id
		    JOIN engines e ON e.id=r.engine_id OR e.id=p.engine_id WHERE e.node_id=?)`, id, id, id).Scan(&referenced); err != nil {
		return err
	}
	if referenced {
		return inventory.ErrNodeReferenced
	}
	return nil
}

func (s *Store) deleteNodes(ctx context.Context, actor string, ids []string, retireOffline bool) error {
	if len(ids) == 0 {
		return auth.ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Serialize the state and dependency checks with reconnects and task creation.
	nodeArgs := make([]any, len(ids))
	for i, id := range ids {
		nodeArgs[i] = id
		var state string
		var connected bool
		err = tx.QueryRowContext(ctx, `UPDATE nodes SET state=state WHERE id=? RETURNING state,agent_management_connected`, id).Scan(&state, &connected)
		if errors.Is(err, sql.ErrNoRows) {
			return auth.ErrNotFound
		}
		if err != nil {
			return err
		}
		if retireOffline && (connected || state != "offline" && state != "disabled") {
			return inventory.ErrNodeConnected
		}
	}
	if retireOffline {
		if err = activeAdmin(ctx, tx, actor); err != nil {
			return err
		}
		if err = detachRetiredRelays(ctx, tx, nodeArgs); err != nil {
			return err
		}
	} else if err = checkNodeDependencies(ctx, tx, ids[0]); err != nil {
		return err
	}
	if err = removeNodeSubscriptionLinks(ctx, tx, nodeArgs); err != nil {
		return err
	}

	changes := []realtime.Change{{Kind: "notifications"}, {Kind: "tasks"}}
	var alertChanged bool
	for _, id := range ids {
		changed, err := s.deleteNodeRecords(ctx, tx, actor, id, retireOffline)
		if err != nil {
			return err
		}
		alertChanged = alertChanged || changed
		changes = append(changes, realtime.Change{Kind: "nodes", NodeID: id, AgentSessionChanged: true})
		changes = append(changes, realtime.Change{Kind: "engines", NodeID: id})
	}
	if retireOffline {
		changes = append(changes, certChanged(""))
	}
	if alertChanged {
		changes = append(changes, realtime.Change{Kind: "settings"}, realtime.Change{Kind: "alert.delivery"})
	}
	return s.commitChanges(tx, changes...)
}

func removeNodeSubscriptionLinks(ctx context.Context, tx *sql.Tx, nodeArgs []any) error {
	// Advance each affected subscription once, even when several of its
	// services or relay entries are removed together. Keep other assignments intact.
	where := ` WHERE node_id IN (` + placeholders(len(nodeArgs)) + `)`
	if _, err := tx.ExecContext(ctx, `UPDATE subscriptions SET version=version+1,updated_at=?
		WHERE id IN (SELECT subscription_id FROM subscription_service_links`+where+`)`, append([]any{now()}, nodeArgs...)...); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM subscription_service_links`+where, nodeArgs...)
	return err
}

func detachRetiredRelays(ctx context.Context, tx *sql.Tx, args []any) error {
	engines := `SELECT id FROM engines WHERE node_id IN (` + placeholders(len(args)) + `)`
	// Remove only the selected entries' publications before deleting their tasks.
	// An outside entry's draft, target or last working path blocks the whole group.
	if _, err := tx.ExecContext(ctx, `DELETE FROM relay_routes WHERE engine_id IN (`+engines+`)`, args...); err != nil {
		return err
	}
	var landing bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM (`+relayBillingPaths+`) p WHERE p.engine_id IN (`+engines+`))`, args...).Scan(&landing); err != nil {
		return err
	}
	if landing {
		return inventory.ErrNodeRelayLanding
	}
	return nil
}

func (s *Store) deleteNodeRecords(ctx context.Context, tx *sql.Tx, actor, id string, retireOffline bool) (bool, error) {
	if err := s.archiveEngineMetadata(ctx, tx, id); err != nil {
		return false, err
	}
	// Remove operation references before the node cascades its managed engines.
	if _, err := tx.ExecContext(ctx, `DELETE FROM engine_operations WHERE engine_id IN (SELECT id FROM engines WHERE node_id=?)`, id); err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE status_publication SET revision=revision+1 WHERE id=1 AND EXISTS(SELECT 1 FROM status_nodes WHERE node_id=?)`, id); err != nil {
		return false, err
	}
	alertChanged, err := removeAlertNode(ctx, tx, id)
	if err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM nodes WHERE id=?`, id); err != nil {
		return false, err
	}
	if retireOffline {
		err = audit(ctx, tx, actor, "node.retire_offline", "node", id)
	} else {
		err = audit(ctx, tx, actor, "node.delete", "node", id)
	}
	return alertChanged, err
}

// SaveInventory persists the latest observation, including unavailable fields.
func (s *Store) SaveInventory(ctx context.Context, node string, v v1.NodeInventory) error {
	if err := v.Validate(time.Now()); err != nil {
		return err
	}
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, `UPDATE nodes SET inventory_json=json_set(?,'$.sampled_at',?) WHERE id=? AND state='online' AND (inventory_json IS NULL OR json_extract(inventory_json,'$.sampled_at')<?)`, string(b), at(v.SampledAt), node, at(v.SampledAt))
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return auth.ErrConflict
	}
	addresses := []monitoring.AddressSnapshot{
		{Family: 4, Address: v.PublicIpv4, SampledAt: v.SampledAt.UnixMilli(), Unavailable: v.PublicIpv4 == ""},
		{Family: 6, Address: v.PublicIpv6, SampledAt: v.SampledAt.UnixMilli(), Unavailable: v.PublicIpv6 == ""},
	}
	if _, err = savePublicAddresses(ctx, tx, node, addresses); err != nil {
		return err
	}
	return s.commitChanges(tx, realtime.Change{Kind: "node", NodeID: node})
}

// EngineSummaries reads only public labels, with the same node grants as Engines.
func (s *Store) EngineSummaries(ctx context.Context, actor string, ids []string) (map[string][]inventory.EngineSummary, error) {
	result := map[string][]inventory.EngineSummary{}
	if len(ids) == 0 {
		return result, nil
	}
	args := []any{actor}
	for _, id := range ids {
		args = append(args, id)
	}
	rows, err := s.db.QueryContext(ctx, `SELECT n.id,e.name,e.version,EXISTS(SELECT 1 FROM subscription_restore_engines r WHERE r.engine_id=e.id AND r.reason!='restore' AND r.state='pending') FROM nodes n
 JOIN users u ON u.id=? AND u.disabled=0
 LEFT JOIN engines e ON e.node_id=n.id AND e.status!='not_installed'
 WHERE n.id IN (`+strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")+`)
 AND (u.role='admin' OR EXISTS(SELECT 1 FROM engine_node_grants g WHERE g.user_id=u.id AND g.node_id=n.id))
 ORDER BY n.id,e.name`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var name, version sql.NullString
		var pending bool
		if err := rows.Scan(&id, &name, &version, &pending); err != nil {
			return nil, err
		}
		if result[id] == nil {
			result[id] = []inventory.EngineSummary{}
		}
		if name.Valid {
			result[id] = append(result[id], inventory.EngineSummary{Name: name.String, Version: version.String, VerificationPending: pending})
		}
	}
	return result, rows.Err()
}

func (s *Store) OriginRefreshNeeded(ctx context.Context, node, sessionHash string) (bool, error) {
	var needed bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(
 SELECT 1 FROM agent_sessions a JOIN system_settings s ON s.id=1
 WHERE a.node_id=? AND a.token_hash=? AND a.signed_origin<>s.public_origin)`, node, sessionHash).Scan(&needed)
	return needed, err
}
func (s *Store) ConfirmOrigin(ctx context.Context, node, sessionHash, origin string) error {
	result, err := s.db.ExecContext(ctx, `UPDATE nodes SET origin_migration='confirmed' WHERE id=? AND state='online' AND origin_migration='pending' AND EXISTS(
 SELECT 1 FROM agent_sessions a JOIN system_settings s ON s.public_origin=a.signed_origin AND s.id=1
 JOIN agent_credentials c ON c.node_id=a.node_id WHERE a.node_id=nodes.id AND a.token_hash=?
 AND a.expires_at>? AND c.status='active' AND a.signed_origin=?)`, node, sessionHash, now(), origin)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err == nil && count > 0 {
		s.events.Publish(realtime.Change{Kind: "node", NodeID: node})
	}
	return err
}

func (s *Store) KnownCPUCores(ctx context.Context, node string) (uint64, error) {
	var n uint64
	err := s.db.QueryRowContext(ctx, "SELECT COALESCE(observed_cpu_cores,0) FROM nodes WHERE id=?", node).Scan(&n)
	return n, err
}

func (s *Store) SaveCPUCores(ctx context.Context, node string, cores uint64) error {
	if cores < 1 || cores > 65536 {
		return errors.New("invalid observed CPU count")
	}
	result, err := s.db.ExecContext(ctx, "UPDATE nodes SET observed_cpu_cores=? WHERE id=? AND COALESCE(observed_cpu_cores,0)<>?", cores, node, cores)
	if err != nil {
		return err
	}
	changed, err := result.RowsAffected()
	if err == nil && changed > 0 {
		s.Events().Publish(realtime.Change{Kind: "node", NodeID: node})
	}
	return err
}
