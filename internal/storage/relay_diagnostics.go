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
	var d relayDiagnostic
	err := tx.QueryRowContext(ctx, "SELECT "+relayDiagnosticColumns+`
 FROM relay_routes r JOIN engines e ON e.id=r.engine_id JOIN engines l ON l.id=r.landing_engine_id
 LEFT JOIN relay_publications p ON p.route_id=r.id AND p.revision=r.target_revision`+relayDiagnosticJoins+`
 WHERE r.id=? AND r.deleted=0`, id).Scan(d.dest()...)
	if errors.Is(err, sql.ErrNoRows) {
		return d.route, nil, auth.ErrNotFound
	}
	if err != nil {
		return d.route, nil, err
	}
	if forExport {
		err = subscriptionExportAccessTx(ctx, tx, actor, d.route.EntryNode)
	} else {
		err = engineAccess(ctx, tx, actor, d.route.EntryNode, false)
	}
	if err != nil {
		return proxy.RelayRoute{}, nil, err
	}
	if err = engineAccess(ctx, tx, actor, d.route.EntryNode, true); err != nil && !errors.Is(err, proxy.ErrForbidden) {
		return d.route, nil, err
	}
	d.route.CanManage = err == nil

	reader := relayReader{store: s, tx: tx, actor: actor}
	return reader.resolve(ctx, &d, forExport, metadataOnly)
}

func (read *relayReader) landingAccess(ctx context.Context, d *relayDiagnostic, pub relayPath, forExport bool) error {
	if read.entries != nil {
		if !d.landingAllowed {
			return subscription.ErrForbidden
		}
		return nil
	}
	if !forExport || d.pathRaw == "" {
		if err := subscriptionExportAccessTx(ctx, read.tx, read.actor, d.landingNode); err != nil {
			return err
		}
	}
	if d.pathRaw != "" {
		if err := engineAccessForLanding(ctx, read.tx, read.actor, pub.LandingEngineID); err != nil {
			return err
		}
	}
	if !forExport && d.confirmed > 0 && d.confirmed < d.route.TargetRevision && d.route.TaskState == "failed" {
		var previous string
		if err := read.tx.QueryRowContext(ctx, `SELECT json_extract(path_json,'$.landing_engine_id') FROM relay_publications WHERE route_id=? AND revision=?`, d.route.ID, d.confirmed).Scan(&previous); err != nil {
			return err
		}
		return engineAccessForLanding(ctx, read.tx, read.actor, previous)
	}
	return nil
}

func (read *relayReader) resolve(ctx context.Context, d *relayDiagnostic, forExport, metadataOnly bool) (proxy.RelayRoute, *subscription.ClientNode, error) {
	s, tx := read.store, read.tx
	r := d.route
	id := r.ID
	var draft, pub relayPath
	if err := json.Unmarshal([]byte(d.draftRaw), &draft); err != nil {
		return r, nil, err
	}
	var err error
	if d.pathRaw != "" {
		if pub, err = confirmedRelayPath(d.pathRaw, d.confirmation); err != nil {
			return r, nil, err
		}
	}
	if err = read.landingAccess(ctx, d, pub, forExport); err != nil {
		if !errors.Is(err, subscription.ErrForbidden) || forExport || !r.CanManage {
			return proxy.RelayRoute{}, nil, err
		}
		r = proxy.RelayRoute{ID: r.ID, EntryNode: r.EntryNode, EntryName: r.EntryName, CanManage: true, StoppedAt: r.StoppedAt, TaskState: r.TaskState, TaskAt: r.TaskAt, TargetRevision: r.TargetRevision,
			Draft: proxy.RelayPath{RelayEdit: proxy.RelayEdit{Name: draft.Name, Version: draft.Version, EngineID: draft.EngineID, Listen: draft.Listen, Public: draft.Public}}}
		r.Reason = "permission_lost"
		r.CleanupOnly = true
		r.Affected = []string{}
		if r.StoppedAt != "" {
			r.Reason = "disabled"
			if d.operation == "withdraw" && r.TaskState == "succeeded" {
				r.RemovedAt = r.TaskAt
			}
		}
		return r, nil, nil
	}
	entry := read.entry(draft.EngineID)
	if r.CanManage && !forExport {
		if !entry.reviewed {
			engine, err := relayEngine(ctx, tx, draft.EngineID)
			if err != nil {
				return r, nil, err
			}
			entry.base, entry.reviewed = relayPublishBase(engine), true
		}
		r.PublishBase = entry.base
	}
	r.Draft = draft.RelayPath
	r.Affected, err = read.affected(ctx, entry, draft.EngineID, id)
	if err != nil {
		return r, nil, err
	}
	if d.pathRaw == "" {
		r.Reason = "draft"
		return r, nil, nil
	}
	publishedPath := pub.RelayPath
	r.Published = &publishedPath
	r.ProbeCapable = r.ProbeCapable && pub.Transport() == "tcp"
	if read.probes != nil {
		r.Probe = read.probes[relayRevision{id, r.TargetRevision}].summary
	} else if r.Probe, err = latestRelayProbe(ctx, tx, id, r.TargetRevision); err != nil {
		return r, nil, err
	}
	if r.StoppedAt != "" {
		r.Reason = "disabled"
		if d.operation == "withdraw" && r.TaskState == "succeeded" {
			r.RemovedAt = r.TaskAt
		}
		return r, nil, nil
	}
	if entry.blocked == nil {
		entry.blocked, err = blockedQuotaServices(ctx, tx, draft.EngineID, time.Now())
		if err != nil {
			return r, nil, err
		}
	}
	if d.admissionUnavailable {
		r.Reason = "relay_admission_unavailable"
		return r, nil, nil
	}
	if entry.blocked[id] {
		pending, confirmed := "quota_suspending", "quota_suspended"
		if d.detached {
			pending, confirmed = "relay_unassigned_pending", "relay_unassigned"
		}
		r.Reason = pending
		if d.savedBlock && d.quotaRevision > 0 && r.ObservedRevision >= d.quotaRevision && d.syncError == "" && !d.isolated {
			r.Reason = confirmed
		}
		return r, nil, nil
	}
	if d.isolated {
		r.Reason = "restore_verification_required"
		return r, nil, nil
	}
	quotaResumed := d.quotaRevision > r.TargetRevision && r.ObservedRevision >= d.quotaRevision && d.status == "running"
	r.AppliedRunning = r.TaskState == "succeeded" && (d.reportedStatus == "running" || quotaResumed) && r.ObservedRevision >= r.TargetRevision
	effectiveRevision := r.TargetRevision
	restored := false
	if r.TaskState == "failed" && d.confirmed > d.absent && d.confirmed < r.TargetRevision && d.status == "running" && d.reportedStatus == "running" && d.syncError == r.ErrorCode {
		previous, ok, err := s.rollbackRelayPath(ctx, tx, id, d.confirmed, pub, r.ErrorCode)
		if err != nil {
			return r, nil, err
		}
		if ok {
			pub = previous
			effectiveRevision = d.confirmed
			restored = true
		}
	}
	if !restored && (!r.AppliedRunning || d.absent >= r.TargetRevision) {
		r.Reason = "awaiting_apply"
		return r, nil, nil
	}
	if d.status != "running" || d.syncError != "" && !restored {
		r.Reason = "runtime_unconfirmed"
		return r, nil, nil
	}
	// The latest target can advance independently for another rule. Compare this
	// rule's path, and require its own successful non-bypassed running apply.
	target, err := s.relayTargetStateTx(ctx, tx, draft.EngineID, id, metadataOnly, entry)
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
	if d.quotaRevision > r.ObservedRevision || !matched && !restored || target.intent != "running" {
		r.Reason = "runtime_unconfirmed"
		return r, nil, nil
	}
	// A network timeout in a successful check is a transient observation. An
	// explicit Agent report that the applied files/rule no longer match must
	// suspend distribution until a completed check confirms the current rule.
	probe := read.probes[relayRevision{id, effectiveRevision}]
	if read.probes == nil {
		err = tx.QueryRowContext(ctx, `SELECT coalesce(json_extract(t.result_json,'$.engine.error_code'),'')
			FROM relay_probe_tasks p JOIN tasks t ON t.id=p.task_id
			WHERE p.route_id=? AND p.revision=? AND `+relayProbeEvidence+`
			ORDER BY t.created_at DESC,t.id DESC LIMIT 1`, id, effectiveRevision).Scan(&probe.lastCode)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return r, nil, err
		}
	}
	if probe.lastCode == "engine_result_unknown" || probe.lastCode == "engine_config_unavailable" {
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
		current, node, err = read.landing(ctx, pub.RelayEdit)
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
	if read.probes != nil {
		r.PublicProbe = probe.public
	} else if r.PublicProbe, err = readPublicProbe(ctx, tx, id, effectiveRevision, d.verifyAfter); err != nil {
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
	if metadataOnly || read.probes != nil {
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
	items := make([]proxy.RelayRoute, 0, len(ids))
	err = s.visitRelayPageTx(ctx, tx, actor, ids, func(route proxy.RelayRoute) {
		items = append(items, route)
	})
	if err != nil {
		return nil, 0, err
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
