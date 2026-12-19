package storage

import (
	"context"
	"database/sql"
	"maps"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/proxy"
)

// Full reports can be buffered for up to three minutes. A finite cap requires
// a current meter, including before the first activation on an older Agent.
const quotaMeterMaxAge = 10 * time.Minute

func quotaMeterReason(finite bool, sampled string, day int, clock time.Time) string {
	if !finite {
		return ""
	}
	if sampled == "" {
		return "listener_meter_waiting"
	}
	observed, err := time.Parse(time.RFC3339Nano, sampled)
	if err != nil || observed.Before(quotaPeriodBoundary(clock, day)) || observed.Before(clock.Add(-quotaMeterMaxAge)) || observed.After(clock.Add(time.Minute)) {
		return "listener_meter_stale"
	}
	return ""
}

func quotaBindingReasons(ctx context.Context, tx *sql.Tx, engine string, clock time.Time) (map[string]string, error) {
	rows, err := tx.QueryContext(ctx, `SELECT b.service_id,u.disabled,q.limit_bytes,q.used_bytes,q.reset_day,q.period_start,q.expires_at,coalesce(c.sampled_at,'') FROM (
	 SELECT qb.*,qb.engine_id AS meter_engine,qb.service_id AS meter_service FROM (`+quotaBindings+`) qb
	 UNION ALL SELECT r.engine_id,r.id,q.user_id,q.assigned_at,'subscription',q.engine_id,q.service_id
	 FROM relay_routes r JOIN (`+relayLandingOwners+`) q ON q.id=r.id
	) b
	JOIN users u ON u.id=b.user_id JOIN user_quotas q ON q.user_id=b.user_id AND q.kind=b.kind
	LEFT JOIN service_quota_cursors c ON c.engine_id=b.meter_engine AND c.service_id=b.meter_service AND c.user_id=b.user_id AND c.kind=b.kind AND c.assigned_at=b.assigned_at
	WHERE b.engine_id=?`, engine)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	reasons := map[string]string{}
	for rows.Next() {
		var id, period, expiry, lastReading string
		var disabled bool
		var day int
		var limit, used int64
		if err = rows.Scan(&id, &disabled, &limit, &used, &day, &period, &expiry, &lastReading); err != nil {
			return nil, err
		}
		start := quotaPeriodStart(clock, day)
		if period < start {
			used = 0
		}
		switch status := quotaStatus(limit, used, expiry, clock); {
		case disabled:
			reasons[id] = "member_disabled"
		case status != "active":
			reasons[id] = status
		default:
			if reason := quotaMeterReason(limit > 0, lastReading, day, clock); reason != "" {
				reasons[id] = reason
			}
		}
	}
	return reasons, rows.Err()
}

func blockedQuotaServices(ctx context.Context, tx *sql.Tx, engine string, clock time.Time) (map[string]bool, error) {
	reasons, err := quotaBindingReasons(ctx, tx, engine, clock)
	if err != nil {
		return nil, err
	}
	blocked := make(map[string]bool, len(reasons))
	for id := range reasons {
		blocked[id] = true
	}
	// Realm only meters its dedicated entry. A member with a matching
	// landing authorization must also have subscription quota for that path.
	// Keep shared landing listeners available to their other customers.
	links, err := tx.QueryContext(ctx, `SELECT DISTINCT r.id,g.id,g.user_id FROM relay_routes r
	JOIN (`+relayBillingPaths+`) p ON p.id=r.id JOIN shared_user_grants g ON g.engine_id=p.engine_id AND g.service_id=p.service_id
	WHERE r.engine_id=? AND r.quota_user_id=g.user_id AND g.linked=1 AND r.deleted=0`, engine)
	if err != nil {
		return nil, err
	}
	type dependency struct{ route, grant, user string }
	var dependencies []dependency
	for links.Next() {
		var d dependency
		if err = links.Scan(&d.route, &d.grant, &d.user); err != nil {
			links.Close()
			return nil, err
		}
		dependencies = append(dependencies, d)
	}
	err = links.Err()
	links.Close()
	if err != nil {
		return nil, err
	}
	for _, d := range dependencies {
		allowed, err := sharedGrantExportQuotaAllows(ctx, tx, d.grant, d.user, clock)
		if err != nil {
			return nil, err
		}
		if !allowed {
			blocked[d.route] = true
		}
	}
	detached, err := memberResourceIDs(ctx, tx, `SELECT id FROM relay_routes WHERE engine_id=? AND deleted=0 AND quota_drain_user_id IS NOT NULL`, engine)
	if err != nil {
		return nil, err
	}
	for _, id := range detached {
		blocked[id] = true
	}
	return blocked, nil
}

func savedQuotaMasks(ctx context.Context, tx *sql.Tx, engine string) (map[string]bool, error) {
	rows, err := tx.QueryContext(ctx, `SELECT service_id FROM quota_service_masks WHERE engine_id=?`, engine)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	mask := map[string]bool{}
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		mask[id] = true
	}
	return mask, rows.Err()
}

// The published draft retains the operator's enable switch. Only the command
// sent to the Agent carries the additional quota mask. This also preserves
// pending manual edits, credentials, and lifecycle intent across recovery.
func applyQuotaMask(target *engineTarget, blocked map[string]bool) bool {
	intended := map[string]bool{}
	for _, service := range target.Draft.Services {
		intended[service.ID] = service.Enabled && !service.PendingDelete
	}
	changed := false
	for _, service := range target.Command.Services {
		enabled := intended[service.ID]
		if target.Command.Name == "realm" {
			if service.AdmissionBlocked != blocked[service.ID] {
				service.AdmissionBlocked = blocked[service.ID]
				changed = true
			}
		} else {
			enabled = enabled && !blocked[service.ID]
		}
		if service.Enabled != enabled {
			service.Enabled = enabled
			changed = true
		}
	}
	return changed
}

func storeQuotaMasks(ctx context.Context, tx *sql.Tx, engine string, revision int64, before, after map[string]bool) error {
	for id := range before {
		if !after[id] {
			if _, err := tx.ExecContext(ctx, `UPDATE relay_routes SET quota_apply_revision=?,confirmed_revision=0 WHERE id=? AND engine_id=? AND deleted=0`, revision, id, engine); err != nil {
				return err
			}
			// Recheck the restored endpoint with a fresh lease. A result from
			// before the pause must not make the newly enabled route available.
			if _, err := tx.ExecContext(ctx, `UPDATE relay_public_probes SET check_id=?,state='queued',due_at=?,lease_id='',source='',detail='',checked_at='',address=''
			WHERE route_id=? AND EXISTS(SELECT 1 FROM relay_routes r WHERE r.id=relay_public_probes.route_id AND r.engine_id=? AND r.stopped_at='' AND r.deleted=0 AND r.target_revision=relay_public_probes.revision AND r.verify_after=relay_public_probes.epoch)`, auth.Random(), now(), id, engine); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM quota_service_masks WHERE engine_id=? AND service_id=?`, engine, id); err != nil {
				return err
			}
		}
	}
	for id := range after {
		if !before[id] {
			if _, err := tx.ExecContext(ctx, `UPDATE relay_routes SET quota_apply_revision=? WHERE id=? AND engine_id=? AND deleted=0`, revision, id, engine); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO quota_service_masks(engine_id,service_id) VALUES(?,?)`, engine, id); err != nil {
				return err
			}
		}
	}
	return nil
}

func maskPublishedCommand(ctx context.Context, tx *sql.Tx, target *engineTarget) error {
	if target.Command.Name == "realm" {
		var unsupported bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM nodes n WHERE n.id=? AND n.relay_admission_capable=0
			AND (EXISTS(SELECT 1 FROM relay_routes r WHERE r.engine_id=? AND (r.quota_user_id IS NOT NULL OR r.quota_drain_user_id IS NOT NULL) AND r.deleted=0)
			  OR EXISTS(SELECT 1 FROM quota_service_masks m WHERE m.engine_id=?)))`, target.Node, target.ID, target.ID).Scan(&unsupported); err != nil {
			return err
		}
		if unsupported {
			return proxy.ErrRelayAdmissionUnavailable
		}
	}

	blocked, err := blockedQuotaServices(ctx, tx, target.ID, time.Now())
	if err != nil {
		return err
	}
	saved, err := savedQuotaMasks(ctx, tx, target.ID)
	if err != nil {
		return err
	}
	if target.Command.Name == "sing-box" {
		var live bool
		if err := tx.QueryRowContext(ctx, `SELECT singbox_admission_capable FROM nodes WHERE id=?`, target.Node).Scan(&live); err != nil {
			return err
		}
		if live {
			// Do not remove a listener already protected by runtime admission.
			for id := range blocked {
				if !saved[id] {
					var held bool
					if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM singbox_admission_blocks WHERE engine_id=? AND service_id=? AND confirmed=1)`, target.ID, id).Scan(&held); err != nil {
						return err
					}
					if held {
						delete(blocked, id)
					}
				}
			}
		}
	}
	applyQuotaMask(target, blocked)
	return storeQuotaMasks(ctx, tx, target.ID, target.Revision, saved, blocked)
}

type quotaMaskEngine struct {
	id        string
	revision  int64
	emergency bool
}

func quotaMaskEngines(ctx context.Context, tx *sql.Tx, node string) ([]quotaMaskEngine, error) {
	rows, err := tx.QueryContext(ctx, `SELECT e.id,e.desired_revision,(e.name='sing-box' AND n.singbox_admission_capable=1) FROM engines e JOIN engine_targets t ON t.engine_id=e.id JOIN nodes n ON n.id=e.node_id
	WHERE e.node_id=? AND e.ownership='managed' AND e.status IN ('installed','running','stopped')
	AND (e.name!='realm' OR (t.revision=e.observed_revision AND e.desired_revision=e.observed_revision AND EXISTS(SELECT 1 FROM nodes n WHERE n.id=e.node_id AND n.relay_admission_capable=1)))
	AND (e.name!='sing-box' OR n.singbox_admission_capable=0 OR EXISTS(SELECT 1 FROM singbox_admission a
	 WHERE a.engine_id=e.id AND a.phase='retry' AND a.last_error='engine_admission_unprotected' AND a.unprotected_checks=2))
	AND (EXISTS(SELECT 1 FROM (`+quotaBindings+`) b WHERE b.engine_id=e.id) OR EXISTS(SELECT 1 FROM quota_service_masks m WHERE m.engine_id=e.id))
	AND NOT EXISTS(SELECT 1 FROM subscription_restore_engines z WHERE z.engine_id=e.id AND z.state!='matched')
	AND NOT EXISTS(SELECT 1 FROM engine_operations o JOIN tasks k ON k.id=o.task_id WHERE o.engine_id=e.id AND (o.active=1 OR k.state='queued'))`, node)
	if err != nil {
		return nil, err
	}
	var engines []quotaMaskEngine
	for rows.Next() {
		var e quotaMaskEngine
		if err = rows.Scan(&e.id, &e.revision, &e.emergency); err != nil {
			rows.Close()
			return nil, err
		}
		engines = append(engines, e)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	return engines, nil
}

func quotaMasksForEngine(ctx context.Context, tx *sql.Tx, target quotaMaskEngine, clock time.Time) (saved, blocked map[string]bool, err error) {
	engine := target.id
	blocked, err = blockedQuotaServices(ctx, tx, engine, clock)
	if err != nil {
		return nil, nil, err
	}
	saved, err = savedQuotaMasks(ctx, tx, engine)
	if err != nil || !target.emergency {
		return saved, blocked, err
	}
	// An emergency may add a hold, never reopen a pre-upgrade listener.
	// Limit it to identities in the twice-verified missing policy.
	ids, err := memberResourceIDs(ctx, tx, `SELECT service_id FROM singbox_admission_blocks WHERE engine_id=? AND requested=1 AND service_id!=''`, engine)
	if err != nil {
		return nil, nil, err
	}
	guard := maps.Clone(saved)
	for _, id := range ids {
		if blocked[id] {
			guard[id] = true
		}
	}
	return saved, guard, nil
}

// Run on the authenticated gateway claim, before the existing desired-state
// reconciler dispatches. Reconnection automatically catches up after downtime.
func (s *Store) reconcileQuotaMasks(ctx context.Context, tx *sql.Tx, node string, clock time.Time) error {
	engines, err := quotaMaskEngines(ctx, tx, node)
	if err != nil {
		return err
	}
	for _, e := range engines {
		saved, blocked, err := quotaMasksForEngine(ctx, tx, e, clock)
		if err != nil {
			return err
		}
		if maps.Equal(blocked, saved) {
			continue
		}
		t, err := s.readTarget(ctx, tx, e.id)
		if err != nil {
			return err
		}
		if applyQuotaMask(&t, blocked) {
			// A failed configuration has to be reviewed before republishing it.
			// Engine error state also fences unknown or partially applied tasks.
			if t.Error != "" {
				continue
			}
			t.Revision = e.revision + 1
			t.preserveCertificates = true
			t.Command.RelayAdmissionOnly = t.Command.Name == "realm"
			if err = s.writeTarget(ctx, tx, t, true); err != nil {
				return err
			}
			if err = audit(ctx, tx, "", "quota.reconcile", "engine", e.id); err != nil {
				return err
			}
		}
		if err = storeQuotaMasks(ctx, tx, e.id, t.Revision, saved, blocked); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) serviceMeterIssue(node string) string {
	if s.serviceMeters != nil {
		switch status := s.serviceMeters.AgentHealth(node).ServiceMeter; status {
		case "permission_denied", "unsupported", "table_error":
			return status
		}
	}
	return ""
}

// A manual start uses the already applied command. Count only intended
// published listeners, ignoring unpublished edits and Realm admission rules.
// Retain a saved mask until the corresponding unmask has been reconciled.
func (s *Store) engineQuotaState(ctx context.Context, tx *sql.Tx, e *proxy.Engine) error {
	if e.PublishedDraft == nil || e.Ownership != "managed" || (e.Name != "sing-box" && e.Name != "xray") {
		return nil
	}
	saved, err := savedQuotaMasks(ctx, tx, e.ID)
	if err != nil {
		return err
	}
	reasons, err := quotaBindingReasons(ctx, tx, e.ID, time.Now())
	if err != nil {
		return err
	}
	if e.Name == "sing-box" {
		var phase string
		var releasing, active bool
		err = tx.QueryRowContext(ctx, `SELECT n.singbox_admission_capable,coalesce(a.phase,''),coalesce(a.last_error,''),
   (SELECT count(*) FROM singbox_admission_blocks b WHERE b.engine_id=e.id AND b.grant_id!='' AND b.confirmed=1),
   EXISTS(SELECT 1 FROM singbox_admission_blocks b WHERE b.engine_id=e.id AND b.confirmed=1 AND b.requested=0),
   EXISTS(SELECT 1 FROM singbox_admission_blocks b WHERE b.engine_id=e.id)
   FROM engines e JOIN nodes n ON n.id=e.node_id LEFT JOIN singbox_admission a ON a.engine_id=e.id
   WHERE e.id=?`, e.ID).Scan(&e.SingboxAdmissionCapable, &phase, &e.QuotaAdmissionError, &e.QuotaSharedPaused, &releasing, &active)
		if err != nil {
			return err
		}
		// A listener removed by a pre-upgrade mask cannot be restored
		// by lifting a kernel rule. Never republish it on a quota event.
		legacy := false
		for id := range saved {
			if e.SingboxAdmissionCapable && reasons[id] == "" {
				legacy = true
			}
		}
		if phase != "" || legacy {
			if !e.SingboxAdmissionCapable && active {
				e.QuotaAdmissionError = "engine_admission_unavailable"
			}
			switch {
			case e.QuotaAdmissionError == "engine_admission_meter_pending":
				e.QuotaAdmissionState = "meter_pending"
			case e.QuotaAdmissionError == "engine_admission_cleanup_pending":
				e.QuotaAdmissionState = "cleanup_pending"
			case e.QuotaAdmissionError != "":
				e.QuotaAdmissionState = "error"
			case phase == "inspect":
				e.QuotaAdmissionState = "checking"
			case releasing:
				e.QuotaAdmissionState = "resuming"
			case phase == "apply" || phase == "retry":
				e.QuotaAdmissionState = "pausing"
			case legacy:
				e.QuotaAdmissionState = "publication_required"
			case active:
				e.QuotaAdmissionState = "blocked"
			}
			e.QuotaSyncPending = e.QuotaAdmissionState == "error" || phase != "confirmed" && e.QuotaAdmissionState != "cleanup_pending" && e.QuotaAdmissionState != "meter_pending"
			ids, err := memberResourceIDs(ctx, tx, `SELECT service_id FROM singbox_admission_blocks WHERE engine_id=? AND service_id!=''`, e.ID)
			if err != nil {
				return err
			}
			for _, id := range ids {
				saved[id] = true
			}
		}
	}
	if len(saved) == 0 && len(reasons) == 0 {
		return nil
	}
	issue := s.serviceMeterIssue(e.NodeID)
	intended := 0
	e.QuotaPauses = map[string]string{}
	for _, svc := range e.PublishedDraft.Services {
		if !svc.Enabled || svc.PendingDelete {
			continue
		}
		intended++
		reason := reasons[svc.ID]
		if reason == "" && !saved[svc.ID] {
			continue
		}
		if (reason != "") != saved[svc.ID] || e.PublishedRevision > e.ObservedRevision {
			e.QuotaSyncPending = true
		}
		if reason == "" {
			reason = "resuming"
		}
		if issue != "" && (reason == "listener_meter_waiting" || reason == "listener_meter_stale") {
			reason = issue
		}
		e.QuotaPauses[svc.ID] = reason
	}
	e.QuotaPaused = intended > 0 && len(e.QuotaPauses) == intended
	return nil
}
