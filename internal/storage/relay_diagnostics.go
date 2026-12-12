package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/netip"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/proxy"
	"github.com/vioira/viorka/internal/subscription"
)

func (s *Store) relayDetailTx(ctx context.Context, tx *sql.Tx, actor, id string, forExport bool) (proxy.RelayRoute, *subscription.ClientNode, error) {
	r, node, err := s.resolveRelayTx(ctx, tx, actor, id, forExport, false)
	r.Landings = relayLandings(r)
	return r, node, err
}

func (s *Store) resolveRelayTx(ctx context.Context, tx *sql.Tx, actor, id string, forExport, metadataOnly bool) (proxy.RelayRoute, *subscription.ClientNode, error) {
	var r proxy.RelayRoute
	var draftRaw, pathRaw, confirmation, operation, landingNode, status, syncError string
	var isolated, admissionUnavailable, savedBlock, detached bool
	var confirmed, absent, quotaRevision int64
	var verifyAfter, reportedStatus string
	err := tx.QueryRowContext(ctx, `SELECT r.quota_drain_user_id IS NOT NULL, ((r.quota_user_id IS NOT NULL OR r.quota_drain_user_id IS NOT NULL) AND n.relay_admission_capable=0),EXISTS(SELECT 1 FROM quota_service_masks m WHERE m.engine_id=e.id AND m.service_id=r.id),r.confirmed_revision,r.quota_apply_revision,e.last_absent_revision,r.verify_after,n.state='online',coalesce(json_extract(t.result_json,'$.engine.status'),''),r.id,n.id,n.name,r.draft_json,r.target_revision,e.observed_revision,e.observed_at,r.stopped_at,e.status,l.node_id,(n.state='online' AND n.relay_probe_capable=1),coalesce(p.path_json,''),coalesce(p.landing_confirmation,''),coalesce(p.operation,''),coalesce(p.task_id,''),coalesce(t.state,''),coalesce(t.updated_at,''),coalesce(json_extract(t.result_json,'$.error_code'),t.last_error,''),coalesce(et.sync_error,''),EXISTS(SELECT 1 FROM subscription_restore_engines z WHERE z.engine_id=e.id AND z.state!='matched') FROM relay_routes r JOIN engines e ON e.id=r.engine_id JOIN nodes n ON n.id=e.node_id JOIN engines l ON l.id=r.landing_engine_id LEFT JOIN relay_publications p ON p.route_id=r.id AND p.revision=r.target_revision LEFT JOIN tasks t ON t.id=p.task_id LEFT JOIN engine_targets et ON et.engine_id=e.id WHERE r.id=? AND r.deleted=0`, id).Scan(&detached, &admissionUnavailable, &savedBlock, &confirmed, &quotaRevision, &absent, &verifyAfter, &r.Online, &reportedStatus, &r.ID, &r.EntryNode, &r.EntryName, &draftRaw, &r.TargetRevision, &r.ObservedRevision, &r.ObservedAt, &r.StoppedAt, &status, &landingNode, &r.ProbeCapable, &pathRaw, &confirmation, &operation, &r.TaskID, &r.TaskState, &r.TaskAt, &r.ErrorCode, &syncError, &isolated)
	if errors.Is(err, sql.ErrNoRows) {
		return r, nil, auth.ErrNotFound
	}
	if err != nil {
		return r, nil, err
	}
	if forExport {
		err = subscriptionExportAccessTx(ctx, tx, actor, r.EntryNode)
	} else {
		err = engineAccess(ctx, tx, actor, r.EntryNode, false)
	}
	if err != nil {
		return proxy.RelayRoute{}, nil, err
	}
	if err = engineAccess(ctx, tx, actor, r.EntryNode, true); err != nil && !errors.Is(err, proxy.ErrForbidden) {
		return r, nil, err
	}
	r.CanManage = err == nil
	var draft relayPath
	if err = json.Unmarshal([]byte(draftRaw), &draft); err != nil {
		return r, nil, err
	}
	var pub relayPath
	if pathRaw != "" {
		if pub, err = confirmedRelayPath(pathRaw, confirmation); err != nil {
			return r, nil, err
		}
	}
	var landingAccess error
	if !forExport || pathRaw == "" {
		landingAccess = subscriptionExportAccessTx(ctx, tx, actor, landingNode)
	}
	if landingAccess == nil && pathRaw != "" {
		landingAccess = engineAccessForLanding(ctx, tx, actor, pub.LandingEngineID)
	}
	if landingAccess == nil && !forExport && confirmed > 0 && confirmed < r.TargetRevision && r.TaskState == "failed" {
		var previous string
		err = tx.QueryRowContext(ctx, `SELECT json_extract(path_json,'$.landing_engine_id') FROM relay_publications WHERE route_id=? AND revision=?`, id, confirmed).Scan(&previous)
		if err != nil {
			return r, nil, err
		}
		landingAccess = engineAccessForLanding(ctx, tx, actor, previous)
	}
	if landingAccess != nil {
		if !errors.Is(landingAccess, subscription.ErrForbidden) || forExport || !r.CanManage {
			return proxy.RelayRoute{}, nil, landingAccess
		}
		r = proxy.RelayRoute{ID: r.ID, EntryNode: r.EntryNode, EntryName: r.EntryName, CanManage: true, StoppedAt: r.StoppedAt, TaskState: r.TaskState, TaskAt: r.TaskAt, TargetRevision: r.TargetRevision,
			Draft: proxy.RelayPath{RelayEdit: proxy.RelayEdit{Name: draft.Name, Version: draft.Version, EngineID: draft.EngineID, Listen: draft.Listen, Public: draft.Public}}}
		r.Reason = "permission_lost"
		r.CleanupOnly = true
		r.Affected = []string{}
		if r.StoppedAt != "" {
			r.Reason = "disabled"
			if operation == "withdraw" && r.TaskState == "succeeded" {
				r.RemovedAt = r.TaskAt
			}
		}
		return r, nil, nil
	}
	if r.CanManage && !forExport {
		entry, err := relayEngine(ctx, tx, draft.EngineID)
		if err != nil {
			return r, nil, err
		}
		r.PublishBase = relayPublishBase(entry)
	}
	r.Draft = draft.RelayPath
	r.Affected = []string{}
	rows, err := tx.QueryContext(ctx, `SELECT json_extract(p.path_json,'$.name')`+relayReadFrom+` WHERE r.engine_id=? AND r.id!=? AND r.deleted=0 AND p.operation='publish' AND `+relayReadLanding+` ORDER BY r.id LIMIT 32`, actor, draft.EngineID, id)
	if err != nil {
		return r, nil, err
	}
	for rows.Next() {
		var name string
		if err = rows.Scan(&name); err != nil {
			rows.Close()
			return r, nil, err
		}
		r.Affected = append(r.Affected, name)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return r, nil, err
	}
	if pathRaw == "" {
		r.Reason = "draft"
		return r, nil, nil
	}
	publishedPath := pub.RelayPath
	r.Published = &publishedPath
	r.ProbeCapable = r.ProbeCapable && pub.Transport() == "tcp"
	r.Probe, err = latestRelayProbe(ctx, tx, id, r.TargetRevision)
	if err != nil {
		return r, nil, err
	}
	if r.StoppedAt != "" {
		r.Reason = "disabled"
		if operation == "withdraw" && r.TaskState == "succeeded" {
			r.RemovedAt = r.TaskAt
		}
		return r, nil, nil
	}
	blocked, err := blockedQuotaServices(ctx, tx, draft.EngineID, time.Now())
	if err != nil {
		return r, nil, err
	}
	if admissionUnavailable {
		r.Reason = "relay_admission_unavailable"
		return r, nil, nil
	}
	if blocked[id] {
		pending, confirmed := "quota_suspending", "quota_suspended"
		if detached {
			pending, confirmed = "relay_unassigned_pending", "relay_unassigned"
		}
		r.Reason = pending
		if savedBlock && quotaRevision > 0 && r.ObservedRevision >= quotaRevision && syncError == "" && !isolated {
			r.Reason = confirmed
		}
		return r, nil, nil
	}
	if isolated {
		r.Reason = "restore_verification_required"
		return r, nil, nil
	}
	quotaResumed := quotaRevision > r.TargetRevision && r.ObservedRevision >= quotaRevision && status == "running"
	r.AppliedRunning = r.TaskState == "succeeded" && (reportedStatus == "running" || quotaResumed) && r.ObservedRevision >= r.TargetRevision
	effectiveRevision := r.TargetRevision
	restored := false
	if r.TaskState == "failed" && confirmed > absent && confirmed < r.TargetRevision && status == "running" && reportedStatus == "running" && syncError == r.ErrorCode {
		previous, ok, err := s.rollbackRelayPath(ctx, tx, id, confirmed, pub, r.ErrorCode)
		if err != nil {
			return r, nil, err
		}
		if ok {
			pub = previous
			effectiveRevision = confirmed
			restored = true
		}
	}
	if !restored && (!r.AppliedRunning || absent >= r.TargetRevision) {
		r.Reason = "awaiting_apply"
		return r, nil, nil
	}
	if status != "running" || syncError != "" && !restored {
		r.Reason = "runtime_unconfirmed"
		return r, nil, nil
	}
	// The latest target can advance independently for another rule. Compare this
	// rule's path, and require its own successful non-bypassed running apply.
	target, err := s.relayTargetStateTx(ctx, tx, draft.EngineID, id, metadataOnly)
	if errors.Is(err, sql.ErrNoRows) {
		r.Reason = "runtime_unconfirmed"
		return r, nil, nil
	}
	if err != nil {
		return r, nil, err
	}
	matched := false
	for _, svc := range target.draft.Services {
		if svc == pub.rule(id) {
			matched = true
			break
		}
	}
	if target.blocked {
		r.Reason = "quota_suspended"
		return r, nil, nil
	}
	if quotaRevision > r.ObservedRevision || !matched && !restored || target.intent != "running" {
		r.Reason = "runtime_unconfirmed"
		return r, nil, nil
	}
	// A network timeout in a successful check is a transient observation. An
	// explicit Agent report that the applied files/rule no longer match must
	// suspend distribution until a completed check confirms the current rule.
	var lastProbeCode string
	err = tx.QueryRowContext(ctx, `SELECT coalesce(json_extract(t.result_json,'$.engine.error_code'),'')
		FROM relay_probe_tasks p JOIN tasks t ON t.id=p.task_id
		WHERE p.route_id=? AND p.revision=? AND (t.state='succeeded' OR (t.state='failed' AND json_extract(t.result_json,'$.engine.error_code') IN ('engine_result_unknown','engine_config_unavailable')))
		ORDER BY t.created_at DESC,t.id DESC LIMIT 1`, id, effectiveRevision).Scan(&lastProbeCode)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return r, nil, err
	}
	if lastProbeCode == "engine_result_unknown" || lastProbeCode == "engine_config_unavailable" {
		r.Reason = "probe_unconfirmed"
		return r, nil, nil
	}
	var node subscription.ClientNode
	if metadataOnly {
		ok, err := publicRelayLandingMatches(ctx, tx, pub)
		if err != nil {
			return r, nil, err
		}
		if !ok {
			r.Reason = "landing_changed"
			return r, nil, nil
		}
	} else {
		var current relayPath
		current, node, err = relayLanding(ctx, s, tx, actor, pub.RelayEdit)
		if errors.Is(err, proxy.ErrConflict) {
			r.Reason = "landing_unavailable"
			return r, nil, nil
		}
		if errors.Is(err, proxy.ErrInvalid) || errors.Is(err, proxy.ErrRelayLanding) {
			r.Reason = "landing_changed"
			return r, nil, nil
		}
		if err != nil {
			return r, nil, err
		}
		if !pub.matchesLanding(current) {
			if !forExport && !restored && pub.dialFingerprint() == current.dialFingerprint() {
				r.CredentialReview = &proxy.RelayCredentialReview{DraftVersion: draft.Version, TargetRevision: effectiveRevision, LandingRevision: current.LandingRevision}
			}
			r.Reason = "landing_changed"
			return r, nil, nil
		}

	}
	r.PublicProbe, err = readPublicProbe(ctx, tx, id, effectiveRevision, verifyAfter)
	if err != nil {
		return r, nil, err
	}
	if r.PublicProbe == nil || r.PublicProbe.Endpoint != pub.Public || r.PublicProbe.State != "passed" {
		r.Reason = "awaiting_public"
		if r.PublicProbe != nil {
			switch r.PublicProbe.State {
			case "failed":
				r.Reason = "public_failed"
			case "unavailable":
				r.Reason = "probe_unavailable"
			}
		}
		return r, nil, nil
	}
	// A retired/reassigned NAT port must stop appearing in subscriptions even
	// when the immutable route itself has not yet been republished.
	currentTarget, err := publicProbeTarget(ctx, tx, id, r.EntryNode, effectiveRevision, pub.RelayPath)
	if err != nil {
		return r, nil, err
	}
	ip, err := netip.ParseAddr(r.PublicProbe.Address)
	if err != nil || !currentTarget.Allows(ip) {
		r.Reason = "public_mapping_changed"
		return r, nil, nil
	}
	r.VerifiedAt = r.PublicProbe.At
	r.ServingRevision = effectiveRevision
	r.ServingPath = &pub.RelayPath
	if timestamp, err := time.Parse(time.RFC3339Nano, r.VerifiedAt); err == nil {
		r.PublicStale = time.Since(timestamp) > 24*time.Hour
	}
	r.Reason = "available"
	if metadataOnly {
		return r, nil, nil
	}
	node.Relay = true
	node.ServiceRef = subscription.ServiceRef{NodeID: r.EntryNode, EngineID: pub.EngineID, ServiceID: id}
	node.Host, node.Port, node.Name = pub.Public.Host, pub.Public.Port, r.EntryName+" / "+pub.Name
	return r, &node, nil
}

const relayReadFrom = ` FROM relay_routes r
	JOIN engines e ON e.id=r.engine_id JOIN engines l ON l.id=r.landing_engine_id
	JOIN users u ON u.id=? AND u.disabled=0
	LEFT JOIN relay_publications p ON p.route_id=r.id AND p.revision=r.target_revision
	LEFT JOIN relay_publications prior_path ON prior_path.route_id=r.id AND prior_path.revision=r.confirmed_revision
        AND r.confirmed_revision>0 AND r.confirmed_revision<r.target_revision
        AND EXISTS(SELECT 1 FROM tasks failed WHERE failed.id=p.task_id AND failed.state='failed')
    LEFT JOIN engine_node_grants entry_grant ON entry_grant.user_id=u.id AND entry_grant.node_id=e.node_id`

const relayReadLanding = `(u.role='admin' OR (
	EXISTS(SELECT 1 FROM engine_node_grants g WHERE g.user_id=u.id AND g.node_id=l.node_id AND g.can_export=1)
	AND (prior_path.route_id IS NULL OR EXISTS(SELECT 1 FROM engines prev JOIN engine_node_grants g
        ON g.node_id=prev.node_id AND g.user_id=u.id AND g.can_export=1
        WHERE prev.id=json_extract(prior_path.path_json,'$.landing_engine_id')))
    AND (p.route_id IS NULL OR EXISTS(SELECT 1 FROM engines old_landing JOIN engine_node_grants g
		ON g.node_id=old_landing.node_id AND g.user_id=u.id AND g.can_export=1
		WHERE old_landing.id=json_extract(p.path_json,'$.landing_engine_id')))))`

// Entry managers can retain access to clean up a route after losing landing access.
const relayReadAccess = `(u.role='admin' OR (entry_grant.user_id IS NOT NULL
	AND ((u.role='operator' AND entry_grant.can_manage=1) OR ` + relayReadLanding + `)))`

func (s *Store) RelayRoutes(ctx context.Context, actor, landing, service, entry string, offset, limit int) ([]proxy.RelayRoute, int, error) {
	tx, err := s.reader().BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return nil, 0, err
	}
	defer tx.Rollback()
	routes, err := s.relayIndex(ctx, tx, actor, entry)
	if err != nil {
		return nil, 0, err
	}
	var ids []string
	for _, route := range routes {
		if landing == "" && service == "" || route.matches(landing, service) {
			ids = append(ids, route.id)
		}
	}
	total := len(ids)
	if offset < 0 || limit < 1 {
		return nil, 0, proxy.ErrInvalid
	}
	ids = ids[min(offset, total):]
	ids = ids[:min(limit, len(ids))]
	items := []proxy.RelayRoute{}
	for _, id := range ids {
		r, _, err := s.relayDetailTx(ctx, tx, actor, id, false)
		if err != nil {
			return nil, 0, err
		}
		items = append(items, r)
	}
	return items, total, tx.Commit()
}

// A failed preflight changes no active configuration. A start failure is only
// reported after the Agent restored the prior files, process and listeners.
// Require an unchanged ingress mapping and the actual last successful rule.
func (s *Store) rollbackRelayPath(ctx context.Context, tx *sql.Tx, id string, revision int64, next relayPath, code string) (relayPath, bool, error) {
	var old relayPath
	switch code {
	case "engine_target_unreachable", "engine_port_conflict", "engine_start_failed":
	default:
		return old, false, nil
	}
	var raw, confirmation, snapshot string
	err := tx.QueryRowContext(ctx, `SELECT p.path_json,p.landing_confirmation,o.public_snapshot FROM relay_publications p JOIN engine_operations o ON o.engine_id=? JOIN tasks t ON t.id=o.task_id WHERE p.route_id=? AND p.revision=? AND p.operation='publish' AND o.operation='engine.apply' AND t.state='succeeded' AND NOT EXISTS(SELECT 1 FROM engine_operations b WHERE b.engine_id=o.engine_id AND b.active=1) ORDER BY o.revision DESC LIMIT 1`, next.EngineID, id, revision).Scan(&raw, &confirmation, &snapshot)
	if errors.Is(err, sql.ErrNoRows) {
		return old, false, nil
	}
	if err != nil {
		return old, false, err
	}
	if old, err = confirmedRelayPath(raw, confirmation); err != nil {
		return old, false, err
	}
	if old.Public != next.Public || old.Listen != next.Listen || old.Transport() != next.Transport() {
		return old, false, nil
	}
	var applied proxy.Draft
	if err = json.Unmarshal([]byte(snapshot), &applied); err != nil {
		return old, false, err
	}
	for _, rule := range applied.Services {
		if rule == old.rule(id) {
			return old, true, nil
		}
	}
	return old, false, nil
}
