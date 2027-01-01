package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/vioira/viorka/internal/monitoring"
	"github.com/vioira/viorka/internal/realtime"
	v1 "github.com/vioira/viorka/protocol/v1"
)

var ErrHistoryClockRollback = monitoring.ErrPartitionClockRollback
var ErrHistoryOutsidePartitions = errors.New("history bucket outside retained partitions")
var ErrStaleHistorySnapshot = errors.New("history checkpoint would regress")

const historyTransactionBytes = 8 << 20

func historyWeek(t time.Time) int64 {
	t = t.UTC()
	day := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
	return day.AddDate(0, 0, -int(day.Weekday())).Unix()
}

// RotateTelemetryHistory is also called inside every save transaction. Running
// it on startup/maintenance makes missed weeks catch up without incoming data.
func (s *Store) RotateTelemetryHistory(ctx context.Context, now time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, rollback, err := rotateHistory(ctx, tx, now)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM metrics_history_replay WHERE bucket_start<?`, now.Add(-168*time.Hour).Unix()-300); err != nil {
		return err
	}
	// Bound work on the single writer even after a long downtime. Queries
	// apply the cutoff independently of this once-per-minute cleanup.
	if !rollback {
		if _, err := tx.ExecContext(ctx, `DELETE FROM member_traffic_hourly WHERE (user_id,kind,hour_start) IN
			(SELECT user_id,kind,hour_start FROM member_traffic_hourly WHERE hour_start<? ORDER BY hour_start LIMIT 1000)`,
			memberTrafficCutoff(now)); err != nil {
			return fmt.Errorf("expire member traffic: %w", err)
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	if rollback {
		return ErrHistoryClockRollback
	}
	return nil
}
func rotateHistory(ctx context.Context, tx *sql.Tx, now time.Time) (int64, bool, error) {
	week := historyWeek(now)
	var current int64
	err := tx.QueryRowContext(ctx, `SELECT week_start FROM metric_history_partitions WHERE role='current'`).Scan(&current)
	if errors.Is(err, sql.ErrNoRows) {
		_, err = tx.ExecContext(ctx, `INSERT INTO metric_history_partitions(role,week_start,schema_version) VALUES('current',?,1),('previous',?,1)`, week, week-604800)
		return week, false, err
	}
	if err != nil {
		return 0, false, err
	}
	var previous int64
	if err = tx.QueryRowContext(ctx, `SELECT week_start FROM metric_history_partitions WHERE role='previous'`).Scan(&previous); err != nil {
		return 0, false, err
	}
	if previous != current-604800 {
		return 0, false, errors.New("inconsistent history partition metadata")
	}
	if week <= current {
		return current, week < current, nil
	}
	if week-current == 604800 {
		// SQLite rewrites child FKs on parent rename. Drop oldest children first and
		// remove the old index name before creating a fresh current partition.
		for _, q := range []string{
			`DROP TABLE metrics_history_old`,
			`ALTER TABLE metrics_history RENAME TO metrics_history_old`,
			`DROP INDEX idx_metrics_history_time`,
			`CREATE INDEX idx_metrics_history_old_time ON metrics_history_old(bucket_start)`, historyCurrentDDL,
			`DROP TABLE tcp_probe_history_old`,
			`ALTER TABLE tcp_probe_history RENAME TO tcp_probe_history_old`,
			tcpHistoryDDL,
		} {
			if _, err = tx.ExecContext(ctx, q); err != nil {
				return 0, false, fmt.Errorf("rotate history: %w", err)
			}
		}
	} else {
		// Both physical partitions are older than the previous week; never relabel
		// multi-week-old observations as last week's data.
		for _, table := range []string{"metrics_history_old", "metrics_history", "tcp_probe_history_old", "tcp_probe_history"} {
			if _, err = tx.ExecContext(ctx, `DELETE FROM `+table); err != nil {
				return 0, false, err
			}
		}
	}
	_, err = tx.ExecContext(ctx, `UPDATE metric_history_partitions SET week_start=CASE role WHEN 'current' THEN CAST(? AS BIGINT) ELSE CAST(? AS BIGINT) END`, week, week-604800)
	return week, false, err
}
func historySuffix(start, week int64) (string, error) {
	if start >= week && start < week+604800 {
		return "", nil
	}
	if start >= week-604800 && start < week {
		return "_old", nil
	}
	return "", ErrHistoryOutsidePartitions
}

// SaveTelemetryHistory persists complete node snapshots and their watermarks in
// one transaction. No committed watermark can get ahead of its statistics.
func (s *Store) SaveTelemetryHistory(ctx context.Context, nodes []monitoring.NodeHistory, now time.Time) error {
	if len(nodes) > monitoring.MaxNodes {
		return errors.New("history node limit exceeded")
	}
	count, size := 0, 0
	seen := map[string]bool{}
	for _, node := range nodes {
		if node.Node == "" || len(node.Node) > 128 || seen[node.Node] || len(node.Checkpoints) > 16 || len(node.Addresses) > 2 {
			return errors.New("invalid history node snapshot")
		}
		keys := map[string]bool{}
		runs := map[string]bool{}
		for _, c := range node.Checkpoints {
			key := c.RunID + "/" + c.Group
			if keys[key] {
				return errors.New("duplicate history checkpoint")
			}
			keys[key] = true
			runs[c.RunID] = true
		}
		if len(runs) > 4 {
			return errors.New("history run limit exceeded")
		}
		seen[node.Node] = true
		count += len(node.Buckets) + len(node.TCPProbes)
		nodeBytes := node.EstimatedBytes()
		size += nodeBytes
		if nodeBytes > 4<<20 || size > historyTransactionBytes || count > 512 {
			return errors.New("history transaction budget exceeded")
		}
		starts := map[int64]bool{}
		for _, b := range node.Buckets {
			if b.Node != node.Node || starts[b.Start] {
				return errors.New("invalid history bucket")
			}
			if err := b.ValidateStatistics(); err != nil {
				return err
			}
			starts[b.Start] = true
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	week, _, err := rotateHistory(ctx, tx, now)
	if err != nil {
		return err
	}
	published := []string{}
	tcpChanges := []realtime.Change{}
	locationChanged := []string{}
	for _, node := range nodes {
		var exists int
		if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM nodes WHERE id=?`, node.Node).Scan(&exists); err != nil {
			return err
		}
		if exists == 0 {
			continue
		} // deletion wins; delayed flush cannot resurrect it
		for _, c := range node.Checkpoints {
			var seq uint64
			err = tx.QueryRowContext(ctx, `SELECT committed_sequence FROM metric_ingest_checkpoints WHERE node_id=? AND run_id=? AND metric_group=?`, node.Node, c.RunID, c.Group).Scan(&seq)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			if err == nil && seq > c.Sequence {
				return ErrStaleHistorySnapshot
			}
		}
		for i := range node.Buckets {
			b := &node.Buckets[i]
			b.UpdatedAt = now.UnixMilli()
			suffix, e := historySuffix(b.Start, week)
			if e != nil {
				return e
			}
			updates := historyUpdates
			if b.UptimeOnly() {
				updates = uptimeHistoryUpdates
			}
			_, err = tx.ExecContext(ctx, `INSERT INTO metrics_history`+suffix+` AS saved (`+historyColumns+`) VALUES (`+historyPlaceholders+`) ON CONFLICT(node_id,bucket_start) DO UPDATE SET `+updates, historyValues(b)...)
			if err != nil {
				return fmt.Errorf("save history bucket: %w", err)
			}
		}

		changedTCP, err := saveTCPHistory(ctx, tx, node, week)
		if err != nil {
			return err
		}
		tcpChanges = append(tcpChanges, changedTCP...)

		existing, e := tx.QueryContext(ctx, `SELECT run_id,metric_group FROM metric_ingest_checkpoints WHERE node_id=?`, node.Node)
		if e != nil {
			return e
		}
		type checkpointKey struct{ run, group string }
		obsolete := []checkpointKey{}
		for existing.Next() {
			var k checkpointKey
			if e = existing.Scan(&k.run, &k.group); e != nil {
				existing.Close()
				return e
			}
			keep := false
			for _, c := range node.Checkpoints {
				if c.RunID == k.run && c.Group == k.group {
					keep = true
					break
				}
			}
			if !keep {
				obsolete = append(obsolete, k)
			}
		}
		e = existing.Err()
		existing.Close()
		if e != nil {
			return e
		}
		for _, k := range obsolete {
			if _, e = tx.ExecContext(ctx, `DELETE FROM metric_ingest_checkpoints WHERE node_id=? AND run_id=? AND metric_group=?`, node.Node, k.run, k.group); e != nil {
				return e
			}
		}
		for _, c := range node.Checkpoints {
			_, err = tx.ExecContext(ctx, `INSERT INTO metric_ingest_checkpoints VALUES(?,?,?,?,?) ON CONFLICT(node_id,run_id,metric_group) DO UPDATE SET committed_sequence=excluded.committed_sequence,sampled_at=excluded.sampled_at`, node.Node, c.RunID, c.Group, c.Sequence, c.SampledAt)
			if err != nil {
				return err
			}
		}
		if v := node.System; v != nil {
			_, err = tx.ExecContext(ctx, `INSERT INTO node_system_info VALUES(?,?,?,?,?,?) ON CONFLICT(node_id) DO UPDATE SET os_id=excluded.os_id,os_name=excluded.os_name,os_version=excluded.os_version,sampled_at=excluded.sampled_at,unavailable=excluded.unavailable WHERE excluded.sampled_at>=node_system_info.sampled_at`, node.Node, v.OSID, v.OSName, v.OSVersion, v.SampledAt, v.Unavailable)
			if err != nil {
				return err
			}
		}
		changed, err := savePublicAddresses(ctx, tx, node.Node, node.Addresses)
		if err != nil {
			return err
		}
		if changed {
			locationChanged = append(locationChanged, node.Node)
		}

		published = append(published, node.Node)
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	for _, change := range tcpChanges {
		s.events.Publish(change)
	}
	for _, node := range published {
		s.events.Publish(realtime.Change{Kind: "history", NodeID: node})
	}
	for _, node := range locationChanged {
		s.events.Publish(realtime.Change{Kind: "node", NodeID: node})
	}
	return nil
}

func restoreHistoryBuckets(ctx context.Context, tx *sql.Tx, start, end int64) ([]monitoring.Bucket, error) {
	out := []monitoring.Bucket{}
	budget := 64 << 20
	for _, suffix := range []string{"_old", ""} {
		query := ` FROM metrics_history` + suffix + ` WHERE bucket_start>=? AND bucket_start<?`
		rows, err := tx.QueryContext(ctx, `SELECT `+historyColumns+query+` ORDER BY node_id,bucket_start LIMIT 32769`, start, end)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var b monitoring.Bucket
			if err = rows.Scan(historyTargets(&b)...); err != nil {
				rows.Close()
				return nil, err
			}
			if len(out) >= 32768 {
				rows.Close()
				return nil, errors.New("history recovery bucket limit exceeded")
			}
			budget -= 2048 + 2*(len(b.Node)+len(b.FilterRevision)+len(b.TrafficFilterRevision))
			if budget < 0 {
				rows.Close()
				return nil, errors.New("history read memory budget exceeded")
			}
			restoreHistoryBucket(&b)
			out = append(out, b)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Node == out[j].Node {
			return out[i].Start < out[j].Start
		}
		return out[i].Node < out[j].Node
	})
	return out, nil
}

// TelemetryHistory reads only new typed tables. Complete base buckets beginning
// within [start,end) are returned/merged; no invented boundary interpolation.
func (s *Store) TelemetryHistory(ctx context.Context, node string, start, end, now time.Time, period int) ([]monitoring.Bucket, error) {
	if node == "" || !end.After(start) || end.Sub(start) > 168*time.Hour || start.Before(now.Add(-168*time.Hour)) || end.After(now.Add(300*time.Second)) {
		return nil, errors.New("invalid telemetry history range")
	}
	switch period {
	case 30, 60, 180, 720, 1440, 3600, 5040:
	default:
		return nil, errors.New("invalid telemetry history resolution")
	}
	// A single ordered cursor covers both weekly partitions and the offline
	// summaries. Merge as rows arrive so the response budget bounds memory.
	from, until := start.Unix(), end.Unix()
	if start.Nanosecond() != 0 {
		from++
	}
	if end.Nanosecond() != 0 {
		until++
	}
	const where = " WHERE node_id=? AND bucket_start>=? AND bucket_start<?"
	// Replay rows use only the node, chart start and payload. Keep the three
	// timestamps and both non-nullable ratio counts populated.
	replayColumns := "node_id,chart_start,0," + strings.Repeat("NULL,", strings.Count(historyValueColumns, ",")-3) + "0,NULL,0,NULL,0"
	query := "SELECT " + historyColumns + ",'' AS replay FROM metrics_history_old" + where +
		" UNION ALL SELECT " + historyColumns + ",'' FROM metrics_history" + where +
		" UNION ALL SELECT " + replayColumns + ",payload FROM metrics_history_replay WHERE node_id=? AND chart_start>=? AND chart_start<? ORDER BY bucket_start,replay"
	rows, err := s.historyReader().QueryContext(ctx, query, node, from, until, node, from, until, node, from, until)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []monitoring.Bucket{}
	size := 0
	for rows.Next() {
		var b monitoring.Bucket
		var raw string
		if err := rows.Scan(append(historyTargets(&b), &raw)...); err != nil {
			return nil, err
		}
		if raw == "" {
			restoreHistoryBucket(&b)
		} else {
			var point v1.TelemetryHistoryBucket
			if len(raw) > 8192 || json.Unmarshal([]byte(raw), &point) != nil || point.Metrics == nil {
				return nil, v1.ErrTelemetryPayload
			}
			b = monitoring.ProjectHistoryReplay(node, &point)
			size += 8192
		}
		at := b.Start / int64(period) * int64(period)
		if len(out) == 0 || out[len(out)-1].Start != at {
			out = append(out, monitoring.Bucket{Node: node, Start: at})
			size += 2048 + 2*len(node)
		}
		if size > 32<<20 {
			return nil, errors.New("history response budget exceeded")
		}
		out[len(out)-1].Merge(b)
	}
	return out, rows.Err()
}

// RestoreTelemetryHistory returns committed buckets, checkpoints and assets
// together. The single Panel instance is the only owner of their mutation.
func (s *Store) RestoreTelemetryHistory(ctx context.Context, now time.Time) ([]monitoring.NodeHistory, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	buckets, err := restoreHistoryBuckets(ctx, tx, now.Add(-10*time.Minute).Unix(), now.Add(301*time.Second).Unix())
	if err != nil {
		return nil, err
	}
	nodes := map[string]*monitoring.NodeHistory{}
	get := func(id string) (*monitoring.NodeHistory, error) {
		if n := nodes[id]; n != nil {
			return n, nil
		}
		if len(nodes) >= monitoring.MaxNodes {
			return nil, errors.New("history node limit exceeded")
		}
		n := &monitoring.NodeHistory{Node: id}
		nodes[id] = n
		return n, nil
	}
	for _, b := range buckets {
		n, e := get(b.Node)
		if e != nil {
			return nil, e
		}
		n.Buckets = append(n.Buckets, b)
	}
	rows, err := tx.QueryContext(ctx, `SELECT node_id,run_id,metric_group,committed_sequence,sampled_at FROM metric_ingest_checkpoints`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id string
		var c monitoring.Checkpoint
		if err = rows.Scan(&id, &c.RunID, &c.Group, &c.Sequence, &c.SampledAt); err != nil {
			rows.Close()
			return nil, err
		}
		n, e := get(id)
		if e != nil {
			rows.Close()
			return nil, e
		}
		if len(n.Checkpoints) >= 16 {
			rows.Close()
			return nil, errors.New("checkpoint limit exceeded")
		}
		n.Checkpoints = append(n.Checkpoints, c)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	// Assets do not expire with history; load only these bounded active nodes.
	for _, n := range nodes {
		var v monitoring.SystemSnapshot
		err = tx.QueryRowContext(ctx, `SELECT os_id,os_name,os_version,sampled_at,unavailable FROM node_system_info WHERE node_id=?`, n.Node).Scan(&v.OSID, &v.OSName, &v.OSVersion, &v.SampledAt, &v.Unavailable)
		if err == nil {
			n.System = &v
		} else if !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		rows, err = tx.QueryContext(ctx, `SELECT family,address,sampled_at,unavailable FROM node_public_addresses WHERE node_id=?`, n.Node)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var a monitoring.AddressSnapshot
			if err = rows.Scan(&a.Family, &a.Address, &a.SampledAt, &a.Unavailable); err != nil {
				rows.Close()
				return nil, err
			}
			n.Addresses = append(n.Addresses, a)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
	}
	out := make([]monitoring.NodeHistory, 0, len(nodes))
	size := 0
	for _, n := range nodes {
		size += n.EstimatedBytes()
		if size > 64<<20 {
			return nil, errors.New("history restore memory budget exceeded")
		}
		out = append(out, *n)
	}
	return out, nil
}
