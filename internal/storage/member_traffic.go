package storage

import (
	"context"
	"database/sql"
	"fmt"
	"math/bits"
	"time"
)

const memberTrafficHours = 2160

func memberTrafficCutoff(clock time.Time) int64 {
	return clock.Truncate(time.Hour).Add(-(memberTrafficHours - 1) * time.Hour).Unix()
}

// A charge is bounded by the remaining int64 headroom in the quota row.
// Estimates and late settlements are subsets, never additional charges.
type trafficBytes struct {
	upload, download, undirected int64
}

func (b trafficBytes) total() int64 { return b.upload + b.download + b.undirected }

type trafficSource int

const (
	continuousCounter trafficSource = iota
	newCounterEpoch
	retiredCounter
	missingCounter
)

type trafficPart struct {
	hour int64
	trafficBytes
	estimated, delayed, observed, gap bool
}

// Fractional bytes are carried into the last hour, independently by direction.
// The product may exceed 64 bits even for a short sampling interval.
func trafficFraction(n int64, elapsed, interval time.Duration) int64 {
	hi, lo := bits.Mul64(uint64(n), uint64(elapsed))
	q, _ := bits.Div64(hi, lo, uint64(interval))
	return int64(q)
}

func splitMemberTraffic(start, end time.Time, source trafficSource, charge trafficBytes) []trafficPart {
	firstHour := start.Truncate(time.Hour)
	boundary := firstHour.Add(time.Hour)
	if source != continuousCounter || !end.After(start) || (end.After(boundary) && end.Sub(start) > quotaMeterMaxAge) {
		// A missing interval alone never establishes an observed zero.
		known := charge.total() != 0
		return []trafficPart{{hour: end.Truncate(time.Hour).Unix(), trafficBytes: charge, delayed: known, observed: known, gap: true}}
	}
	// [start, end) ending exactly on the hour belongs to the earlier hour.
	if !end.After(boundary) {
		return []trafficPart{{hour: firstHour.Unix(), trafficBytes: charge, observed: true}}
	}
	fraction := func(n int64) int64 { return trafficFraction(n, boundary.Sub(start), end.Sub(start)) }
	first := trafficBytes{fraction(charge.upload), fraction(charge.download), fraction(charge.undirected)}
	last := trafficBytes{charge.upload - first.upload, charge.download - first.download, charge.undirected - first.undirected}
	return []trafficPart{
		{hour: firstHour.Unix(), trafficBytes: first, observed: true, estimated: true},
		{hour: boundary.Unix(), trafficBytes: last, observed: true, estimated: true},
	}
}

// Call only after the meter has accepted a charge (including a genuine zero)
// or identified a specific gap. The quota, receipt/cursor and these rows all
// belong to the caller's transaction.
func recordMemberTrafficTx(ctx context.Context, tx *sql.Tx, user, kind, previous string, sampled, clock time.Time, source trafficSource, charge trafficBytes) error {
	var start time.Time
	if previous != "" {
		var err error
		start, err = time.Parse(time.RFC3339Nano, previous)
		if err != nil {
			return fmt.Errorf("parse previous member traffic sample: %w", err)
		}
	}
	// Draining relay sessions and retired credentials can outlive deletion.
	query := `SELECT enabled_at_ms, EXISTS(SELECT 1 FROM users WHERE id=? AND role='member' AND deleted_at='')`
	args := []any{user}
	// Even a no-op UPSERT locks the PostgreSQL row. Reuse the coverage read
	// to skip it for repeated idle samples wholly inside an observed hour.
	hour := start.Truncate(time.Hour)
	if source == continuousCounter && charge.total() == 0 && sampled.After(start) && !sampled.After(hour.Add(time.Hour)) {
		query += ` AND (enabled_at_ms>? OR NOT EXISTS(SELECT 1 FROM member_traffic_hourly
			WHERE user_id=? AND kind=? AND hour_start=? AND has_observation=1))`
		args = append(args, start.UnixMilli(), user, kind, hour.Unix())
	}
	var enabledMS int64
	var needed bool
	if err := tx.QueryRowContext(ctx, query+` FROM member_traffic_coverage WHERE id=1`, args...).Scan(&enabledMS, &needed); err != nil {
		return fmt.Errorf("read member traffic coverage: %w", err)
	}
	if !needed {
		return nil
	}
	enabled := time.UnixMilli(enabledMS)
	if sampled.Before(enabled) {
		// A late reading can predate migration. Only its newly billed delta
		// belongs in history, at settlement, never the old quota balance.
		sampled = clock
	}
	if start.Before(enabled) {
		source = newCounterEpoch
		start = enabled
	}
	for _, part := range splitMemberTraffic(start, sampled, source, charge) {
		var gapHours int64
		if part.gap && !start.IsZero() && start.Truncate(time.Hour).Unix() < part.hour {
			// Update existing contributions, and remember the span on the ending
			// hour. A different meter may report an earlier hour later. Do not
			// create hourly rows for every hour of a long outage.
			gapHours = min(memberTrafficHours-1, (part.hour-start.Truncate(time.Hour).Unix())/3600)
			if _, err := tx.ExecContext(ctx, `UPDATE member_traffic_hourly SET has_gap=1
                WHERE user_id=? AND kind=? AND hour_start>=? AND hour_start<? AND has_gap=0`,
				user, kind, part.hour-gapHours*3600, part.hour); err != nil {
				return fmt.Errorf("mark member traffic gap: %w", err)
			}
		}
		var estimated, delayed int64
		if part.estimated {
			estimated = part.total()
		}
		if part.delayed {
			delayed = part.total()
		}
		// A first observation can turn a gap-only row into known usage.
		_, err := tx.ExecContext(ctx, `INSERT INTO member_traffic_hourly
          (user_id,kind,hour_start,upload_bytes,download_bytes,undirected_bytes,estimated_bytes,delayed_bytes,
           has_observation,has_estimate,has_gap,last_recorded_at,preceding_gap_hours)
          VALUES(?,?,?,?,?,?,?,?,?,?,CASE WHEN ?=1 OR EXISTS (
              SELECT 1 FROM member_traffic_hourly
              WHERE user_id=? AND kind=? AND hour_start>? AND hour_start-preceding_gap_hours*3600<=?
          ) THEN 1 ELSE 0 END,?,?)
          ON CONFLICT(user_id,kind,hour_start) DO UPDATE SET
           upload_bytes=member_traffic_hourly.upload_bytes+excluded.upload_bytes,
           download_bytes=member_traffic_hourly.download_bytes+excluded.download_bytes,
           undirected_bytes=member_traffic_hourly.undirected_bytes+excluded.undirected_bytes,
           estimated_bytes=member_traffic_hourly.estimated_bytes+excluded.estimated_bytes,
           delayed_bytes=member_traffic_hourly.delayed_bytes+excluded.delayed_bytes,
           has_observation=max(member_traffic_hourly.has_observation,excluded.has_observation),
           has_estimate=max(member_traffic_hourly.has_estimate,excluded.has_estimate),
           has_gap=max(member_traffic_hourly.has_gap,excluded.has_gap),
           preceding_gap_hours=max(member_traffic_hourly.preceding_gap_hours,excluded.preceding_gap_hours),
           last_recorded_at=max(member_traffic_hourly.last_recorded_at,excluded.last_recorded_at)
          WHERE excluded.upload_bytes+excluded.download_bytes+excluded.undirected_bytes>0
             OR excluded.has_observation>member_traffic_hourly.has_observation
             OR excluded.has_estimate>member_traffic_hourly.has_estimate
             OR excluded.has_gap>member_traffic_hourly.has_gap
             OR excluded.preceding_gap_hours>member_traffic_hourly.preceding_gap_hours`,
			user, kind, part.hour, part.upload, part.download, part.undirected, estimated, delayed,
			part.observed, part.estimated, part.gap, user, kind, part.hour, part.hour, sampled.Unix(), gapHours)
		if err != nil {
			return fmt.Errorf("save member traffic hour: %w", err)
		}
	}
	return nil
}
