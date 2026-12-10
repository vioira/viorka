package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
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
	items, err := s.TCPProbeHistories(ctx, map[string][]string{node: allowed}, start, end, now, period)
	return items[node], err
}

func (s *Store) TCPProbeHistories(ctx context.Context, targets map[string][]string, start, end, now time.Time, period int) (map[string]monitoring.TCPHistory, error) {
	if err := monitoring.ValidateTCPHistoryRange(start, end, now, period); err != nil {
		return nil, err
	}
	out := make(map[string]monitoring.TCPHistory, len(targets))
	allowed := make(map[string]map[string]bool, len(targets))
	var ids []any
	for id, list := range targets {
		out[id] = monitoring.TCPHistory{Start: start.UTC(), End: end.UTC(), PeriodSeconds: period, Points: []monitoring.TCPHistoryPoint{}}
		if len(list) == 0 {
			continue
		}
		ids = append(ids, id)
		keep := make(map[string]bool, len(list))
		for _, target := range list {
			keep[target] = true
		}
		allowed[id] = keep
	}
	if len(ids) == 0 {
		return out, nil
	}
	where := " WHERE node_id IN (" + placeholders(len(ids)) + ") AND bucket_start>=? AND bucket_start<=? AND sampled_at>=? AND sampled_at<?"
	query := "SELECT node_id,bucket_start,sampled_at,targets_json FROM tcp_probe_history_old" + where +
		" UNION ALL SELECT node_id,bucket_start,sampled_at,targets_json FROM tcp_probe_history" + where + " ORDER BY node_id,bucket_start"
	var args []any
	for range 2 {
		args = append(args, ids...)
		args = append(args, start.Unix()/60*60, end.Unix()/60*60, start.UnixMilli(), end.UnixMilli())
	}
	rows, err := s.historyReader().QueryContext(ctx, query, args...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var bucket, sampled int64
		var raw, id string
		if err := rows.Scan(&id, &bucket, &sampled, &raw); err != nil {
			return out, err
		}
		probes, err := decodeTCPObservations(raw)
		if err != nil {
			return out, err
		}
		filtered := probes[:0]
		for _, probe := range probes {
			if allowed[id][probe.Target] {
				filtered = append(filtered, probe)
			}
		}
		if len(filtered) == 0 {
			continue
		}
		bucket = bucket / int64(period) * int64(period)
		history := out[id]
		if len(history.Points) == 0 || history.Points[len(history.Points)-1].BucketStart != bucket {
			history.Points = append(history.Points, monitoring.TCPHistoryPoint{BucketStart: bucket})
		}
		history.Points[len(history.Points)-1].AddMinute(v1.TelemetryTCPProbeBatch{SampledAt: time.UnixMilli(sampled).UTC(), Targets: filtered})
		out[id] = history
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
