package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/vioira/viorka/internal/proxy"
	"github.com/vioira/viorka/internal/subscription"
	v1 "github.com/vioira/viorka/protocol/v1"
)

type memberServiceCounts struct{ available, pending, waitingForMeter, attention int }

func (c memberServiceCounts) apply(item *subscription.MemberSummary) {
	if memberExportRestriction(item.Disabled, item.SubscriptionRevoked, item.SubscriptionQuota) != "" {
		c.attention += c.available + c.waitingForMeter
		c.available = 0
	} else {
		c.pending += c.waitingForMeter
	}
	item.ServiceAvailable, item.ServicePending, item.ServiceAttention = c.available, c.pending, c.attention
	item.ServiceTotal = c.available + c.pending + c.attention
	item.Category = classifyMemberCategory(item.Disabled, item.SubscriptionQuota, item.RelayQuota, item.RelayCount, item.HasSubscription, item.SubscriptionRevoked, c.pending, c.attention)
}

type memberRelayOwner struct{ owner, id string }

// List cards need only the public service state. Read selected refs and their
// publication/grant metadata for one batch, without loading sealed columns.
func (s *Store) memberServiceSummaryTx(ctx context.Context, tx *sql.Tx, subs []string, clock time.Time, relayStatuses map[memberRelayOwner]string) (map[string]memberServiceCounts, error) {
	counts := make(map[string]memberServiceCounts, len(subs))
	if len(subs) == 0 {
		return counts, nil
	}
	args := make([]any, len(subs))
	for i, id := range subs {
		args[i] = id
	}
	rows, err := tx.QueryContext(ctx, `WITH links AS (
        SELECT l.*,s.user_id,s.owner_id FROM subscription_service_links l JOIN subscriptions s ON s.id=l.subscription_id
        WHERE l.subscription_id IN (`+strings.TrimSuffix(strings.Repeat("?,", len(args)), ",")+`)
    ), selected_engines AS (SELECT DISTINCT engine_id FROM links), `+directSourceCTEs+`
    SELECT l.subscription_id, l.invalidated,coalesce(e.name,''),coalesce(e.version,''),coalesce(e.status,''),coalesce(e.ownership,''),coalesce(e.run_intent,''),
       (owner.disabled=0 AND (owner.role='admin' OR (owner.role='operator' AND coalesce(access.can_export,0)=1))),
       coalesce(z.state,''),coalesce(z.draft_needs_review,0),coalesce(rest.public_host,''),coalesce(rest.public_port,0),
       ep.value,`+confirmedServiceProof+`,coalesce(p.await_reenrollment,FALSE),coalesce(p.use_observation OR p.use_target OR p.applied_task IS NOT NULL,FALSE),coalesce(p.revision,0),coalesce(e.observed_revision,0),coalesce(p.sync_error,''),
       EXISTS(SELECT 1 FROM engine_operations busy WHERE busy.engine_id=e.id AND busy.active=1),

       shared.service_id IS NOT NULL,
       coalesce(CAST(json_extract(p.export_metadata,'$.services."' || l.service_id || '".enabled') AS INTEGER),0)=1 AND coalesce(CAST(json_extract(p.export_metadata,'$.services."' || l.service_id || '".shared') AS INTEGER),0)=1,
       (SELECT j.value FROM json_each(p.public_snapshot,'$.services') j WHERE shared.service_id IS NOT NULL AND json_extract(j.value,'$.id')=l.service_id AND CAST(json_extract(j.value,'$.shared_users') AS INTEGER)=1),
       (SELECT j.value FROM json_each(d.services_json) j WHERE shared.service_id IS NOT NULL AND json_extract(j.value,'$.id')=l.service_id AND CAST(json_extract(j.value,'$.shared_users') AS INTEGER)=1),
       coalesce(n.state,''),coalesce(n.shared_users_capable,0),coalesce(n.singbox_users_capable,0),coalesce(e.singbox_metering,0),
       u.disabled,coalesce(g.version,0),coalesce(g.observed_version,0),coalesce(g.observed_revision,0),coalesce(g.desired_present,0),coalesce(g.observed_present,0),coalesce(g.restore_pending,0),coalesce(g.last_error,''),
       coalesce(q.limit_bytes,0),coalesce(q.used_bytes,0),coalesce(q.reset_day,1),coalesce(q.expires_at,''),coalesce(q.period_start,''),
       coalesce(CASE WHEN shared.service_id IS NULL THEN c.sampled_at WHEN e.name='sing-box' THEN (SELECT max(m.sampled_at) FROM singbox_grant_meters m WHERE m.grant_id=g.id AND m.active=1 AND m.credential_version=g.credential_version AND m.intent_version=g.version AND m.base_revision=e.observed_revision)
        ELSE (SELECT max(m.sampled_at) FROM shared_grant_quota_cursors m WHERE m.grant_id=g.id AND m.user_id=u.id AND m.version=g.version) END,''),
       EXISTS(SELECT 1 FROM singbox_admission_blocks a WHERE a.engine_id=e.id AND (a.service_id=l.service_id OR a.grant_id=g.id)),
       l.service_id,l.owner_id,EXISTS(SELECT 1 FROM relay_routes r WHERE r.id=l.service_id AND r.engine_id=e.id AND r.deleted=0 AND r.quota_user_id IS NULL AND r.quota_drain_user_id IS NULL)
    FROM links l JOIN users u ON u.id=l.user_id JOIN users owner ON owner.id=l.owner_id
    LEFT JOIN engines e ON e.id=l.engine_id AND e.node_id=l.node_id LEFT JOIN nodes n ON n.id=l.node_id
    LEFT JOIN engine_node_grants access ON access.node_id=l.node_id AND access.user_id=l.owner_id
    LEFT JOIN engine_drafts d ON d.engine_id=e.id LEFT JOIN sources p ON p.id=e.id LEFT JOIN endpoints ep ON ep.engine_id=e.id AND json_extract(ep.value,'$.id')=l.service_id
    LEFT JOIN subscription_restore_engines z ON z.engine_id=e.id LEFT JOIN subscription_restore_endpoints rest ON rest.engine_id=e.id AND rest.service_id=l.service_id
    LEFT JOIN shared_user_services shared ON shared.engine_id=e.id AND shared.service_id=l.service_id
    LEFT JOIN shared_user_grants g ON g.user_id=u.id AND g.engine_id=e.id AND g.service_id=l.service_id AND g.linked=1
    LEFT JOIN service_quota_cursors c ON c.engine_id=l.engine_id AND c.service_id=l.service_id AND c.user_id=u.id AND c.assigned_at=l.assigned_at AND c.kind='subscription'
    LEFT JOIN user_quotas q ON q.user_id=u.id AND q.kind='subscription'`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	relayRefs := make(map[memberRelayOwner][]string)
	denied := make(map[string]bool)
	for rows.Next() {
		var sub, engine, version, status, ownership, intent, recovery, syncError, nodeState, lastError, expiry, period, sampled, confirmedHost, proof, serviceID, owner string
		var invalid, access, review, busy, shared, xrayCap, sbCap, sbMeter, disabled, desired, present, restore, held, publicRelay, reenroll, hasSource, sharedWire bool
		var target, observed, grant, grantObserved, grantBase, limit, used int64
		var resetDay, confirmedPort int
		var raw, sharedPublished, sharedDraft sql.NullString
		if err = rows.Scan(&sub, &invalid, &engine, &version, &status, &ownership, &intent, &access, &recovery, &review, &confirmedHost, &confirmedPort, &raw, &proof, &reenroll, &hasSource, &target, &observed, &syncError, &busy, &shared, &sharedWire, &sharedPublished, &sharedDraft, &nodeState, &xrayCap, &sbCap, &sbMeter, &disabled, &grant, &grantObserved, &grantBase, &desired, &present, &restore, &lastError, &limit, &used, &resetDay, &expiry, &period, &sampled, &held, &serviceID, &owner, &publicRelay); err != nil {
			return nil, err
		}
		if shared {
			raw = sharedPublished
			if !raw.Valid {
				raw = sharedDraft
			}
		}
		var svc proxy.Service
		if raw.Valid {
			if err = json.Unmarshal([]byte(raw.String), &svc); err != nil {
				return nil, err
			}
		}
		confirmed := confirmedHost != "" && confirmedHost == svc.PublicHost && confirmedPort == svc.PublicPort
		c := counts[sub]
		if !access && nodeState != "" {
			denied[sub] = true
		}
		start := quotaPeriodStart(clock, resetDay)
		if period < start {
			used = 0
		}
		switch {
		case invalid || engine == "" || !access:
			c.attention++
		case engine == "realm":
			if publicRelay {
				key := memberRelayOwner{owner, serviceID}
				relayRefs[key] = append(relayRefs[key], sub)
			} else {
				c.attention++
			}
		case held:
			c.pending++
		case shared && (!raw.Valid || svc.PendingDelete || disabled):
			c.attention++
		case recovery != "" && recovery != "matched" || shared && review:
			c.pending++
		case shared:
			supported := v1.EngineVersionSupported(engine, version) && (engine == "xray" && xrayCap || engine == "sing-box" && sbCap && sbMeter && v1.SingboxSharedServiceSupported(svc.Protocol, svc.Method))
			switch {
			case !supported || !sharedWire || !sharedPublished.Valid || !svc.Enabled || svc.PublicPort == 0 || !proxy.ValidHost(svc.PublicHost) || status != "running" || intent != "running" || busy || syncError != "" || observed != target || nodeState != "online" || recovery != "" && !confirmed:
				c.pending++
			case grant == 0 || restore:
				c.pending++
			case quotaStatus(limit, used, expiry, clock) != "active":
				c.attention++
			case !desired || !present || lastError != "" || grantObserved != grant || grantBase != observed || (engine == "sing-box" || limit > 0) && sampled < max(start, at(clock.Add(-quotaMeterMaxAge))):
				c.pending++
			default:
				c.available++
			}
		case target == 0 || ownership != "managed" || status == "not_installed" || !hasSource || reenroll:
			c.attention++
		case limit > 0 && sampled == "":
			c.waitingForMeter++
		case quotaMeterReason(limit > 0, sampled, resetDay, clock) != "":
			c.attention++
		case proof != "":
			c.available++
		case recovery != "":
			c.pending++
		default:
			c.attention++
		}
		counts[sub] = c
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	for key, subs := range relayRefs {
		status, ok := relayStatuses[key]
		if !ok {
			r, _, err := s.resolveRelayTx(ctx, tx, key.owner, key.id, true, true)
			if err != nil && !errors.Is(err, proxy.ErrForbidden) && !errors.Is(err, subscription.ErrForbidden) {
				return nil, err
			}
			var view subscription.ServiceView
			describeRelayService(&view, r)
			status = view.Status
			relayStatuses[key] = status
		}
		for _, sub := range subs {
			c := counts[sub]
			switch status {
			case "available":
				c.available++
			case "pending":
				c.pending++
			default:
				c.attention++
			}
			counts[sub] = c
		}
	}
	for sub := range denied {
		c := counts[sub]
		counts[sub] = memberServiceCounts{attention: c.available + c.pending + c.waitingForMeter + c.attention}
	}
	return counts, nil
}
