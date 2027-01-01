package storage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/proxy"
	"github.com/vioira/viorka/internal/realtime"
	v1 "github.com/vioira/viorka/protocol/v1"
)

type engineSessionCapabilities struct {
	engineProfile                       string
	singboxAdmission                    bool
	musl, downloadProxy, outboundIPMode bool

	ssOutbound, relayProbe, ssInbound, hysteria2, hysteria2Options, hopping, tuic, socks5, http, certificates, realmUDP, sharedUsers, singboxUsers, relayAdmission bool
}

func (s *Store) ClaimEngineCapabilities(ctx context.Context, node string, capabilities []string, certificates bool) (*v1.TaskDispatch, error) {
	if !slices.Contains(capabilities, v1.EngineCapability) {
		return nil, nil
	}
	profile, err := sessionEngineProfile(capabilities)
	if err != nil {
		return nil, err
	}
	return s.claimEngine(ctx, node, engineSessionCapabilities{
		engineProfile:    profile,
		downloadProxy:    slices.Contains(capabilities, v1.EngineDownloadProxyCapability),
		musl:             slices.Contains(capabilities, v1.EngineMuslCapability),
		singboxAdmission: (profile == "" || profile == "sing-box") && slices.Contains(capabilities, v1.EngineSingboxAdmissionCapability),
		relayAdmission:   slices.Contains(capabilities, v1.EngineRelayAdmissionCapability),
		sharedUsers:      (profile == "" || profile == "xray") && slices.Contains(capabilities, v1.EngineUserCapability),
		singboxUsers:     (profile == "" || profile == "sing-box") && slices.Contains(capabilities, v1.EngineSingboxUserCapability),
		outboundIPMode:   slices.Contains(capabilities, v1.EngineOutboundIPModeCapability),
		ssOutbound:       slices.Contains(capabilities, v1.ShadowsocksOutboundCapability),
		realmUDP:         slices.Contains(capabilities, v1.RealmUDPCapability),
		relayProbe:       slices.Contains(capabilities, v1.RelayProbeCapability),
		ssInbound:        slices.Contains(capabilities, v1.ShadowsocksInboundCapability),
		hysteria2Options: certificates && slices.Contains(capabilities, v1.Hysteria2Capability) && slices.Contains(capabilities, v1.Hysteria2OptionsCapability),
		hopping:          slices.Contains(capabilities, v1.Hysteria2HoppingCapability),
		hysteria2:        slices.Contains(capabilities, v1.Hysteria2Capability),
		tuic:             slices.Contains(capabilities, v1.TUICCapability),
		socks5:           slices.Contains(capabilities, v1.SOCKS5InboundCapability),
		http:             slices.Contains(capabilities, v1.HTTPInboundCapability),
		certificates:     certificates,
	})
}

// Claims can create work from desired state even when the task queue is empty.
// Match queued or due work conservatively, then repeat the authoritative checks
// under the existing write lock. Quota expiry also advances without an event.
func (s *Store) engineWorkPending(ctx context.Context, node string, caps engineSessionCapabilities) (bool, error) {
	tx, err := s.reader().BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	clock := time.Now()
	stamp := at(clock)
	var pending bool
	err = tx.QueryRowContext(ctx, `WITH local_engines AS (SELECT id,observed_revision,name,singbox_metering FROM engines WHERE node_id=?)
	SELECT EXISTS(SELECT 1 FROM tasks WHERE node_id=? AND task_type LIKE 'engine.%' AND state IN ('queued','dispatched','accepted') AND (lease_until IS NULL OR lease_until<=?))
	OR EXISTS(SELECT 1 FROM local_engines e JOIN engine_targets t ON t.engine_id=e.id WHERE t.revision>e.observed_revision AND t.sync_error='')
	OR EXISTS(SELECT 1 FROM local_engines e JOIN subscription_restore_engines r ON r.engine_id=e.id WHERE r.reason!='restore' AND r.state='pending' AND r.task_id='')
	OR EXISTS(SELECT 1 FROM local_engines e JOIN shared_user_grants g ON g.engine_id=e.id WHERE g.restore_pending=0 AND (
	 (e.name='xray' AND ?=1 AND g.next_check<=? AND (g.linked=1 OR g.observed_present=1 OR g.observed_version!=g.version))
	 OR (e.name='sing-box' AND ?=1 AND e.singbox_metering=1 AND
	    (g.version!=g.observed_version OR g.desired_present!=g.observed_present OR
	     ((g.linked=1 OR g.observed_present=1 OR g.desired_present=1) AND (g.next_check<=? OR g.observed_revision!=e.observed_revision))))))
	OR (?=1 AND EXISTS(SELECT 1 FROM local_engines e JOIN shared_recovery_scans z ON z.engine_id=e.id WHERE z.next_check<=?
	     AND (z.state='scanning' OR z.base_revision!=e.observed_revision OR EXISTS(SELECT 1 FROM shared_recovery_orphans o WHERE o.engine_id=e.id AND o.revoking=1))))
	OR (?=1 AND (EXISTS(SELECT 1 FROM local_engines e JOIN singbox_user_jobs j ON j.engine_id=e.id WHERE j.action='sync' AND j.reconciled=0 AND j.next_check<=?)
	     OR EXISTS(SELECT 1 FROM local_engines e JOIN singbox_grant_meters m ON m.engine_id=e.id WHERE ((m.retired=1 AND m.final=0) OR (m.final=1 AND m.settled=0))
	       AND NOT EXISTS(SELECT 1 FROM singbox_meter_collection c WHERE c.engine_id=e.id AND c.next_check>?))))`,
		node, node, stamp, caps.sharedUsers, stamp, caps.singboxUsers, stamp, caps.sharedUsers, stamp, caps.singboxUsers, stamp, stamp).Scan(&pending)
	if err != nil || pending {
		return pending, err
	}
	if caps.singboxAdmission {
		w, err := s.nextSingboxAdmission(ctx, tx, node, clock)
		if err != nil || w != nil {
			return w != nil, err
		}
	}
	engines, err := quotaMaskEngines(ctx, tx, node)
	if err != nil {
		return false, err
	}
	for _, e := range engines {
		saved, blocked, err := quotaMasksForEngine(ctx, tx, e, clock)
		if err != nil {
			return false, err
		}
		if !maps.Equal(saved, blocked) {
			return true, nil
		}
	}
	return false, nil
}

func (s *Store) claimEngine(ctx context.Context, node string, caps engineSessionCapabilities) (*v1.TaskDispatch, error) {
	if pending, err := s.engineWorkPending(ctx, node, caps); err != nil || !pending {
		return nil, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	// The gateway serializes sessions. Fence claims from a replaced profile
	// before reconciliation can generate work for the wrong engine.
	var profile string
	err = tx.QueryRowContext(ctx, `UPDATE nodes SET state=state WHERE id=? AND state='online' AND agent_management_connected=1 AND engine_capable=1 RETURNING engine_profile`, node).Scan(&profile)
	if errors.Is(err, sql.ErrNoRows) || err == nil && profile != caps.engineProfile {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err = activateRelayWithdrawals(ctx, tx, node); err != nil {
		return nil, err
	}
	checkQueued, err := s.queueReenrollmentCheck(ctx, tx, node)
	if err != nil {
		return nil, err
	}
	if caps.singboxAdmission {
		d, err := s.claimSingboxAdmission(ctx, tx, node, time.Now())
		if err != nil {
			return nil, err
		}
		if d != nil {
			return d, s.commitChanges(tx, realtime.Change{Kind: "tasks", NodeID: node, TaskID: d.TaskID}, realtime.Change{Kind: "engines", NodeID: node, EngineID: d.ResourceID})
		}
	}
	if err = s.reconcileQuotaMasks(ctx, tx, node, time.Now()); err != nil {
		return nil, err
	}
	changed, err := s.reconcileEngineTargets(ctx, tx, node)
	if err != nil {
		return nil, err
	}
	if caps.singboxUsers {
		batch, err := s.claimSingboxUsers(ctx, tx, node, caps.outboundIPMode)
		if err != nil {
			return nil, err
		}
		if batch != nil {
			return batch, s.commitChanges(tx, realtime.Change{Kind: "tasks", NodeID: node, TaskID: batch.TaskID})
		}
	}
	var d v1.TaskDispatch
	var nodeOutboundIPMode bool
	var encrypted, deadline string
	var attempt uint64
	// The immutable command contains the exact certificate version and fingerprint.
	// Check candidates in creation order and leave unready operations in the queue.
	var cursorTime, cursorID string
	var raw []byte
	var blockedChanges []realtime.Change
	for {
		var created string
		var nodeProxyCapable bool
		err = tx.QueryRowContext(ctx, `SELECT t.id,t.task_type,t.idempotency_key,t.attempt,t.deadline_at,t.created_at,o.engine_id,o.command_encrypted,n.engine_download_proxy_capable,n.outbound_ip_mode_capable FROM tasks t JOIN engine_operations o ON o.task_id=t.id JOIN nodes n ON n.id=t.node_id
 WHERE t.node_id=? AND n.state='online' AND n.engine_capable=1
 AND (?='' OR o.operation IN ('engine.recover','engine.stop','engine.uninstall') OR EXISTS(SELECT 1 FROM engines e WHERE e.id=o.engine_id AND e.name=?))
 AND (o.requires_engine_musl=0 OR (n.engine_musl=1 AND ?=1))
 AND (o.requires_shared_users=0 OR (n.shared_users_capable=1 AND ?=1))
 AND (o.requires_singbox_users=0 OR (n.singbox_users_capable=1 AND ?=1)
  OR (o.operation='engine.stop' AND n.engine_profile NOT IN ('','sing-box')))
 AND (o.operation='engine.inspect' OR NOT EXISTS(SELECT 1 FROM singbox_user_jobs b WHERE b.engine_id=o.engine_id AND b.action='sync' AND b.reconciled=0))
 AND (o.operation!='engine.start' OR o.requires_singbox_users=0 OR NOT EXISTS(SELECT 1 FROM shared_user_grants g
   WHERE g.engine_id=o.engine_id AND (g.restore_pending=1 OR
     ((g.observed_present=1 OR EXISTS(SELECT 1 FROM singbox_grant_meters m WHERE m.grant_id=g.id AND m.active=1))
      AND (g.version!=g.observed_version OR g.desired_present!=g.observed_present)))))
 AND ((o.requires_relay_admission=0 AND (o.operation!='engine.apply' OR NOT EXISTS(SELECT 1 FROM relay_routes r
   WHERE r.engine_id=o.engine_id AND (r.quota_user_id IS NOT NULL OR r.quota_drain_user_id IS NOT NULL) AND r.deleted=0)))
   OR (n.relay_admission_capable=1 AND ?=1))
 AND (o.requires_certificate=0 OR (?=1 AND n.certificate_capable=1))
 AND ((n.outbound_ip_mode_capable=1 AND ?=1) OR (o.requires_outbound_ip_mode=0 AND
   (o.operation NOT IN ('engine.start','engine.upgrade') OR NOT EXISTS(SELECT 1 FROM engines e WHERE e.id=o.engine_id AND e.outbound_ip_mode!=''))))
 AND (o.requires_ss_outbound=0 OR (n.ss_outbound_capable=1 AND ?=1))
 AND (o.requires_ss_inbound=0 OR (n.ss_inbound_capable=1 AND ?=1))
 AND (o.requires_hysteria2=0 OR (n.hysteria2_capable=1 AND ?=1))
 AND (o.requires_hysteria2_options=0 OR (n.hysteria2_options_capable=1 AND ?=1))
 AND ((n.hopping_capable=1 AND ?=1) OR (o.requires_hopping=0 AND (o.operation NOT IN ('engine.start','engine.upgrade','engine.apply','engine.uninstall') OR
    NOT EXISTS (SELECT 1 FROM engine_hopping_reservations h WHERE h.engine_id=o.engine_id))))
 AND (o.requires_tuic=0 OR (n.tuic_capable=1 AND ?=1))
 AND (o.requires_socks5=0 OR (n.socks5_capable=1 AND ?=1))
 AND (o.requires_realm_udp=0 OR (n.realm_udp_capable=1 AND ?=1))
 AND (o.requires_http=0 OR (n.http_capable=1 AND ?=1))
 AND (?=1 OR NOT EXISTS(SELECT 1 FROM relay_probe_tasks p WHERE p.task_id=t.id))
 AND o.active=1 AND NOT EXISTS(SELECT 1 FROM tasks busy WHERE busy.node_id=t.node_id
   AND busy.state IN ('dispatched','accepted','running') AND (busy.lease_until>? OR busy.task_type='agent.update'))
 AND t.state IN ('queued','dispatched','accepted') AND (t.lease_until IS NULL OR t.lease_until<=?)
 AND t.deadline_at>? AND t.attempt<t.max_attempts AND (t.created_at,t.id)>(?,?) ORDER BY t.created_at,t.id LIMIT 1`, node, caps.engineProfile, caps.engineProfile, caps.musl, caps.sharedUsers, caps.singboxUsers, caps.relayAdmission, caps.certificates, caps.outboundIPMode, caps.ssOutbound, caps.ssInbound, caps.hysteria2, caps.hysteria2Options, caps.hopping, caps.tuic, caps.socks5, caps.realmUDP, caps.http, caps.relayProbe, now(), now(), now(), cursorTime, cursorID).Scan(&d.TaskID, &d.Operation, &d.IdempotencyKey, &attempt, &deadline, &created, &d.ResourceID, &encrypted, &nodeProxyCapable, &nodeOutboundIPMode)
		if err != nil {
			break
		}
		raw, err = s.openEngine(d.ResourceID, encrypted)
		if err != nil {
			return nil, err
		}
		d.Engine = nil
		if err = json.Unmarshal(raw, &d.Engine); err != nil {
			return nil, err
		}
		if d.Engine.ReleaseProxy != "" && (!caps.downloadProxy || !nodeProxyCapable) || d.Engine.UsesHysteria2Options() && !caps.hysteria2Options {
			cursorTime, cursorID = created, d.TaskID
			continue
		}
		ready, err := engineCertificatesStaged(ctx, tx, node, d.Engine)
		if err != nil {
			return nil, err
		}
		if ready {
			break
		}
		r, err := tx.ExecContext(ctx, `UPDATE tasks SET last_error='waiting_certificate_staging' WHERE id=? AND coalesce(last_error,'')!='waiting_certificate_staging'`, d.TaskID)
		if err != nil {
			return nil, err
		}
		count, err := r.RowsAffected()
		if err != nil {
			return nil, err
		}
		if count > 0 {
			blockedChanges = append(blockedChanges, realtime.Change{Kind: "tasks", NodeID: node, TaskID: d.TaskID}, realtime.Change{Kind: "engines", NodeID: node, EngineID: d.ResourceID})
		}
		cursorTime, cursorID = created, d.TaskID
	}
	if errors.Is(err, sql.ErrNoRows) {
		if caps.sharedUsers {
			grant, err := s.claimSharedUser(ctx, tx, node, caps.outboundIPMode)
			if grant == nil && err == nil {
				grant, err = s.claimSharedRecovery(ctx, tx, node, caps.outboundIPMode)
			}
			if err != nil {
				return nil, err
			}
			if grant != nil {
				return grant, s.commitChanges(tx, append(blockedChanges, realtime.Change{Kind: "tasks", NodeID: node, TaskID: grant.TaskID})...)
			}
		}
		if changed || checkQueued {
			return nil, s.commitChanges(tx, realtime.Change{Kind: "node", NodeID: node}, realtime.Change{Kind: "engines", NodeID: node}, realtime.Change{Kind: "tasks", NodeID: node})
		}
		return nil, s.commitChanges(tx, blockedChanges...)
	}
	if err != nil {
		return nil, err
	}
	// An older Agent can safely stop the process but drops unknown fields
	// when rewriting state.json. Preserve the stopped target for a capable
	// Agent to reapply before further grant updates can regenerate the config.
	if d.Operation == "engine.stop" && (!nodeOutboundIPMode || !caps.outboundIPMode) {
		target, readErr := s.readTarget(ctx, tx, d.ResourceID)
		if readErr != nil && !errors.Is(readErr, sql.ErrNoRows) {
			return nil, readErr
		}
		if readErr == nil && target.Command.OutboundIpMode != "" && target.Revision < int64(d.Engine.Revision) {
			target.preserveCertificates = true
			target.Command.RunIntent = "stopped"
			target.Revision = int64(d.Engine.Revision) + 1
			if err = s.writeTarget(ctx, tx, target, true); err != nil {
				return nil, err
			}
		}
	}
	attempt++
	if _, err = tx.ExecContext(ctx, `UPDATE tasks SET state='dispatched',attempt=?,lease_until=?,updated_at=?,last_error=NULL WHERE id=?`, attempt, at(time.Now().Add(45*time.Second)), now(), d.TaskID); err != nil {
		return nil, err
	}
	hash := sha256.Sum256(raw)
	d.ConfigSHA256 = hex.EncodeToString(hash[:])
	d.ResourceKind = "engine"
	d.Attempt = &attempt
	d.DeadlineAt, err = time.Parse(time.RFC3339Nano, deadline)
	if err != nil {
		return nil, err
	}
	if err = s.commitChanges(tx, append(blockedChanges, realtime.Change{Kind: "tasks", NodeID: node, TaskID: d.TaskID}, realtime.Change{Kind: "engines", NodeID: node, EngineID: d.ResourceID})...); err != nil {
		return nil, err
	}
	return &d, nil
}
func engineCertificatesStaged(ctx context.Context, tx *sql.Tx, node string, command *v1.EngineCommand) (bool, error) {
	if command.UsesPanelCertificate() {
		for _, svc := range command.Services {
			if svc.CertificateSource != "panel" {
				continue
			}
			var ready bool
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM certificate_deployments d JOIN certificate_node_grants g USING(certificate_id,node_id) JOIN certificate_versions v ON v.certificate_id=d.certificate_id AND v.version=d.staged_version WHERE d.node_id=? AND d.certificate_id=? AND d.staged_version=? AND d.desired_version=d.staged_version AND d.state IN ('active','stopped_ready','syncing') AND d.active_task_id='' AND v.leaf_sha256=? AND v.revoked_at='' AND v.not_before<=? AND v.not_after>?)`, node, svc.CertificateID, svc.CertificateVersion, svc.CertificateSHA256, time.Now().UTC().Format(time.RFC3339), time.Now().UTC().Format(time.RFC3339)).Scan(&ready); err != nil {
				return false, err
			}
			if !ready {
				return false, nil
			}
		}
	}
	return true, nil
}

func (s *Store) ReplyEngine(ctx context.Context, node, kind string, v v1.TaskReply) error {
	if kind != "task.ack" && kind != "task.result" || v.UpdateDiagnostic != nil {
		return auth.ErrInvalid
	}
	if v.CertificateSyncResult != nil || v.CertificateInspectResult != nil || v.AgentUpdate != nil || v.Attempt == 0 || v.Inspection != nil || v.TrafficCalibration != nil || v.TrafficBefore != nil {
		return auth.ErrInvalid
	}
	if kind == "task.ack" && v.State != "accepted" || kind == "task.result" && v.State != "succeeded" && v.State != "failed" {
		return auth.ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Classify the reply and take one deadline decision in the same write
	// transaction. Only a matching, still in-flight attempt may be expired.
	var admission, singboxJob, shared, recoveryJob, fresh bool
	err = tx.QueryRowContext(ctx, `SELECT t.task_type=?,
		EXISTS(SELECT 1 FROM singbox_user_jobs j WHERE j.task_id=t.id),
		EXISTS(SELECT 1 FROM shared_user_jobs j WHERE j.task_id=t.id),
		EXISTS(SELECT 1 FROM shared_recovery_jobs j WHERE j.task_id=t.id),
		coalesce(t.deadline_at,'')>?
		FROM tasks t WHERE t.id=? AND t.node_id=?`, v1.EngineSingboxAdmissionOperation, now(), v.TaskID, node).
		Scan(&admission, &singboxJob, &shared, &recoveryJob, &fresh)
	if errors.Is(err, sql.ErrNoRows) {
		return auth.ErrNotFound
	}
	if err != nil {
		return err
	}
	if admission {
		return s.replySingboxAdmission(ctx, tx, node, kind, v, fresh)
	}
	if v.Engine != nil && v.Engine.SingboxAdmission != nil {
		return auth.ErrInvalid
	}
	if singboxJob {
		return s.replySingboxUsers(ctx, tx, node, kind, v, fresh)
	}
	if v.Engine != nil && v.Engine.SingboxUsers != nil {
		return auth.ErrInvalid
	}
	if shared {
		return s.replySharedUser(ctx, tx, node, kind, v, fresh)
	}
	if recoveryJob {
		return s.replySharedRecovery(ctx, tx, node, kind, v, fresh)
	}
	if v.Engine != nil && (v.Engine.UserState != nil || v.Engine.UserPage != nil) {
		return auth.ErrInvalid
	}
	var state, id, name, operation, encrypted, creds, snapshot, request string
	var revision, attempt uint64
	var draftVersion int64
	err = tx.QueryRowContext(ctx, `SELECT t.state,t.attempt,o.engine_id,e.name,o.operation,o.revision,o.draft_version,o.command_encrypted,o.credential_encrypted,o.public_snapshot,o.request_json FROM tasks t JOIN engine_operations o ON o.task_id=t.id JOIN engines e ON e.id=o.engine_id WHERE t.id=? AND t.node_id=?`, v.TaskID, node).Scan(&state, &attempt, &id, &name, &operation, &revision, &draftVersion, &encrypted, &creds, &snapshot, &request)
	if errors.Is(err, sql.ErrNoRows) {
		return auth.ErrNotFound
	}
	if err != nil {
		return err
	}
	if v.ResourceID != id || v.Attempt != attempt {
		return auth.ErrConflict
	}
	if state == "succeeded" || state == "failed" || state == "cancelled" {
		return tx.Commit()
	}
	if state != "dispatched" && state != "accepted" {
		return auth.ErrConflict
	}
	if !fresh {
		return s.expireLateReply(ctx, tx, node, v.TaskID)
	}
	if kind == "task.ack" {
		if v.Engine != nil || v.ErrorCode != "" {
			return auth.ErrInvalid
		}
		return s.commitTaskAck(ctx, tx, node, v.TaskID, state, realtime.Change{Kind: "engines", NodeID: node, EngineID: id})
	}
	if v.Engine == nil || v.Engine.Name != name || v.Engine.Revision != revision {
		return auth.ErrInvalid
	}
	b, err := s.openEngine(id, encrypted)
	if err != nil {
		return err
	}
	var command v1.EngineCommand
	if err = json.Unmarshal(b, &command); err != nil {
		return err
	}
	result := v.Engine
	if result.InstalledRevision != nil && (!command.InspectInstalledRevision(operation) || v.State != "succeeded" || result.Status == "not_installed") {
		return auth.ErrInvalid
	}
	if result.RelayProbe != nil && (v.State != "succeeded" || !v1.ValidRelayProbeResult(command.RelayProbe, result.RelayProbe)) || command.RelayProbe != nil && v.State == "succeeded" && (result.Status != "running" || result.RelayProbe == nil) {
		return auth.ErrInvalid
	}
	var recoveryActor, recoveryReason string
	var recoverySealed string
	if !command.RecoveryCheck && (result.Recovery != nil || result.RecoveryRevision != nil) || v.State != "succeeded" && (result.Recovery != nil || result.RecoveryRevision != nil) {
		return auth.ErrInvalid
	}
	if command.RecoveryCheck && v.State == "succeeded" {
		if operation != "engine.inspect" || command.IncludeConfig || result.Configuration != nil || result.RecoveryRevision == nil || *result.RecoveryRevision > 1<<53-1 {
			return auth.ErrInvalid
		}
		if result.Recovery == nil && result.Status != "not_installed" || result.Recovery != nil && (result.Recovery.Status != result.Status || result.Recovery.Command == nil || result.Recovery.Command.Name != name || result.Recovery.Command.Revision != *result.RecoveryRevision || v1.ValidateRecoveryObservation(id, result.Recovery) != nil) {
			return auth.ErrInvalid
		}
		var recoveryState, recoveryTask string
		if err = tx.QueryRowContext(ctx, `SELECT state,task_id,requested_by,reason FROM subscription_restore_engines WHERE engine_id=?`, id).Scan(&recoveryState, &recoveryTask, &recoveryActor, &recoveryReason); err != nil {
			return err
		}
		if recoveryState != "pending" || recoveryTask != v.TaskID || recoveryActor == "" {
			return auth.ErrConflict
		}
	}
	if result.Configuration != nil {
		if operation != "engine.inspect" || !command.IncludeConfig || v.State != "succeeded" || result.Configuration.Revision > revision || v1.ValidateEngineConfiguration(name, result.Configuration) != nil {
			return auth.ErrInvalid
		}
	}
	if v.State == "succeeded" && command.IncludeConfig && result.Configuration == nil {
		return auth.ErrInvalid
	}
	if !v1.ValidEngineDiagnostic(result.Diagnostic) || (v.State == "succeeded" && result.Diagnostic != nil) || (result.Diagnostic != nil && result.Diagnostic.Interrupted && result.ErrorCode != "engine_result_unknown") {
		return auth.ErrInvalid
	}
	if v.State == "succeeded" {
		if command.InspectInstalledRevision(operation) && result.Status != "not_installed" {
			if err := s.confirmInspectedVersion(ctx, tx, id, command, *result); err != nil {
				return err
			}
		} else if result.Version != command.Version && (result.Recovery == nil || result.Recovery.Command.Version != result.Version) {
			return auth.ErrInvalid
		}
		if result.ErrorCode != "" || v.ErrorCode != "" {
			return auth.ErrInvalid
		}
		valid := false
		switch operation {
		case "engine.install", "engine.upgrade":
			valid = result.Status == "installed" || result.Status == "stopped" || result.Status == "running"
		case "engine.uninstall":
			valid = result.Status == "not_installed"
		case "engine.stop":
			valid = result.Status == "stopped"
		case "engine.start":
			valid = result.Status == "running"
		case "engine.apply":
			valid = result.Status == "running" || result.Status == "stopped"
		case "engine.inspect":
			valid = result.Status == "running" || result.Status == "stopped" || result.Status == "installed" || result.Status == "not_installed"
		}
		if !valid || !command.RecoveryCheck && command.RunIntent == "stopped" && result.Status == "running" {
			return auth.ErrInvalid
		}
		if command.RecoveryCheck && result.Recovery == nil {
			if err = engineAccess(ctx, tx, recoveryActor, node, true); err == nil {
				if _, err = tx.ExecContext(ctx, `DELETE FROM engine_targets WHERE engine_id=?`, id); err != nil {
					return err
				}
				if _, err = tx.ExecContext(ctx, `DELETE FROM engine_credentials WHERE engine_id=?`, id); err != nil {
					return err
				}
				if _, err = tx.ExecContext(ctx, `UPDATE subscription_service_links SET invalidated=1 WHERE node_id=? AND engine_id=?`, node, id); err != nil {
					return err
				}
				if _, err = tx.ExecContext(ctx, `DELETE FROM subscription_restore_endpoints WHERE engine_id=?`, id); err != nil {
					return err
				}
				if _, err = tx.ExecContext(ctx, `UPDATE subscription_restore_engines SET state='matched',observed_encrypted='',observed_revision=?,draft_needs_review=CASE WHEN reason='reenrollment' THEN 0 ELSE 1 END WHERE engine_id=? AND task_id=?`, *result.RecoveryRevision, id, v.TaskID); err != nil {
					return err
				}
				// Fence publications preceding this check. Its wire revision is
				// also available to the next operation that changes the engine.
				if _, err = tx.ExecContext(ctx, `UPDATE engines SET status='not_installed',version=NULL,run_intent='stopped',outbound_ip_mode='',last_absent_revision=?,observed_revision=?,desired_revision=max(desired_revision,?),observed_at=? WHERE id=?`, revision-1, *result.RecoveryRevision, *result.RecoveryRevision, now(), id); err != nil {
					return err
				}
				if err = audit(ctx, tx, recoveryActor, "subscription.recovery.absent", "engine", id); err != nil {
					return err
				}
			} else if !errors.Is(err, proxy.ErrForbidden) {
				return err
			}
		}
		if result.Recovery != nil {
			observedRaw, err := json.Marshal(result.Recovery)
			if err != nil {
				return err
			}
			observedSealed, err := s.sealEngine(id, observedRaw)
			if err != nil {
				return err
			}
			recoverySealed = observedSealed
			if _, err = tx.ExecContext(ctx, `UPDATE subscription_restore_engines SET state='mismatch',observed_encrypted=?,observed_revision=? WHERE engine_id=? AND task_id=? AND state='pending'`, observedSealed, result.Recovery.Command.Revision, id, v.TaskID); err != nil {
				return err
			}
			if recoveryReason == "reenrollment" {
				if err = engineAccess(ctx, tx, recoveryActor, node, true); err == nil {
					if err = s.confirmReenrolledEngine(ctx, tx, id, result.Recovery); err != nil {
						return err
					}
				} else if !errors.Is(err, proxy.ErrForbidden) {
					return err
				}
			} else if err = s.matchRestoredEngine(ctx, tx, recoveryActor, node, id, result.Recovery); err != nil {
				return err
			}
			if _, err = tx.ExecContext(ctx, `UPDATE engines SET version=? WHERE id=?`, result.Recovery.Command.Version, id); err != nil {
				return err
			}
		}
		if operation == "engine.inspect" {
			if _, err = tx.ExecContext(ctx, `UPDATE engines SET observed_at=?,status=? WHERE id=?`, now(), result.Status, id); err != nil {
				return err
			}
		} else if _, err = tx.ExecContext(ctx, `UPDATE engines SET observed_at=?,observed_revision=?,version=?,status=?,run_intent=? WHERE id=? AND observed_revision<?`, now(), revision, result.Version, result.Status, command.RunIntent, id, revision); err != nil {
			return err
		}
		if operation == "engine.install" || operation == "engine.apply" || operation == "engine.uninstall" {
			if _, err := tx.ExecContext(ctx, `UPDATE engines SET singbox_metering=?,outbound_ip_mode=? WHERE id=? AND observed_revision=?`, operation != "engine.uninstall" && command.SingboxMetering, command.OutboundIpMode, id, revision); err != nil {
				return err
			}
		}
		if operation == "engine.uninstall" {
			if _, err = tx.ExecContext(ctx, `UPDATE engines SET last_absent_revision=? WHERE id=? AND last_absent_revision<?`, revision, id, revision); err != nil {
				return err
			}
			if _, err = tx.ExecContext(ctx, `UPDATE subscription_service_links SET invalidated=1 WHERE node_id=? AND engine_id=?`, node, id); err != nil {
				return err
			}
			var action proxy.Action
			if err = json.Unmarshal([]byte(request), &action); err != nil {
				return err
			}
			if action.DeleteServices {
				if _, err = tx.ExecContext(ctx, `UPDATE engine_drafts SET services_json='[]',version=version+1,updated_at=? WHERE engine_id=? AND json_array_length(services_json)>0`, now(), id); err != nil {
					return err
				}
				if _, err = tx.ExecContext(ctx, `DELETE FROM engine_credentials WHERE engine_id=?`, id); err != nil {
					return err
				}
				if _, err = tx.ExecContext(ctx, `DELETE FROM engine_port_reservations WHERE engine_id=?`, id); err != nil {
					return err
				}
			}
		}
		if operation == "engine.apply" {
			services, err := json.Marshal(command.Services)
			if err != nil {
				return err
			}
			if _, err = tx.ExecContext(ctx, `UPDATE subscription_service_links SET invalidated=1 WHERE node_id=? AND engine_id=? AND invalidated=0 AND NOT EXISTS(SELECT 1 FROM relay_routes r WHERE r.engine_id=subscription_service_links.engine_id AND r.id=subscription_service_links.service_id) AND NOT EXISTS(SELECT 1 FROM json_each(?) v WHERE json_extract(v.value,'$.id')=subscription_service_links.service_id)`, node, id, string(services)); err != nil {
				return err
			}
			if _, err = tx.ExecContext(ctx, `INSERT INTO engine_credentials(engine_id,encrypted) VALUES(?,?) ON CONFLICT(engine_id) DO UPDATE SET encrypted=excluded.encrypted`, id, creds); err != nil {
				return err
			}
			// Only clean pending deletion when the draft itself has not changed since submission.
			var current int64
			if err = tx.QueryRowContext(ctx, `SELECT version FROM engine_drafts WHERE engine_id=?`, id).Scan(&current); err != nil {
				if !errors.Is(err, sql.ErrNoRows) || draftVersion >= 0 && (draftVersion != 0 || len(command.Services) != 0) {
					return err
				}
				current = -1
				err = nil
			}
			if current >= 0 && current == draftVersion && revision == command.Revision {
				var targetRevision int64
				if err = tx.QueryRowContext(ctx, `SELECT coalesce(max(revision),0) FROM engine_targets WHERE engine_id=?`, id).Scan(&targetRevision); err != nil {
					return err
				}
				if targetRevision > int64(revision) {
					current = -1
				}
			}
			if current >= 0 && current == draftVersion {
				var draft proxy.Draft
				if err = json.Unmarshal([]byte(snapshot), &draft); err != nil {
					return err
				}
				retained := []proxy.Service{}
				for _, service := range draft.Services {
					if !service.PendingDelete {
						retained = append(retained, service)
					} else {
						if _, err = tx.ExecContext(ctx, `DELETE FROM engine_port_reservations WHERE engine_id=? AND service_id=?`, id, service.ID); err != nil {
							return err
						}
					}
				}
				if _, err = tx.ExecContext(ctx, `DELETE FROM engine_port_reservations WHERE engine_id=?`, id); err != nil {
					return err
				}
				for _, service := range retained {
					if _, err = tx.ExecContext(ctx, `INSERT INTO engine_port_reservations(node_id,engine_id,service_id,listen_host,listen_port,network) VALUES(?,?,?,?,?,?)`, node, id, service.ID, service.ListenHost, service.ListenPort, v1.InboundNetwork(service.Protocol)); err != nil {
						return err
					}
				}
				raw, err := json.Marshal(retained)
				if err != nil {
					return err
				}
				routingRaw, err := json.Marshal(draft.Routing)
				if err != nil {
					return err
				}
				// Stored drafts and snapshots share JSON encoding. Empty service lists
				// may be null or []; neither a confirmation nor normalization is an edit.
				if _, err = tx.ExecContext(ctx, `UPDATE engine_drafts SET services_json=?,routing_json=?,outbound_ip_mode=?,version=version+1,updated_at=? WHERE engine_id=? AND version=? AND (coalesce(nullif(services_json,'null'),'[]')!=? OR routing_json!=? OR outbound_ip_mode!=?)`, string(raw), string(routingRaw), draft.OutboundIPMode, now(), id, draftVersion, string(raw), string(routingRaw), draft.OutboundIPMode); err != nil {
					return err
				}
			}
		}
	} else {
		if !v1.EngineErrorCode(result.ErrorCode) || v.ErrorCode != result.ErrorCode {
			return auth.ErrInvalid
		}
		status := result.Status
		if status != "degraded" && status != "unknown" && status != "not_installed" && status != "stopped" && status != "running" && status != "installed" {
			return auth.ErrInvalid
		}
		if command.RecoveryCheck {
			status = "unknown"
		}
		if _, err = tx.ExecContext(ctx, `UPDATE engines SET status=? WHERE id=? AND observed_revision<?`, status, id, revision); err != nil {
			return err
		}
	}
	if v.State == "failed" && operation != "engine.inspect" {
		if operation == "engine.start" || operation == "engine.stop" {
			if _, err = tx.ExecContext(ctx, `UPDATE engine_targets SET sync_error=? WHERE engine_id=? AND revision>?`, result.ErrorCode, id, revision); err != nil {
				return err
			}
		}
		if _, err = tx.ExecContext(ctx, `UPDATE engine_targets SET sync_error=? WHERE engine_id=? AND revision=?`, result.ErrorCode, id, revision); err != nil {
			return err
		}
	} else if operation == "engine.apply" {
		if command.RelayAdmissionOnly {
			// Preserve the immutable operation as issued. The confirmed target
			// describes state and must never replay a past one-shot operation.
			command.RelayAdmissionOnly = false
			raw, err := json.Marshal(command)
			if err != nil {
				return err
			}
			sealed, err := s.sealEngine(id, raw)
			if err != nil {
				return err
			}
			if _, err = tx.ExecContext(ctx, `UPDATE engine_targets SET command_encrypted=?,requires_relay_admission=? WHERE engine_id=? AND revision=?`, sealed, requiresRelayAdmission(command), id, revision); err != nil {
				return err
			}
		}
		if _, err = tx.ExecContext(ctx, `UPDATE engine_targets SET sync_error='' WHERE engine_id=? AND revision=?`, id, revision); err != nil {
			return err
		}
	} else if operation != "engine.inspect" {
		target, readErr := s.readTarget(ctx, tx, id)
		if readErr != nil && !errors.Is(readErr, sql.ErrNoRows) {
			return readErr
		}
		if readErr == nil {
			if operation == "engine.uninstall" {
				if _, err = tx.ExecContext(ctx, `DELETE FROM engine_targets WHERE engine_id=?`, id); err != nil {
					return err
				}
			} else {
				target.preserveCertificates = true
				target.Command.RunIntent = command.RunIntent
				target.Command.Version = command.Version
				if target.Revision < int64(revision) {
					target.Revision = int64(revision)
				}
				if err = s.writeTarget(ctx, tx, target, false); err != nil {
					return err
				}
			}
		}
	}
	if v.State == "succeeded" && operation != "engine.inspect" {
		// A configuration apply or lifecycle change invalidates the previous handshakes.
		if _, err = tx.ExecContext(ctx, `UPDATE certificate_deployments SET state='unknown',next_retry_at='',attempts=0,updated_at=? WHERE node_id=? AND active_task_id='' AND state!='restore_pending' AND certificate_id IN (SELECT json_extract(j.value,'$.certificate_id') FROM engine_targets t CROSS JOIN json_each(t.public_snapshot,'$.services') j WHERE t.engine_id=? AND json_extract(j.value,'$.certificate_source')='panel')`, now(), node, id); err != nil {
			return err
		}
	}
	stored := engineConfigurationReply{TaskReply: v, RecoveryEncrypted: recoverySealed}
	if result.Configuration != nil {
		content, err := json.Marshal(result.Configuration)
		if err != nil {
			return err
		}
		stored.ConfigurationEncrypted, err = s.sealEngine(id, content)
		if err != nil {
			return err
		}
		publicResult := *result
		publicResult.Configuration = nil
		stored.Engine = &publicResult
	}
	if result.Recovery != nil {
		publicResult := *result
		publicResult.Recovery = nil
		stored.Engine = &publicResult
	}
	raw, err := json.Marshal(stored)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE tasks SET state=?,result_json=?,updated_at=? WHERE id=?`, v.State, string(raw), now(), v.TaskID); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE engine_operations SET active=0 WHERE task_id=?`, v.TaskID); err != nil {
		return err
	}
	if v.State == "succeeded" && operation == "engine.apply" {
		// The first successful publication after a confirmed absence supplies
		// fresh credentials and makes the new endpoints exportable again.
		if _, err = tx.ExecContext(ctx, `DELETE FROM subscription_restore_engines WHERE engine_id=? AND reason='reenrollment' AND state='matched' AND observed_encrypted='' AND draft_needs_review=0`, id); err != nil {
			return err
		}
	}
	if v.State == "succeeded" && (operation == "engine.apply" || command.RecoveryCheck && result.Recovery == nil) {
		if _, err = tx.ExecContext(ctx, `DELETE FROM relay_public_bindings WHERE route_id IN (SELECT p.route_id FROM relay_publications p JOIN relay_routes r ON r.id=p.route_id AND r.target_revision=p.revision WHERE p.task_id=? AND (p.operation='withdraw' OR transport!=CASE WHEN json_extract(p.path_json,'$.landing_protocol') IN ('hysteria2','tuic') THEN 'udp' ELSE 'tcp' END OR host!=json_extract(p.path_json,'$.public.host') OR port!=CAST(json_extract(p.path_json,'$.public.port') AS INTEGER)))`, v.TaskID); err != nil {
			return err
		}
		if err = refreshEngineReservations(ctx, tx, id, node); err != nil {
			return err
		}
	}
	changes := []realtime.Change{{Kind: "tasks", NodeID: node, TaskID: v.TaskID}, {Kind: "node", NodeID: node}, {Kind: "engines", NodeID: node, EngineID: v.ResourceID}}
	if operation != "engine.inspect" {
		changes = append(changes, certChanged(""))
	}
	return s.commitChanges(tx, changes...)
}
