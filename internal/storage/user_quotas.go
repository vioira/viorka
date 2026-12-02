package storage

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"time"

	v1 "github.com/vioira/viorka/protocol/v1"
)

// Billing boundaries are midnight UTC. Day 31 in a short month falls on
// that month's last day, including in leap years.
func quotaPeriodStart(t time.Time, day int) string {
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
	return start.Format(time.DateOnly)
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
		if _, err = tx.ExecContext(ctx, `UPDATE user_quotas SET period_start=?,used_bytes=0 WHERE reset_day=? AND period_start<?`, start, day, start); err != nil {
			return err
		}
	}
	return nil
}

// A dedicated listener has exactly one billing owner. Realm listener bytes
// are never submitted to the subscription bucket.
const relayBillingBindings = `SELECT r.engine_id,r.id AS service_id,coalesce(r.quota_user_id,q.user_id) AS user_id,
 CASE WHEN r.quota_user_id IS NULL THEN q.assigned_at ELSE r.quota_assigned_at END AS assigned_at
 FROM relay_routes r LEFT JOIN (
	SELECT id,user_id,min(assigned_at) AS assigned_at FROM (` + relayLandingOwners + `) owners GROUP BY id,user_id
 ) q ON q.id=r.id
 WHERE r.deleted=0 AND (r.quota_user_id IS NOT NULL OR q.user_id IS NOT NULL)`

const quotaBindings = `SELECT engine_id,service_id,user_id,assigned_at,'relay' AS kind FROM (` + relayBillingBindings + `) rb
 UNION ALL SELECT engine_id,service_id,user_id,assigned_at,'subscription' AS kind FROM quota_subscription_services`

func (s *Store) RecordServiceUsage(ctx context.Context, node string, samples []*v1.TelemetryFull, afterSequence uint64) error {
	var tx *sql.Tx
	for _, sample := range samples {
		if sample == nil || sample.Sequence <= afterSequence || len(sample.ServiceActivity) == 0 {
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
			if err := recordQuotaCounter(ctx, tx, node, item, sample.SampledAt, time.Now()); err != nil {
				return err
			}
		}
	}
	if tx != nil {
		return tx.Commit()
	}
	return nil
}

func recordQuotaCounter(ctx context.Context, tx *sql.Tx, node string, item *v1.TelemetryEngineServiceActivity, sampled, clock time.Time) error {
	var user, kind, assigned, period string
	var day int
	var used int64
	var chargeable bool
	when := at(sampled)
	err := tx.QueryRowContext(ctx, `SELECT b.user_id,b.kind,b.assigned_at,q.reset_day,q.period_start,q.used_bytes,
	(e.status='running' AND e.run_intent='running' AND CAST(json_extract(j.value,'$.enabled') AS INTEGER)=1
	 AND NOT EXISTS(SELECT 1 FROM quota_service_masks m WHERE m.engine_id=b.engine_id AND m.service_id=b.service_id AND t.revision<=e.observed_revision))
	FROM (`+quotaBindings+`) b JOIN engines e ON e.id=b.engine_id JOIN engine_targets t ON t.engine_id=b.engine_id
	JOIN user_quotas q ON q.user_id=b.user_id AND q.kind=b.kind
	JOIN json_each(t.public_snapshot,'$.services') j ON json_extract(j.value,'$.id')=b.service_id
	WHERE e.node_id=? AND b.engine_id=? AND b.service_id=? AND e.observed_revision=? AND e.ownership='managed' AND b.assigned_at<=?
	AND NOT EXISTS(SELECT 1 FROM subscription_restore_engines z WHERE z.engine_id=e.id AND z.state!='matched')`, node, item.EngineID, item.ServiceID, item.Revision, when).Scan(&user, &kind, &assigned, &day, &period, &used, &chargeable)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var prevEpoch, prevSample, prevUser, prevAssignment string
	var prevTotal int64
	err = tx.QueryRowContext(ctx, `SELECT counter_epoch,total_bytes,sampled_at,user_id,assigned_at FROM service_quota_cursors WHERE engine_id=? AND service_id=?`, item.EngineID, item.ServiceID).Scan(&prevEpoch, &prevTotal, &prevSample, &prevUser, &prevAssignment)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if when <= prevSample {
		return nil
	}
	start := quotaPeriodStart(clock, day)
	total := int64(*item.Bytes)
	var delta int64
	// First observations, assignment changes and intervals straddling a
	// reset have no attributable baseline. New netfilter epochs start at zero.
	if chargeable && prevUser == user && prevAssignment == assigned && prevSample >= start && when >= start {
		if item.CounterEpoch != prevEpoch {
			delta = total
		} else if total >= prevTotal {
			delta = total - prevTotal
		} else {
			// A counter must remain monotone within its epoch.
			return nil
		}
	}
	if period < start || delta > 0 {
		if period < start {
			used = 0
			period = start
		}
		_, err = tx.ExecContext(ctx, `UPDATE user_quotas SET used_bytes=?,period_start=? WHERE user_id=? AND kind=?`, used+min(delta, math.MaxInt64-used), period, user, kind)
		if err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO service_quota_cursors(engine_id,service_id,user_id,kind,counter_epoch,total_bytes,sampled_at,assigned_at)
	VALUES(?,?,?,?,?,?,?,?) ON CONFLICT(engine_id,service_id) DO UPDATE SET user_id=excluded.user_id,kind=excluded.kind,counter_epoch=excluded.counter_epoch,total_bytes=excluded.total_bytes,sampled_at=excluded.sampled_at,assigned_at=excluded.assigned_at`, item.EngineID, item.ServiceID, user, kind, item.CounterEpoch, total, when, assigned)
	return err
}
