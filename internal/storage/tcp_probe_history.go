package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/vioira/viorka/internal/monitoring"
	"github.com/vioira/viorka/internal/realtime"
	v1 "github.com/vioira/viorka/protocol/v1"
)

const tcpHistoryDDL = `CREATE TABLE tcp_probe_history (
 node_id TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
 bucket_start INTEGER NOT NULL CHECK(bucket_start>=0 AND bucket_start%60=0),
 sampled_at INTEGER NOT NULL CHECK(sampled_at>=bucket_start*1000 AND sampled_at<(bucket_start+60)*1000),
 targets_json TEXT NOT NULL CHECK(json_valid(targets_json) AND json_type(targets_json)='array' AND json_array_length(targets_json) BETWEEN 1 AND 30),
 PRIMARY KEY(node_id,bucket_start)
);
`

func saveTCPHistory(ctx context.Context, tx *sql.Tx, node monitoring.NodeHistory, week int64) ([]realtime.Change, error) {
	changes := []realtime.Change{}
	for _, p := range node.TCPProbes {
		suffix, err := historySuffix(p.BucketStart, week)
		if err != nil {
			return nil, err
		}
		if err := v1.ValidateTCPProbeResults(p.Targets); err != nil {
			return nil, err
		}
		raw, err := json.Marshal(p.Targets)
		if err != nil {
			return nil, err
		}
		result, err := tx.ExecContext(ctx, `INSERT INTO tcp_probe_history`+suffix+`
   (node_id,bucket_start,sampled_at,targets_json)
   VALUES(?,?,?,?) ON CONFLICT(node_id,bucket_start) DO UPDATE SET
   sampled_at=excluded.sampled_at,targets_json=excluded.targets_json
   WHERE excluded.sampled_at>tcp_probe_history`+suffix+`.sampled_at`, node.Node, p.BucketStart, p.SampledAt.UnixMilli(), string(raw))
		if err != nil {
			return nil, err
		}
		affected, err := result.RowsAffected()
		if err != nil {
			return nil, err
		}
		if affected > 0 {
			batch := p.TelemetryTCPProbeBatch
			batch.Targets = make([]*v1.TelemetryTCPProbe, len(p.Targets))
			for i, target := range p.Targets {
				copy := *target
				batch.Targets[i] = &copy
			}
			batch.SampledAt = time.UnixMilli(batch.SampledAt.UnixMilli()).UTC()
			changes = append(changes, realtime.Change{Kind: "tcp_history", NodeID: node.Node, TCPProbe: &batch})
		}
	}
	return changes, nil
}

// Select the latest complete snapshot per display bucket, never average overlapping windows.
func (s *Store) TCPProbeHistory(ctx context.Context, node string, allowed []string, start, end, now time.Time, period int) (monitoring.TCPHistory, error) {
	out := monitoring.TCPHistory{Start: start.UTC(), End: end.UTC(), PeriodSeconds: period, Points: []monitoring.TCPHistoryPoint{}}
	if err := monitoring.ValidateTCPHistoryRange(start, end, now, period); err != nil {
		return out, err
	}
	if len(allowed) == 0 {
		return out, nil
	}
	targetsJSON, err := json.Marshal(allowed)
	if err != nil {
		return out, err
	}
	query := `WITH allowed AS (SELECT value FROM json_each(?)), raw AS (
 SELECT * FROM tcp_probe_history WHERE node_id=? AND bucket_start>=? AND bucket_start<=? AND sampled_at>=? AND sampled_at<?
 UNION ALL
 SELECT * FROM tcp_probe_history_old WHERE node_id=? AND bucket_start>=? AND bucket_start<=? AND sampled_at>=? AND sampled_at<?
 ), ranked AS (
 SELECT *,row_number() OVER (PARTITION BY bucket_start/? ORDER BY sampled_at DESC) AS position FROM raw
 WHERE EXISTS (SELECT 1 FROM json_each(targets_json) probe WHERE json_extract(probe.value,'$.target') IN (SELECT value FROM allowed))
 ) SELECT bucket_start/?*?,sampled_at,targets_json
 FROM ranked WHERE position=1 ORDER BY bucket_start LIMIT 240`
	args := []any{string(targetsJSON)}
	for range 2 {
		args = append(args, node, start.Unix()/60*60, end.Unix()/60*60, start.UnixMilli(), end.UnixMilli())
	}
	args = append(args, period, period, period)
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var point monitoring.TCPHistoryPoint
		var raw string
		var sampled int64
		if err := rows.Scan(&point.BucketStart, &sampled, &raw); err != nil {
			return out, err
		}
		point.SampledAt = time.UnixMilli(sampled).UTC()
		probes, err := decodeTCPObservations(raw)
		if err != nil {
			return out, err
		}
		for _, probe := range probes {
			if slices.Contains(allowed, probe.Target) {
				point.Targets = append(point.Targets, probe)
			}
		}
		out.Points = append(out.Points, point)
	}
	return out, rows.Err()
}

func decodeTCPObservations(raw string) ([]*v1.TelemetryTCPProbe, error) {
	var probes []*v1.TelemetryTCPProbe
	if err := json.Unmarshal([]byte(raw), &probes); err != nil {
		return nil, err
	}
	if len(probes) == 0 {
		return nil, errors.New("empty stored TCP observation")
	}
	return probes, v1.ValidateTCPProbeResults(probes)
}
