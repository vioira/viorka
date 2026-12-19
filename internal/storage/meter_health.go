package storage

import (
	"context"
	"database/sql"
	"strconv"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/inventory"
)

// Keep the joins aligned with blockedQuotaServices and grantQuotaReason. A
// retired generation, previous assignment or superseded credential must not
// keep a current meter fresh. Never read credential payloads for diagnostics.
const meterHealthQuery = `WITH local_engines AS (
 SELECT id,name,observed_revision,singbox_metering FROM engines WHERE node_id=? AND ownership='managed'
), bindings AS (
 SELECT b.engine_id,b.service_id,b.user_id,b.kind,e.name,coalesce(c.sampled_at,'') AS sampled,
        '' AS issue,0 AS shared
 FROM (SELECT engine_id,service_id,user_id,assigned_at,'relay' AS kind FROM (` + relayBillingBindings + `) rb
       UNION ALL SELECT engine_id,service_id,user_id,assigned_at,'subscription' FROM quota_subscription_services) b
 JOIN local_engines e ON e.id=b.engine_id
 LEFT JOIN service_quota_cursors c ON c.engine_id=b.engine_id AND c.service_id=b.service_id
   AND c.user_id=b.user_id AND c.kind=b.kind AND c.assigned_at=b.assigned_at
 UNION ALL
 SELECT g.engine_id,g.service_id,g.user_id,'subscription',e.name,
   coalesce(CASE WHEN e.name='sing-box' THEN m.sampled_at
     ELSE (SELECT max(x.sampled_at) FROM shared_grant_quota_cursors x
       WHERE x.grant_id=g.id AND x.user_id=g.user_id AND x.version=g.version) END,''),
   CASE WHEN g.restore_pending=1 THEN 'restore_pending'
        WHEN e.name='sing-box' AND e.singbox_metering=0 THEN 'meter_disabled'
        WHEN g.last_error NOT IN ('','grant_pending') THEN 'grant_failed'
        WHEN m.gap=1 THEN 'counter_gap'
        ELSE '' END,1
 FROM shared_user_grants g JOIN local_engines e ON e.id=g.engine_id
 LEFT JOIN singbox_grant_meters m ON e.name='sing-box' AND m.grant_id=g.id AND m.user_id=g.user_id
    AND m.active=1 AND m.credential_version=g.credential_version AND m.intent_version=g.version AND m.base_revision=e.observed_revision
 WHERE g.linked=1
), routes AS (
 SELECT p.engine_id,p.service_id,r.quota_user_id,r.engine_id AS entry_engine,r.id AS entry_id
 FROM (` + relayBillingPaths + `) p JOIN relay_routes r ON r.id=p.id WHERE r.quota_user_id IS NOT NULL AND r.deleted=0
)
SELECT b.engine_id,b.service_id,b.user_id,b.kind,b.name,b.sampled,b.issue,b.shared,
 u.username,u.disabled,q.limit_bytes,q.reset_day,q.used_bytes,q.period_start,q.expires_at,
 coalesce(r.entry_engine,''),coalesce(r.entry_id,'')
FROM bindings b JOIN users u ON u.id=b.user_id JOIN user_quotas q ON q.user_id=u.id AND q.kind=b.kind
LEFT JOIN routes r ON r.engine_id=b.engine_id AND r.service_id=b.service_id AND r.quota_user_id=b.user_id
ORDER BY b.sampled,b.engine_id,b.service_id,b.user_id`

func (s *Store) NodeMeterHealth(ctx context.Context, actor, node string, limit, offset int) (inventory.MeterHealthPage, error) {
	return s.nodeMeterHealth(ctx, actor, node, limit, offset, time.Now().UTC())
}

func (s *Store) nodeMeterHealth(ctx context.Context, actor, node string, limit, offset int, clock time.Time) (inventory.MeterHealthPage, error) {
	out := inventory.MeterHealthPage{CheckedAt: clock, Items: []inventory.MeterHealth{}}
	if limit < 1 || limit > 100 || offset < 0 {
		return out, auth.ErrInvalid
	}
	tx, err := s.reader().BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if err := activeAdmin(ctx, tx, actor); err != nil {
		return out, err
	}
	var exists bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM nodes WHERE id=?)`, node).Scan(&exists); err != nil {
		return out, err
	}
	if !exists {
		return out, auth.ErrNotFound
	}
	issue := s.serviceMeterIssue(node)
	rows, err := tx.QueryContext(ctx, meterHealthQuery, node)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	type line struct{ engine, service string }
	type binding struct {
		line
		user string
	}
	users, lines := map[string]bool{}, map[line]bool{}
	var previous binding
	for rows.Next() {
		var item inventory.MeterHealth
		var sample, period, expiry string
		var shared, disabled bool
		var day int
		var capBytes, used int64
		var entry line
		if err := rows.Scan(&item.EngineID, &item.ServiceID, &item.UserID, &item.Kind, &item.Engine, &sample, &item.Reason, &shared,
			&item.Username, &disabled, &capBytes, &day, &used, &period, &expiry, &entry.engine, &entry.service); err != nil {
			return out, err
		}
		if period < quotaPeriodStart(clock, day) {
			used = 0
		}
		item.UsedBytes = strconv.FormatInt(used, 10)
		item.Required = capBytes > 0 || shared && item.Engine == "sing-box"
		change := classifyMeter(&item, sample, day, clock)
		missing := !shared && quotaMeterReason(item.Required, sample, day, clock) != ""
		if missing && issue != "" {
			item.Reason = issue
			if item.State == "waiting" {
				item.State = "error"
			}
		}
		key := binding{line{item.EngineID, item.ServiceID}, item.UserID}
		if (item.State == "expired" || missing) && item.Required && !disabled && quotaStatus(capBytes, used, expiry, clock) == "active" {
			users[item.UserID] = true
			lines[key.line] = true
			if entry.service != "" {
				lines[entry] = true
			}
		}
		// Dependent relay routes can repeat a billing meter. They count
		// towards impact, but only one meter belongs in the page.
		if key == previous {
			continue
		}
		previous = key
		if !change.IsZero() && (out.NextChangeAt == nil || change.Before(*out.NextChangeAt)) {
			out.NextChangeAt = &change
		}
		switch item.State {
		case "expiring":
			out.Expiring++
		case "expired":
			out.Expired++
		}
		if out.Total >= offset && len(out.Items) < limit {
			out.Items = append(out.Items, item)
		}
		out.Total++
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	out.AffectedUsers, out.AffectedLines = len(users), len(lines)
	return out, tx.Commit()
}

// The time check is inclusive at exactly ten minutes, matching quota access.
// A new billing period invalidates an older reading even within that window.
func classifyMeter(m *inventory.MeterHealth, sample string, day int, clock time.Time) time.Time {
	m.State = "waiting"
	if m.Reason != "" {
		m.State = "error"
	}
	if sample == "" {
		return time.Time{}
	}
	sampled, err := time.Parse(time.RFC3339Nano, sample)
	if err != nil || sampled.After(clock.Add(time.Minute)) {
		m.State, m.Reason = "error", "invalid_sample"
		return time.Time{}
	}
	m.SampledAt = &sampled
	expiry := sampled.Add(quotaMeterMaxAge)
	if boundary := quotaPeriodBoundary(expiry, day); boundary.After(sampled) {
		expiry = boundary
	}
	m.ExpiresAt = &expiry
	if sampled.Before(quotaPeriodBoundary(clock, day)) {
		m.State, m.Reason = "expired", "period_changed"
		return time.Time{}
	}
	if expiry.Before(clock) {
		m.State = "expired"
		return time.Time{}
	}
	if m.Reason != "" {
		return expiry.Add(time.Millisecond)
	}
	warning := expiry.Add(-2 * time.Minute)
	if warning.After(clock) {
		m.State = "normal"
		return warning
	}
	m.State = "expiring"
	return expiry.Add(time.Millisecond)
}
