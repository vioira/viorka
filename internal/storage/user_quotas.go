package storage

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"slices"
	"time"

	"github.com/vioira/viorka/internal/realtime"
	v1 "github.com/vioira/viorka/protocol/v1"
)

// Billing boundaries are midnight UTC. Day 31 in a short month falls on
// that month's last day, including in leap years.
func quotaPeriodStart(t time.Time, day int) string {
	return quotaPeriodBoundary(t, day).Format(time.DateOnly)
}

func quotaPeriodBoundary(t time.Time, day int) time.Time {
	t = t.UTC()
	month := time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC)
	boundary := func(start time.Time) time.Time {
		last := start.AddDate(0, 1, -1).Day()
		return start.AddDate(0, 0, min(day, last)-1)
	}
	start := boundary(month)
	if t.Before(start) {
		start = boundary(month.AddDate(0, -1, 0))
	}
	return start
}

func quotaStatus(limit, used int64, expiry string, t time.Time) string {
	if expiry != "" && expiry < t.UTC().Format(time.DateOnly) {
		return "expired"
	}
	if limit > 0 && used >= limit {
		return "exhausted"
	}
	return "active"
}

func quotaBlockedTx(ctx context.Context, tx *sql.Tx, user, kind string, t time.Time) (bool, error) {
	var disabled bool
	var limit, used int64
	var day int
	var expiry, period string
	err := tx.QueryRowContext(ctx, `SELECT u.disabled,coalesce(q.limit_bytes,0),coalesce(q.used_bytes,0),coalesce(q.reset_day,1),coalesce(q.expires_at,''),coalesce(q.period_start,'')
	FROM users u LEFT JOIN user_quotas q ON q.user_id=u.id AND q.kind=? WHERE u.id=?`, kind, user).Scan(&disabled, &limit, &used, &day, &expiry, &period)
	if period < quotaPeriodStart(t, day) {
		used = 0
	}
	return disabled || quotaStatus(limit, used, expiry, t) != "active", err
}

func rollQuotaPeriodsTx(ctx context.Context, tx *sql.Tx, t time.Time) error {
	rows, err := tx.QueryContext(ctx, `SELECT DISTINCT reset_day FROM user_quotas WHERE period_start<?`, t.UTC().Format(time.DateOnly))
	if err != nil {
		return err
	}
	var days []int
	for rows.Next() {
		var day int
		if err = rows.Scan(&day); err != nil {
			rows.Close()
			return err
		}
		days = append(days, day)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, day := range days {
		start := quotaPeriodStart(t, day)
		if _, err = tx.ExecContext(ctx, `UPDATE user_quotas SET period_start=?,used_bytes=0,upload_bytes=0 WHERE reset_day=? AND period_start<?`, start, day, start); err != nil {
			return err
		}
	}
	return nil
}

// A dedicated listener has exactly one billing owner. Realm listener bytes
// are never submitted to the subscription bucket.
const relayBillingBindings = `SELECT r.engine_id,r.id AS service_id,r.quota_user_id AS user_id,r.quota_assigned_at AS assigned_at
 FROM relay_routes r WHERE r.deleted=0 AND r.quota_user_id IS NOT NULL`

const quotaBindings = `SELECT engine_id,service_id,user_id,assigned_at,'relay' AS kind FROM (` + relayBillingBindings + `) rb
 UNION ALL SELECT r.engine_id,r.id,r.quota_drain_user_id,r.quota_assigned_at,'relay' AS kind FROM relay_routes r WHERE r.deleted=0 AND r.quota_drain_user_id IS NOT NULL
 UNION ALL SELECT engine_id,service_id,user_id,assigned_at,'subscription' AS kind FROM quota_subscription_services`

func (s *Store) RecordServiceUsage(ctx context.Context, node string, samples []*v1.TelemetryFull, afterSequence uint64) error {
	var tx *sql.Tx
	var changes []realtime.Change
	for _, sample := range samples {
		if sample == nil || sample.Sequence <= afterSequence || (len(sample.ServiceActivity) == 0 && len(sample.UserTraffic) == 0) {
			continue
		}
		if tx == nil {
			var err error
			tx, err = s.db.BeginTx(ctx, nil)
			if err != nil {
				return err
			}
			defer tx.Rollback()
		}
		for _, item := range sample.ServiceActivity {
			if item == nil || item.Bytes == nil || item.CounterEpoch == "" || *item.Bytes > math.MaxInt64 {
				continue
			}
			changed, err := recordQuotaCounter(ctx, tx, node, item, sample.SampledAt, time.Now())
			if err != nil {
				return err
			}
			if changed {
				change := realtime.Change{Kind: "engines", NodeID: node, EngineID: item.EngineID, QuotaMeterChanged: true}
				if !slices.Contains(changes, change) {
					changes = append(changes, change)
				}
			}
		}
		for _, item := range sample.UserTraffic {
			if item == nil || item.Generation == "" || item.Version == 0 || item.Version > math.MaxInt64 || item.Uplink > math.MaxInt64 || item.Downlink > math.MaxInt64 {
				continue
			}
			if item.CredentialVersion != nil || item.EngineRevision != nil {
				var changed bool
				if err := recordSingboxGrantUsage(ctx, tx, node, item, sample.SampledAt, time.Now(), &changed); err != nil {
					return err
				}
				if changed {
					change := realtime.Change{Kind: "engines", NodeID: node, EngineID: item.EngineID, QuotaMeterChanged: true}
					if !slices.Contains(changes, change) {
						changes = append(changes, change)
					}
				}
				continue
			}
			changed, err := recordGrantUsage(ctx, tx, node, item, sample.SampledAt, time.Now())
			if err != nil {
				return err
			}
			if changed {
				change := realtime.Change{Kind: "engines", NodeID: node, EngineID: item.EngineID, QuotaMeterChanged: true}
				if !slices.Contains(changes, change) {
					changes = append(changes, change)
				}
			}
		}
	}
	if tx != nil {
		return s.commitChanges(tx, changes...)
	}
	return nil
}

func recordQuotaCounter(ctx context.Context, tx *sql.Tx, node string, item *v1.TelemetryEngineServiceActivity, sampled, clock time.Time) (bool, error) {
	var user, kind, assigned, period string
	var day int
	var used, limit int64
	var chargeable bool
	when := at(sampled)
	err := tx.QueryRowContext(ctx, `SELECT b.user_id,b.kind,b.assigned_at,q.reset_day,q.period_start,q.used_bytes,q.limit_bytes,
	(e.status='running' AND e.run_intent='running' AND CAST(json_extract(j.value,'$.enabled') AS INTEGER)=1
	 AND NOT EXISTS(SELECT 1 FROM singbox_admission_blocks a WHERE a.engine_id=b.engine_id AND a.service_id=b.service_id AND a.confirmed=1)
  AND (b.kind='relay' OR NOT EXISTS(SELECT 1 FROM quota_service_masks m WHERE m.engine_id=b.engine_id AND m.service_id=b.service_id AND t.revision<=e.observed_revision)))
	FROM (`+quotaBindings+`) b JOIN engines e ON e.id=b.engine_id JOIN engine_targets t ON t.engine_id=b.engine_id
	JOIN user_quotas q ON q.user_id=b.user_id AND q.kind=b.kind
	JOIN json_each(t.public_snapshot,'$.services') j ON json_extract(j.value,'$.id')=b.service_id
	WHERE e.node_id=? AND b.engine_id=? AND b.service_id=? AND e.observed_revision=? AND e.ownership='managed' AND b.assigned_at<=?
    AND NOT EXISTS(SELECT 1 FROM singbox_admission_blocks x JOIN singbox_admission a ON a.engine_id=x.engine_id
      WHERE x.engine_id=b.engine_id AND x.service_id=b.service_id AND x.requested!=x.confirmed
      AND a.phase IN ('apply','inspect') AND a.sequence!=a.confirmed_sequence)
	AND NOT EXISTS(SELECT 1 FROM subscription_restore_engines z WHERE z.engine_id=e.id AND z.state!='matched')`, node, item.EngineID, item.ServiceID, item.Revision, when).Scan(&user, &kind, &assigned, &day, &period, &used, &limit, &chargeable)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var prevEpoch, prevSample, prevUser, prevAssignment string
	var prevTotal int64
	err = tx.QueryRowContext(ctx, `SELECT counter_epoch,total_bytes,sampled_at,user_id,assigned_at FROM service_quota_cursors WHERE engine_id=? AND service_id=?`, item.EngineID, item.ServiceID).Scan(&prevEpoch, &prevTotal, &prevSample, &prevUser, &prevAssignment)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	if when <= prevSample || sampled.After(clock.Add(time.Minute)) {
		return false, nil
	}
	start := quotaPeriodStart(clock, day)
	total := int64(*item.Bytes)
	var delta int64
	// First observations, assignment changes and intervals straddling a
	// reset have no attributable baseline. New netfilter epochs start at zero.
	billable := chargeable && prevUser == user && prevAssignment == assigned && prevSample >= start && when >= start
	if billable {
		if item.CounterEpoch != prevEpoch {
			delta = total
		} else if total >= prevTotal {
			delta = total - prevTotal
		} else {
			// A counter must remain monotone within its epoch.
			return false, nil
		}
	}
	reset := period < start
	if reset {
		used, period = 0, start
	}
	charged := min(delta, math.MaxInt64-used)
	if reset || delta > 0 {
		_, err = tx.ExecContext(ctx, `UPDATE user_quotas SET upload_bytes=CASE WHEN period_start<? THEN 0 ELSE upload_bytes END,used_bytes=?,period_start=? WHERE user_id=? AND kind=?`, start, used+charged, period, user, kind)
		if err != nil {
			return false, err
		}
	}
	if billable && (delta == 0 || charged > 0) {
		source := continuousCounter
		if item.CounterEpoch != prevEpoch {
			source = newCounterEpoch
		}
		charge := trafficBytes{undirected: charged}
		if err := recordMemberTrafficTx(ctx, tx, user, kind, prevSample, sampled, clock, source, charge); err != nil {
			return false, err
		}
	}
	// Wake the reconciler on eligibility changes, not on every report.
	fresh := quotaMeterReason(true, when, day, clock) == ""
	wasFresh := prevUser == user && prevAssignment == assigned && quotaMeterReason(true, prevSample, day, clock) == ""
	changed := limit > 0 && (fresh != wasFresh || used < limit && delta >= limit-used)
	return changed, saveQuotaCursor(ctx, tx, item.EngineID, item.ServiceID, user, kind, item.CounterEpoch, total, when, assigned)
}

func saveQuotaCursor(ctx context.Context, tx *sql.Tx, engine, service, user, kind, epoch string, total int64, when, assigned string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO service_quota_cursors(engine_id,service_id,user_id,kind,counter_epoch,total_bytes,sampled_at,assigned_at)
	VALUES(?,?,?,?,?,?,?,?) ON CONFLICT(engine_id,service_id) DO UPDATE SET user_id=excluded.user_id,kind=excluded.kind,counter_epoch=excluded.counter_epoch,total_bytes=excluded.total_bytes,sampled_at=excluded.sampled_at,assigned_at=excluded.assigned_at`, engine, service, user, kind, epoch, total, when, assigned)
	return err
}

// recordGrantUsage accepts measurements for an identity on its owning node only
// after the matching application or inspection has been confirmed. A retired
// identity that already has a baseline can still carry authenticated sessions.
func recordGrantUsage(ctx context.Context, tx *sql.Tx, node string, item *v1.TelemetryEngineUserTraffic, sampled, clock time.Time) (bool, error) {
	var user, period, engineVersion string
	var version, used, limit int64
	var current bool
	var day int
	err := tx.QueryRowContext(ctx, `SELECT g.user_id,g.observed_version,q.period_start,q.reset_day,q.used_bytes,q.limit_bytes,
 g.linked=1 AND g.version=g.observed_version,e.version
	 FROM shared_user_grants g JOIN engines e ON e.id=g.engine_id
	 JOIN user_quotas q ON q.user_id=g.user_id AND q.kind='subscription'
	 WHERE g.id=? AND g.engine_id=? AND g.service_id=? AND e.node_id=? AND e.name='xray' AND e.version IS NOT NULL AND e.ownership='managed'
	 AND g.restore_pending=0 AND g.observed_revision=e.observed_revision AND g.observed_revision>0
	 AND g.observed_version>=? AND NOT EXISTS(SELECT 1 FROM subscription_restore_engines z WHERE z.engine_id=e.id AND z.state!='matched')`,
		item.GrantID, item.EngineID, item.ServiceID, node, item.Version).Scan(&user, &version, &period, &day, &used, &limit, &current, &engineVersion)
	if errors.Is(err, sql.ErrNoRows) || err == nil && !v1.EngineVersionSupported("xray", engineVersion) {
		return false, nil
	}
	if err != nil {
		return false, err
	}

	start := quotaPeriodStart(clock, day)
	when := at(sampled)
	if when < start || sampled.After(clock.Add(time.Minute)) {
		return false, nil
	}
	var prevEpoch, prevSample string
	var up, down int64
	err = tx.QueryRowContext(ctx, `SELECT generation,sampled_at,uplink,downlink FROM shared_grant_quota_cursors
	 WHERE grant_id=? AND user_id=? AND version=? ORDER BY sampled_at DESC LIMIT 1`, item.GrantID, user, item.Version).Scan(&prevEpoch, &prevSample, &up, &down)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	if when <= prevSample {
		return false, nil
	}
	curUp, curDown := int64(item.Uplink), int64(item.Downlink)
	var deltaUp, deltaDown int64
	switch {
	case prevEpoch == item.Generation:
		if curUp < up || curDown < down {
			return false, nil
		}
		deltaUp, deltaDown = curUp-up, curDown-down
	case uint64(version) != item.Version:
		// An earlier authorization may only advance its already known counter.
		return false, nil
	case prevEpoch != "":
		var retired bool
		if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM shared_grant_quota_cursors WHERE grant_id=? AND version=? AND generation=?)`, item.GrantID, item.Version, item.Generation).Scan(&retired); err != nil {
			return false, err
		}
		if retired {
			return false, nil
		}
		// This Engine generation identifies a newly created Xray process. Its
		// per-user counters begin at zero, independent of the previous process.
		deltaUp, deltaDown = curUp, curDown
	}
	if period < start {
		used = 0
	}
	previousUsed := used
	unchanged := deltaUp == 0 && deltaDown == 0
	if prevSample >= start {
		deltaUp = min(deltaUp, math.MaxInt64-used)
		used += deltaUp
		used += min(deltaDown, math.MaxInt64-used)
	} else {
		deltaUp = 0
	}
	if _, err = tx.ExecContext(ctx, `UPDATE user_quotas SET upload_bytes=(CASE WHEN period_start<? THEN 0 ELSE upload_bytes END)+?,used_bytes=?,period_start=? WHERE user_id=? AND kind='subscription'`, start, deltaUp, used, start, user); err != nil {
		return false, err
	}
	if prevSample >= start && (unchanged || used > previousUsed) {
		source := continuousCounter
		if item.Generation != prevEpoch {
			source = newCounterEpoch
		}
		charge := trafficBytes{upload: deltaUp, download: used - previousUsed - deltaUp}
		if err := recordMemberTrafficTx(ctx, tx, user, "subscription", prevSample, sampled, clock, source, charge); err != nil {
			return false, err
		}
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO shared_grant_quota_cursors(grant_id,user_id,version,generation,uplink,downlink,sampled_at)
	VALUES(?,?,?,?,?,?,?) ON CONFLICT(grant_id,version,generation) DO UPDATE SET uplink=excluded.uplink,downlink=excluded.downlink,sampled_at=excluded.sampled_at`,
		item.GrantID, user, item.Version, item.Generation, curUp, curDown, when)
	if err != nil {
		return false, err
	}
	// Browser subscribers need a new snapshot when a meter opens the current
	// version's freshness gate or the account crosses its traffic limit.
	cutoff := max(start, at(clock.Add(-quotaMeterMaxAge)))
	fresh := current && uint64(version) == item.Version && prevSample < cutoff && when >= cutoff
	if fresh && limit > 0 && used < limit {
		// A baseline for an absent identity can enable its first ensure. The
		// post-commit event wakes the gateway; let that claim recheck it now.
		_, err = tx.ExecContext(ctx, `UPDATE shared_user_grants SET next_check='' WHERE id=? AND desired_present=0 AND observed_present=0 AND last_error='' AND next_check!=''`, item.GrantID)
		if err != nil {
			return false, err
		}
	}
	return limit > 0 && (fresh || previousUsed < limit && used >= limit), nil
}

// During a version transition a confirmed meter for the preceding version can
// authorize the incremental operation for one freshness window. Distribution
// waits until the Agent has measured the exact version that will be exported.
func sharedGrantQuotaAllows(ctx context.Context, tx *sql.Tx, grantID, user string, clock time.Time) (bool, error) {
	reason, err := grantQuotaReason(ctx, tx, grantID, user, clock, false)
	return reason == "" && err == nil, err
}

func sharedGrantExportQuotaAllows(ctx context.Context, tx *sql.Tx, grantID, user string, clock time.Time) (bool, error) {
	reason, err := grantQuotaReason(ctx, tx, grantID, user, clock, true)
	return reason == "" && err == nil, err
}

const (
	grantSuspended  = "grant_suspended"
	grantMeterStale = "grant_meter_stale"
)

func grantQuotaReason(ctx context.Context, tx *sql.Tx, grantID, user string, clock time.Time, strictVersion bool) (string, error) {
	var limit, used int64
	var day int
	var expiry, period, currentSample, previousSample, changedAt, engine string
	var disabled, present bool
	var version, credential, observed, base, observedBase uint64
	err := tx.QueryRowContext(ctx, `SELECT q.limit_bytes,q.used_bytes,q.reset_day,q.expires_at,q.period_start,u.disabled,
	e.name,g.version,g.credential_version,g.observed_version,e.observed_revision,g.observed_revision,g.observed_present,
	coalesce((SELECT max(c.sampled_at) FROM shared_grant_quota_cursors c WHERE c.grant_id=g.id AND c.user_id=g.user_id AND c.version=g.version),''),
	coalesce((SELECT max(c.sampled_at) FROM shared_grant_quota_cursors c WHERE c.grant_id=g.id AND c.user_id=g.user_id AND c.version=g.version-1),''),
	coalesce((SELECT r.created_at FROM config_revisions r WHERE r.resource_kind='shared_user' AND r.resource_id=g.id AND r.revision=g.version),'')
	FROM shared_user_grants g JOIN users u ON u.id=g.user_id JOIN user_quotas q ON q.user_id=u.id AND q.kind='subscription'
	JOIN engines e ON e.id=g.engine_id
	WHERE g.id=? AND g.user_id=? AND g.restore_pending=0 AND g.linked=1`, grantID, user).Scan(&limit, &used, &day, &expiry, &period, &disabled,
		&engine, &version, &credential, &observed, &base, &observedBase, &present, &currentSample, &previousSample, &changedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return grantSuspended, nil
	}
	if err != nil {
		return "", err
	}
	start := quotaPeriodStart(clock, day)
	if period < start {
		used = 0
	}
	if disabled || quotaStatus(limit, used, expiry, clock) != "active" {
		return grantSuspended, nil
	}
	cutoff := max(start, at(clock.Add(-quotaMeterMaxAge)))
	if engine == "sing-box" {
		if strictVersion {
			var held bool
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM singbox_admission_blocks WHERE grant_id=?)`, grantID).Scan(&held); err != nil {
				return "", err
			}
			if held {
				return grantSuspended, nil
			}
		}
		// A new or rotated identity has no meter until the Agent applies it.
		// Export always requires a fresh baseline from the applied generation.
		if !strictVersion && (limit == 0 || version != observed || base != observedBase || !present) {
			return "", nil
		}
		last, err := singboxGrantMeterSample(ctx, tx, grantID, credential, version, base)
		if err != nil {
			return "", err
		}
		if present && observed == version && observedBase == base && last >= cutoff {
			return "", nil
		}
		return grantMeterStale, nil
	}
	if limit == 0 {
		return "", nil
	}
	if currentSample >= cutoff || (!strictVersion && currentSample == "" && previousSample >= cutoff && changedAt >= cutoff) {
		return "", nil
	}
	return grantMeterStale, nil
}
