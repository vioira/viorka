package storage

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"strconv"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/monitoring"
	"github.com/vioira/viorka/internal/realtime"
	v1 "github.com/vioira/viorka/protocol/v1"
)

func (s *Store) SaveDailyTraffic(ctx context.Context, node string, records []*v1.TelemetryDailyTraffic) ([]*v1.TelemetryDailyTrafficAck, error) {
	return s.saveDailyTraffic(ctx, node, records, false)
}

func (s *Store) ReconcileDailyTraffic(ctx context.Context, node string, records []*v1.TelemetryDailyTraffic) ([]*v1.TelemetryDailyTrafficAck, error) {
	return s.saveDailyTraffic(ctx, node, records, true)
}

func (s *Store) saveDailyTraffic(ctx context.Context, node string, records []*v1.TelemetryDailyTraffic, reconcile bool) ([]*v1.TelemetryDailyTrafficAck, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var registration string
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(enrollment_used_at,'') FROM nodes WHERE id=?`, node).Scan(&registration); err != nil {
		return nil, err
	}
	changed := false
	acks := make([]*v1.TelemetryDailyTrafficAck, 0, len(records))
	for _, d := range records {
		if d == nil || d.Validate() != nil {
			return nil, v1.ErrTelemetryPayload
		}
		ack := &v1.TelemetryDailyTrafficAck{DayStart: d.DayStart, Revision: d.Revision}
		updated, err := saveDailyRecord(ctx, tx, node, registration, *d, reconcile, ack)
		if err != nil {
			var conflict *monitoring.DailyTrafficConflictError
			if !reconcile || !errors.As(err, &conflict) {
				return nil, err
			}
			ack.Conflict = conflict.Reason
		}
		changed = changed || updated
		acks = append(acks, ack)
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	if changed {
		s.events.Publish(realtime.Change{Kind: "history", NodeID: node, DailyTraffic: true})
	}
	return acks, nil
}

func saveDailyRecord(ctx context.Context, tx *sql.Tx, node, registration string, d v1.TelemetryDailyTraffic, reconcile bool, ack *v1.TelemetryDailyTrafficAck) (bool, error) {
	rx, _ := strconv.ParseInt(d.RXBytes, 10, 64)
	sent, _ := strconv.ParseInt(d.TXBytes, 10, 64)
	var end, oldRX, oldTX, at int64
	var rev, quality uint64
	start := d.DayStart.UnixMilli()
	err := tx.QueryRowContext(ctx, `SELECT day_end,rx_bytes,tx_bytes,sampled_at,revision,quality FROM node_daily_traffic WHERE node_id=? AND registration_at=? AND day_start=?`, node, registration, start).Scan(&end, &oldRX, &oldTX, &at, &rev, &quality)
	if errors.Is(err, sql.ErrNoRows) {
		var overlaps int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM node_daily_traffic WHERE node_id=? AND registration_at=? AND day_start<? AND day_end>?`, node, registration, d.DayEnd.UnixMilli(), start).Scan(&overlaps); err != nil {
			return false, err
		}
		if overlaps > 0 {
			return false, &monitoring.DailyTrafficConflictError{Reason: "overlapping_interval"}
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO node_daily_traffic(node_id,registration_at,day_start,day_end,rx_bytes,tx_bytes,sampled_at,revision,quality) VALUES(?,?,?,?,?,?,?,?,?)`, node, registration, start, d.DayEnd.UnixMilli(), rx, sent, d.SampledAt.UnixMilli(), d.Revision, d.Quality)
		return err == nil, err
	}
	if err != nil {
		return false, err
	}
	// Legacy Agents use an ordinary ACK for every stale revision.
	if !reconcile && d.Revision < rev {
		return false, nil
	}
	if d.DayEnd.UnixMilli() != end {
		if !reconcile && d.Revision == rev {
			return false, &monitoring.DailyTrafficConflictError{Reason: "same_revision_different_content"}
		}
		return false, &monitoring.DailyTrafficConflictError{Reason: "day_end_changed"}
	}
	if reconcile && (rx < oldRX || sent < oldTX) {
		rx, sent = max(rx, oldRX), max(sent, oldTX)
		d.RXBytes, d.TXBytes = strconv.FormatInt(rx, 10), strconv.FormatInt(sent, 10)
		d.SampledAt = time.UnixMilli(max(at, d.SampledAt.UnixMilli())).UTC()
		d.Quality |= quality
		d.Revision = max(rev, d.Revision)
		if d.Revision == rev && (rx != oldRX || sent != oldTX || d.SampledAt.UnixMilli() != at || d.Quality != quality) {
			if rev == math.MaxInt64 {
				return false, &monitoring.DailyTrafficConflictError{Reason: "revision_exhausted"}
			}
			d.Revision++
		}
		ack.Correction = &d
	}
	if d.Revision < rev {
		return false, nil
	}
	if d.Revision == rev {
		if rx != oldRX || sent != oldTX || d.SampledAt.UnixMilli() != at || d.Quality != quality {
			return false, &monitoring.DailyTrafficConflictError{Reason: "same_revision_different_content"}
		}
		return false, nil
	}
	switch {
	case rx < oldRX || sent < oldTX:
		return false, &monitoring.DailyTrafficConflictError{Reason: "counter_regression"}
	case d.SampledAt.UnixMilli() < at:
		return false, &monitoring.DailyTrafficConflictError{Reason: "sample_time_regression"}
	case d.Quality&quality != quality:
		return false, &monitoring.DailyTrafficConflictError{Reason: "quality_regression"}
	}
	_, err = tx.ExecContext(ctx, `UPDATE node_daily_traffic SET rx_bytes=?,tx_bytes=?,sampled_at=?,revision=?,quality=? WHERE node_id=? AND registration_at=? AND day_start=?`, rx, sent, d.SampledAt.UnixMilli(), d.Revision, d.Quality, node, registration, start)
	return err == nil, err
}

// A newly registered Agent owns a separate cumulative ledger. Keep old records,
// but display only the newest registration for overlapping reporting intervals.
const newerDailyTraffic = `SELECT 1 FROM node_daily_traffic newer WHERE newer.node_id=d.node_id AND newer.registration_at>d.registration_at AND newer.day_start<d.day_end AND newer.day_end>d.day_start`
const latestDailyTraffic = `NOT EXISTS (` + newerDailyTraffic + `)`

// Bound SQLite's interval index scan only for the overview. Keep the 26-hour
// limit in sync with node_daily_traffic's CHECK and TelemetryDailyTraffic.Validate.
// A newer interval starting exactly 26 hours earlier can only touch this one.
const latestSQLiteOverviewTraffic = `NOT EXISTS (` + newerDailyTraffic + ` AND newer.day_start > d.day_start - 93600000)`

const dailyTrafficFields = "d.day_start,d.day_end,d.rx_bytes,d.tx_bytes,d.sampled_at,d.revision,d.quality"

func scanDailyTraffic(rows *sql.Rows, keys ...any) (*v1.TelemetryDailyTraffic, error) {
	var d v1.TelemetryDailyTraffic
	var start, end, sampled, rx, tx int64
	if err := rows.Scan(append(keys, &start, &end, &rx, &tx, &sampled, &d.Revision, &d.Quality)...); err != nil {
		return nil, err
	}
	d.DayStart = time.UnixMilli(start).UTC()
	d.DayEnd = time.UnixMilli(end).UTC()
	d.SampledAt = time.UnixMilli(sampled).UTC()
	d.RXBytes = strconv.FormatInt(rx, 10)
	d.TXBytes = strconv.FormatInt(tx, 10)
	return &d, nil
}

// CurrentDailyTraffic preserves each Agent's reporting interval, including timezone changes
// and overlapping registrations, using one snapshot across the requested nodes.
func (s *Store) CurrentDailyTraffic(ctx context.Context, nodes []string, at time.Time) (map[string]*v1.TelemetryDailyTraffic, error) {
	if len(nodes) > monitoring.MaxNodes {
		return nil, auth.ErrInvalid
	}
	out := make(map[string]*v1.TelemetryDailyTraffic, len(nodes))
	if len(nodes) == 0 {
		return out, nil
	}
	args := make([]any, 0, len(nodes)+2)
	for _, node := range nodes {
		args = append(args, node)
	}
	args = append(args, at.UnixMilli(), at.UnixMilli())
	rows, err := s.reader().QueryContext(ctx, "SELECT d.node_id,"+dailyTrafficFields+" FROM node_daily_traffic d WHERE d.node_id IN ("+placeholders(len(nodes))+") AND d.day_start<=? AND d.day_end>? AND "+latestDailyTraffic+" ORDER BY d.node_id,d.day_start", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var node string
		record, err := scanDailyTraffic(rows, &node)
		if err != nil {
			return nil, err
		}
		out[node] = record
	}
	return out, rows.Err()
}

// DailyTraffic returns intervals intersecting [start,end), ordered chronologically.
func (s *Store) DailyTraffic(ctx context.Context, node string, start, end time.Time) ([]*v1.TelemetryDailyTraffic, error) {
	rows, err := s.reader().QueryContext(ctx, `SELECT `+dailyTrafficFields+` FROM node_daily_traffic d WHERE d.node_id=? AND d.day_start<? AND d.day_end>? AND `+latestDailyTraffic+` ORDER BY d.day_start LIMIT 367`, node, end.UnixMilli(), start.UnixMilli())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]*v1.TelemetryDailyTraffic, 0)
	for rows.Next() {
		record, err := scanDailyTraffic(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, record)
	}
	return out, rows.Err()
}
