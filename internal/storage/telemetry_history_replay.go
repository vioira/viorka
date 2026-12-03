package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/vioira/viorka/internal/monitoring"
	v1 "github.com/vioira/viorka/protocol/v1"
)

// SaveTelemetryHistoryReplay commits all buckets together. The immutable
// payload survives both a missing WSS receipt and a Panel restart. A node
// owns one summary per time bucket. Matching its run ID and payload distinguishes
// a retransmission from a conflicting claim after a process restart.
func (s *Store) SaveTelemetryHistoryReplay(ctx context.Context, node, run string, points []*v1.TelemetryHistoryBucket, now time.Time) (uint64, uint64, error) {
	if node == "" || len(node) > 128 || len(run) != 36 {
		return 0, 0, v1.ErrTelemetryPayload
	}
	if err := v1.ValidateTelemetryHistory(points, now); err != nil {
		return 0, 0, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, err
	}
	defer tx.Rollback()
	var accepted, duplicates uint64
	for _, point := range points {
		raw, err := json.Marshal(point)
		if err != nil || len(raw) > 8192 {
			return 0, 0, v1.ErrTelemetryPayload
		}
		chartStart := point.LastSampledAt.UTC().Truncate(30 * time.Second).Unix()
		result, err := tx.ExecContext(ctx, `INSERT INTO metrics_history_replay(node_id,bucket_start,chart_start,run_id,payload)
			SELECT id,?,?,?,? FROM nodes WHERE id=? ON CONFLICT(node_id,bucket_start) DO NOTHING`, point.Start, chartStart, run, string(raw), node)
		if err != nil {
			return 0, 0, err
		}
		inserted, err := result.RowsAffected()
		if err != nil {
			return 0, 0, err
		}
		if inserted == 1 {
			accepted++
			continue
		}
		var existingRun, payload string
		err = tx.QueryRowContext(ctx, `SELECT run_id,payload FROM metrics_history_replay WHERE node_id=? AND bucket_start=?`, node, point.Start).Scan(&existingRun, &payload)
		if errors.Is(err, sql.ErrNoRows) {
			return 0, 0, monitoring.ErrTelemetryRun
		}
		if err != nil {
			return 0, 0, err
		}
		if existingRun != run || payload != string(raw) {
			return 0, 0, v1.ErrTelemetryPayload
		}
		duplicates++
	}
	if err = tx.Commit(); err != nil {
		return 0, 0, err
	}
	return accepted, duplicates, nil
}

func loadHistoryReplay(ctx context.Context, reader historyReader, node string, start, end int64) ([]monitoring.Bucket, error) {
	rows, err := reader.QueryContext(ctx, `SELECT payload FROM metrics_history_replay
		WHERE node_id=? AND chart_start>=? AND chart_start<? ORDER BY chart_start LIMIT 129`, node, start, end)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var replay []monitoring.Bucket
	for rows.Next() {
		var raw string
		var point v1.TelemetryHistoryBucket
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		if len(replay) >= 128 || len(raw) > 8192 || json.Unmarshal([]byte(raw), &point) != nil || point.Metrics == nil {
			return nil, v1.ErrTelemetryPayload
		}
		replay = append(replay, monitoring.ProjectHistoryReplay(node, &point))
	}
	return replay, rows.Err()
}
