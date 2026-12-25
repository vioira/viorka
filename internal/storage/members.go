package storage

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/proxy"
	"github.com/vioira/viorka/internal/realtime"
	"github.com/vioira/viorka/internal/subscription"
)

func (s *Store) UpdateMemberAllocation(ctx context.Context, actor, id string, input auth.MemberEdit) (auth.MemberAllocation, error) {
	var out auth.MemberAllocation
	err := s.editMeteredMember(ctx, actor, id, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `UPDATE users SET allocation_version=allocation_version+1 WHERE id=? AND role='member' AND disabled=0 AND allocation_version=?`, id, input.Version)
		if err != nil {
			return err
		}
		if n, err := result.RowsAffected(); err != nil {
			return err
		} else if n != 1 {
			return auth.ErrConflict
		}
		if err = s.setMemberAllocationTx(ctx, tx, id, input.AllocationInput); err != nil {
			return err
		}
		if err = audit(ctx, tx, actor, "member.allocate", "user", id); err != nil {
			return err
		}
		return nil
	}, func(tx *sql.Tx) error {
		var err error
		out, err = s.memberAllocationTx(ctx, tx, id, "")
		return err
	}, realtime.Change{Kind: "engines"}, realtime.Change{Kind: "tasks"})
	return out, err
}

func (s *Store) MemberPortal(ctx context.Context, token string) (auth.MemberPortal, error) {
	var out auth.MemberPortal
	if !subscription.ValidToken(token) {
		return out, subscription.ErrNotFound
	}
	if err := s.flushSubscriptionAccess(ctx); err != nil {
		return auth.MemberPortal{}, err
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	id, username, err := portalMemberTx(ctx, tx, token)
	if err != nil {
		return out, err
	}
	out.Username = username
	out.ServerTime = time.Now().UTC().Format(time.RFC3339)
	out.MemberAllocation, err = s.memberAllocationTx(ctx, tx, id, token)
	if err != nil {
		return out, err
	}
	return out, tx.Commit()
}

// Resolve a live portal link in the same snapshot as the data it authorizes.
// Quota exhaustion and expiration affect forwarding, not portal access.
func portalMemberTx(ctx context.Context, tx *sql.Tx, token string) (string, string, error) {
	var id, username string
	err := tx.QueryRowContext(ctx, `SELECT u.id,u.username FROM subscriptions s JOIN users u ON u.id=s.user_id
		WHERE s.token_hash=? AND u.role='member' AND u.disabled=0 AND u.deleted_at=''`, auth.Hash(token)).Scan(&id, &username)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", subscription.ErrNotFound
	}
	return id, username, err
}

func applyMemberQuotaPeriod(quota *auth.MemberQuota, start string, t time.Time) {
	if start < quotaPeriodStart(t, quota.ResetDay) {
		quota.UsedBytes = 0
	}
	quota.Status = quotaStatus(quota.LimitBytes, quota.UsedBytes, quota.ExpiresAt, t)
}

func memberQuotasTx(ctx context.Context, tx *sql.Tx, memberID string) (relay, sub auth.MemberQuota, err error) {
	t := time.Now().UTC()
	for kind, quota := range map[string]*auth.MemberQuota{"relay": &relay, "subscription": &sub} {
		var start string
		err = tx.QueryRowContext(ctx, `SELECT limit_bytes,reset_day,expires_at,used_bytes,period_start FROM user_quotas WHERE user_id=? AND kind=?`, memberID, kind).
			Scan(&quota.LimitBytes, &quota.ResetDay, &quota.ExpiresAt, &quota.UsedBytes, &start)
		if errors.Is(err, sql.ErrNoRows) {
			quota.ResetDay = 1
		} else if err != nil {
			return relay, sub, err
		}
		applyMemberQuotaPeriod(quota, start, t)
	}
	return relay, sub, nil
}

func (s *Store) memberAllocationTx(ctx context.Context, tx *sql.Tx, id, token string) (auth.MemberAllocation, error) {
	out := auth.MemberAllocation{RelayRoutes: []auth.MemberRelay{}, RelayRouteIDs: []string{}}
	if err := tx.QueryRowContext(ctx, `SELECT allocation_version FROM users WHERE id=? AND role='member' AND disabled=0`, id).Scan(&out.Version); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return out, auth.ErrNotFound
		}
		return out, err
	}
	var err error
	out.RelayQuota, out.SubscriptionQuota, err = memberQuotasTx(ctx, tx, id)
	if err != nil {
		return out, err
	}
	ids, relays, err := s.memberRelaysTx(ctx, tx, id)
	if err != nil {
		return out, err
	}
	applyMemberRelayQuotas(relays, false, out.SubscriptionQuota, out.RelayQuota, time.Now())
	out.RelayRouteIDs, out.RelayRoutes = ids, relays

	var sub auth.MemberSubscription
	var manager string
	err = tx.QueryRowContext(ctx, `SELECT id,name,owner_id,token_hash IS NULL FROM subscriptions WHERE user_id=?`, id).
		Scan(&sub.ID, &sub.Name, &manager, &sub.Revoked)
	if errors.Is(err, sql.ErrNoRows) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	if lastAccess, err := subscriptionLastAccessTx(ctx, tx, sub.ID); err != nil {
		return out, err
	} else if lastAccess != nil {
		sub.LastAccess = &auth.MemberAccessSummary{
			At:     lastAccess.At,
			Format: lastAccess.Format,
			Result: lastAccess.Result,
		}
	}
	if token != "" {
		rules, err := subscriptionRulesTx(ctx, tx, sub.ID)
		if err != nil {
			return out, err
		}
		sub.URL, sub.FormatURLs = subscription.DownloadLinks(token, rules)
	}
	views, err := s.subscriptionServiceViewsTx(ctx, tx, sub.ID, manager)
	if err != nil {
		return out, err
	}
	withRelayLinks := token != "" && !sub.Revoked && len(relays) > 0 && out.RelayQuota.Status == "active" && out.SubscriptionQuota.Status == "active"
	countryByNode := map[string]string{}
	type serviceKey struct{ engineID, serviceID string }
	serviceByKey := make(map[serviceKey]subscription.ServiceView, len(views))
	sub.Services = make([]auth.MemberService, 0, len(views))
	for _, view := range views {
		applyMemberServiceLimits(&view, false, sub.Revoked, out.SubscriptionQuota)
		countryCode, cached := countryByNode[view.NodeID]
		if !cached && view.NodeID != "" && view.Status != "forbidden" {
			if err := tx.QueryRowContext(ctx, `SELECT coalesce(geo_country_code,'') FROM nodes WHERE id=?`, view.NodeID).Scan(&countryCode); err != nil && !errors.Is(err, sql.ErrNoRows) {
				return out, err
			}
			countryByNode[view.NodeID] = countryCode
		}
		_, usedBytes, err := memberGrantUsageTx(ctx, tx, id, view.EngineID, view.ServiceID)
		if err != nil {
			return out, err
		}
		svc := auth.MemberService{
			ServiceConnectivity: view.ServiceConnectivity,
			EntryType:           view.EntryType,
			LandingName:         view.LandingName,
			SharedUsers:         view.SharedUsers,
			EngineID:            view.EngineID,
			MeterSampledAt:      view.MeterSampledAt,
			GrantVersion:        view.GrantVersion,
			ID:                  view.ServiceID,
			Name:                view.ServiceName,
			NodeName:            view.NodeName,
			NodeCountryCode:     countryCode,
			Engine:              view.Engine,
			Protocol:            view.Protocol,
			PublicHost:          view.PublicHost,
			PublicPort:          view.PublicPort,
			UsedBytes:           usedBytes,
			IncompatibleFormats: view.IncompatibleFormats,
			SingBoxMinVersion:   view.SingBoxMinVersion,
			Status:              view.Status,
			Reason:              view.Reason,
		}
		sub.Services = append(sub.Services, svc)
		serviceByKey[serviceKey{engineID: view.EngineID, serviceID: view.ServiceID}] = view
	}
	for i := range out.RelayRoutes {
		r := &out.RelayRoutes[i]
		landing, ok := serviceByKey[serviceKey{r.LandingEngineID, r.LandingServiceID}]
		if !ok {
			applyMemberRelayLanding(r, nil)
			continue
		}
		applyMemberRelayLanding(r, &landing)
		r.LandingCountryCode = countryByNode[landing.NodeID]
		if withRelayLinks && r.Status == "available" {
			r.ConnectionEngineID = r.EntryEngineID
		}
	}
	out.Subscription = &sub
	return out, nil
}

func (s *Store) setMemberAllocationTx(ctx context.Context, tx *sql.Tx, id string, input auth.AllocationInput) error {
	if err := input.Validate(); err != nil {
		return err
	}
	t := time.Now().UTC()
	if err := rollQuotaPeriodsTx(ctx, tx, t); err != nil {
		return err
	}
	for kind, quota := range map[string]auth.QuotaConfig{"relay": input.RelayQuota, "subscription": input.SubscriptionQuota} {
		_, err := tx.ExecContext(ctx, `INSERT INTO user_quotas(user_id,kind,limit_bytes,reset_day,expires_at,used_bytes,period_start)
			VALUES(?,?,?,?,?,0,?) ON CONFLICT(user_id,kind) DO UPDATE SET limit_bytes=excluded.limit_bytes,reset_day=excluded.reset_day,expires_at=excluded.expires_at,period_start=excluded.period_start`, id, kind, quota.LimitBytes, quota.ResetDay, quota.ExpiresAt, quotaPeriodStart(t, quota.ResetDay))
		if err != nil {
			return err
		}
	}
	oldRoutes, err := memberResourceIDs(ctx, tx, `SELECT id FROM relay_routes WHERE quota_user_id=?`, id)
	if err != nil {
		return err
	}
	for _, route := range oldRoutes {
		if !slices.Contains(input.RelayRouteIDs, route) {
			if _, err = tx.ExecContext(ctx, `UPDATE relay_routes SET quota_drain_user_id=quota_user_id,quota_user_id=NULL WHERE id=? AND quota_user_id=?`, route, id); err != nil {
				return err
			}
		}
	}
	for _, route := range input.RelayRouteIDs {
		if slices.Contains(oldRoutes, route) {
			continue
		}
		var engine string
		err := tx.QueryRowContext(ctx, `SELECT engine_id FROM relay_routes WHERE id=? AND deleted=0`, route).Scan(&engine)
		if errors.Is(err, sql.ErrNoRows) {
			return auth.ErrConflict
		}
		if err != nil {
			return err
		}
		if err = lockRelayEngine(ctx, tx, engine); err != nil {
			return err
		}
		var unsettled bool
		if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM engine_operations o JOIN tasks k ON k.id=o.task_id
			WHERE o.engine_id=? AND o.operation='engine.apply' AND k.state IN ('queued','dispatched','accepted','running'))
			OR EXISTS(SELECT 1 FROM engines e JOIN engine_targets t ON t.engine_id=e.id
			WHERE e.id=? AND (t.revision>e.observed_revision OR t.sync_error!=''))
			OR EXISTS(SELECT 1 FROM subscription_restore_engines z WHERE z.engine_id=? AND z.state!='matched')`, engine, engine, engine).Scan(&unsettled); err != nil {
			return err
		}
		if unsettled {
			return proxy.ErrRelayAdmissionPending
		}
		var unsupported bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM relay_routes r JOIN engines e ON e.id=r.engine_id JOIN nodes n ON n.id=e.node_id WHERE r.id=? AND r.deleted=0 AND n.relay_admission_capable=0)`, route).Scan(&unsupported); err != nil {
			return err
		}
		if unsupported {
			return proxy.ErrRelayAdmissionUnavailable
		}
		result, err := tx.ExecContext(ctx, `UPDATE relay_routes SET quota_drain_user_id=NULL,quota_user_id=?,quota_assigned_at=? WHERE id=? AND deleted=0
			AND NOT EXISTS(SELECT 1 FROM subscription_service_links l WHERE l.engine_id=relay_routes.engine_id AND l.service_id=relay_routes.id AND l.invalidated=0)
			AND (quota_user_id IS NULL OR EXISTS(SELECT 1 FROM users u WHERE u.id=relay_routes.quota_user_id AND u.disabled=1))`, id, at(t), route)
		if err != nil {
			return err
		}
		if n, err := result.RowsAffected(); err != nil {
			return err
		} else if n != 1 {
			return auth.ErrConflict
		}
	}
	if err := validateMemberSubscriptionsTx(ctx, tx, id); err != nil {
		return err
	}
	return s.syncMemberGrants(ctx, tx)
}

func memberResourceIDs(ctx context.Context, tx *sql.Tx, query string, args ...any) ([]string, error) {
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		ids = append(ids, v)
	}
	return ids, rows.Err()
}

func checkMemberDownload(ctx context.Context, tx *sql.Tx, id string) error {
	var member string
	err := tx.QueryRowContext(ctx, `SELECT user_id FROM subscriptions WHERE id=?`, id).Scan(&member)
	if errors.Is(err, sql.ErrNoRows) {
		return subscription.ErrNotFound
	}
	if err != nil {
		return err
	}
	blocked, err := quotaBlockedTx(ctx, tx, member, "subscription", time.Now().UTC())
	if err != nil {
		return err
	}
	if blocked {
		return subscription.ErrForbidden
	}
	return nil
}

// Apply account restrictions only to member-facing views. Candidate selection
// must still be possible while a subscription is paused.
func applyMemberServiceLimits(v *subscription.ServiceView, disabled, revoked bool, quota auth.MemberQuota) {
	if v.Status != "available" && v.Reason != grantSuspended && v.Reason != "listener_disabled" && v.Reason != "listener_meter_waiting" && v.Reason != "listener_meter_stale" {
		return
	}
	if reason := memberExportRestriction(disabled, revoked, quota); reason != "" {
		v.Status, v.Reason = "unavailable", reason
	}
}

func memberExportRestriction(disabled, revoked bool, quota auth.MemberQuota) string {
	switch {
	case disabled:
		return "member_disabled"
	case revoked:
		return "subscription_revoked"
	case quota.Status == "expired":
		return "subscription_expired"
	case quota.Status == "exhausted":
		return "subscription_exhausted"
	}
	return ""
}

func applyMemberRelayQuotas(relays []auth.MemberRelay, disabled bool, sub, relay auth.MemberQuota, clock time.Time) {
	cutoff := max(quotaPeriodStart(clock, relay.ResetDay), at(clock.Add(-quotaMeterMaxAge)))
	restriction := memberExportRestriction(disabled, false, sub)
	for i := range relays {
		r := &relays[i]
		switch {
		case r.Status == "forbidden" || r.Reason == "subscription_missing" || r.Reason == "subscription_revoked":
			continue
		case restriction != "":
			r.Status, r.Reason = "unavailable", restriction
		case relay.Status == "expired":
			r.Status, r.Reason = "unavailable", "relay_expired"
		case relay.Status == "exhausted":
			r.Status, r.Reason = "unavailable", "relay_exhausted"
		case relay.Status != "active":
			r.Status, r.Reason = "unavailable", "quota_suspended"
		case relay.LimitBytes > 0 && r.MeterSampledAt < cutoff && (r.Status == "available" || r.Reason == "quota_suspending" || r.Reason == "quota_suspended"):
			r.Status, r.Reason = "pending", grantMeterStale
		}
	}
}

func applyMemberRelayLanding(r *auth.MemberRelay, landing *subscription.ServiceView) {
	if landing != nil {
		if landing.ServiceName != "" {
			r.LandingName = landing.ServiceName
		}
		if landing.NodeName != "" {
			r.LandingNodeName = landing.NodeName
		}
		r.IncompatibleFormats, r.SingBoxMinVersion = landing.IncompatibleFormats, landing.SingBoxMinVersion
	}
	if r.Status != "available" {
		return
	}
	if landing == nil {
		r.Status, r.Reason = "unavailable", "landing_not_assigned"
		return
	}
	if landing.Status == "available" && (r.Protocol != landing.Protocol || r.SharedLanding != landing.SharedUsers) {
		r.Status, r.Reason = "unavailable", "landing_changed"
		return
	}
	r.Status, r.Reason = landing.Status, landing.Reason
}
