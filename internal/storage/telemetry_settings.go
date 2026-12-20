package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"slices"
	"strings"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/inventory"
	"github.com/vioira/viorka/internal/realtime"
	v1 "github.com/vioira/viorka/protocol/v1"
)

// TelemetrySettings stores versioned desired telemetry settings. Absent rows
// represent the v3 defaults.
func (s *Store) TelemetrySettings(ctx context.Context, node string) (v1.TelemetrySettings, error) {
	settings, err := s.NodeTelemetrySettings(ctx, node)
	return settings.TelemetrySettings, err
}
func (s *Store) NodeTelemetrySettings(ctx context.Context, node string) (inventory.NodeTelemetrySettings, error) {
	return readTelemetrySettings(ctx, s.db, node)
}

// TrafficSettingsForNodes reads persisted settings even when no Agent has
// negotiated telemetry since startup.
func (s *Store) TrafficSettingsForNodes(ctx context.Context, nodes []string) (map[string]v1.TelemetryTrafficSettings, error) {
	out := make(map[string]v1.TelemetryTrafficSettings, len(nodes))
	if len(nodes) == 0 {
		return out, nil
	}
	args := make([]any, len(nodes))
	for i, node := range nodes {
		args[i] = node
	}
	rows, err := s.db.QueryContext(ctx, `SELECT n.id,COALESCE(t.traffic_json,'null') FROM nodes n
 LEFT JOIN node_telemetry_settings t ON t.node_id=n.id WHERE n.id IN (`+placeholders(len(args))+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, raw string
		if err = rows.Scan(&id, &raw); err != nil {
			return nil, err
		}
		var traffic *v1.TelemetryTrafficSettings
		if err = json.Unmarshal([]byte(raw), &traffic); err != nil {
			return nil, err
		}
		if traffic == nil {
			out[id] = v1.DefaultTrafficSettings()
		} else {
			out[id] = *traffic
		}
	}
	return out, rows.Err()
}

func readTelemetrySettings(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, node string) (inventory.NodeTelemetrySettings, error) {
	row := q.QueryRowContext(ctx, "SELECT n.id,"+telemetrySettingsColumns+" FROM nodes n LEFT JOIN node_telemetry_settings t ON t.node_id=n.id WHERE n.id=?", node)
	return scanTelemetrySettings(row, &node)
}

const telemetrySettingsColumns = `COALESCE(t.probe_method,'icmp'),t.revision,t.collection_seconds,t.http_report_seconds,t.wss_report_seconds,
	t.connection_mode,t.log_level,t.traffic_json,t.tcp_probe_json,
	COALESCE((SELECT tcp_probe_targets FROM system_settings WHERE id=1),'[]'),COALESCE((SELECT tcp_probe_names FROM system_settings WHERE id=1),'[]'),
	(SELECT tcp_probe_concurrency FROM system_settings WHERE id=1),(SELECT tcp_probe_low_resource_concurrency FROM system_settings WHERE id=1)`

// The column preceding telemetrySettingsColumns is the node ID or the
// publication's daily lookback for an already selected public node.
func scanTelemetrySettings(row interface{ Scan(...any) error }, key any) (inventory.NodeTelemetrySettings, error) {
	v := inventory.NodeTelemetrySettings{TelemetrySettings: v1.DefaultTelemetrySettings(), ProbeMethod: "icmp"}
	var revision, c, r, w, concurrency, lowResourceConcurrency sql.NullInt64
	var mode, level, traffic, probe sql.NullString
	var global, globalNames string
	err := row.Scan(key, &v.ProbeMethod, &revision, &c, &r, &w, &mode, &level, &traffic, &probe, &global, &globalNames, &concurrency, &lowResourceConcurrency)
	if errors.Is(err, sql.ErrNoRows) {
		return v, auth.ErrNotFound
	}
	if err != nil {
		return v, err
	}
	if revision.Valid {
		v.TelemetrySettings = v1.TelemetrySettings{Revision: uint64(revision.Int64), CollectionSeconds: uint64(c.Int64), HttpReportSeconds: uint64(r.Int64), WssReportSeconds: uint64(w.Int64), ConnectionMode: mode.String, LogLevel: level.String}
	}
	if traffic.Valid {
		if err = json.Unmarshal([]byte(traffic.String), &v.Traffic); err != nil {
			return v, err
		}
	}
	if probe.Valid {
		if err = json.Unmarshal([]byte(probe.String), &v.TcpProbe); err != nil {
			return v, err
		}
	} else {
		var targets []string
		if err = json.Unmarshal([]byte(global), &targets); err != nil {
			return v, err
		}
		var names []string
		if err = json.Unmarshal([]byte(globalNames), &names); err != nil {
			return v, err
		}
		if len(targets) > 0 {
			v.TcpProbe = &v1.TelemetryTCPProbeSettings{Targets: targets, Names: names, UseGlobal: true}
		}
	}
	if err := v.Validate(); err != nil {
		return v, err
	}
	v.ProbeSource = v.TcpProbe
	v.TcpProbe = inventory.EffectiveProbes(v.ProbeSource, v.ProbeMethod)
	// Project global limits independently of the editable target source.
	// Omit each Agent default to preserve the existing wire settings.
	custom := concurrency.Valid && concurrency.Int64 != v1.DefaultTCPProbeConcurrency
	customLow := lowResourceConcurrency.Valid && lowResourceConcurrency.Int64 != v1.DefaultLowResourceTCPProbeConcurrency
	if v.TcpProbe == nil && (custom || customLow) {
		v.TcpProbe = &v1.TelemetryTCPProbeSettings{UseGlobal: true, Targets: []string{}}
	}
	if custom {
		v.TcpProbe.Concurrency = uint64(concurrency.Int64)
	}
	if customLow {
		v.TcpProbe.LowResourceConcurrency = uint64(lowResourceConcurrency.Int64)
	}
	return v, v.Validate()
}
func (s *Store) SaveTelemetrySettings(ctx context.Context, actor, node string, v v1.TelemetrySettings) (v1.TelemetrySettings, error) {
	result, err := s.SaveNodeSettings(ctx, actor, node, nil, nil, nil, &v, "")
	if err != nil {
		return v, err
	}
	return *result.Telemetry, nil
}

func saveTelemetrySettingsTx(ctx context.Context, tx *sql.Tx, actor, node string, v v1.TelemetrySettings, method string) (inventory.NodeTelemetrySettings, error) {
	var empty inventory.NodeTelemetrySettings
	if method != "" && method != "tcp" && method != "icmp" {
		return empty, auth.ErrInvalid
	}
	if v.LogLevel == "" {
		v.LogLevel = "warn"
	}
	if v.Validate() != nil || v.Revision == math.MaxInt64 {
		return empty, auth.ErrInvalid
	}
	current, err := readTelemetrySettings(ctx, tx, node)
	if err != nil {
		return empty, err
	}
	if current.Revision != v.Revision {
		return empty, auth.ErrConflict
	}
	if p := v.TcpProbe; p != nil && (p.Concurrency != 0 || p.LowResourceConcurrency != 0) {
		// A client can round-trip effective settings, but may not override or
		// persist global limits in a node's editable probe source.
		effective := current.TcpProbe
		if effective == nil || (p.Concurrency != 0 && p.Concurrency != effective.Concurrency) ||
			(p.LowResourceConcurrency != 0 && p.LowResourceConcurrency != effective.LowResourceConcurrency) {
			return empty, auth.ErrInvalid
		}
		source := *p
		source.Concurrency, source.LowResourceConcurrency = 0, 0
		v.TcpProbe = &source
	}
	var probe any
	if v.TcpProbe != nil && !v.TcpProbe.UseGlobal {
		if method == "" {
			// A legacy client can send effective targets back when changing timing.
			// Retain the original ports and names on an unchanged probe configuration.
			effective := current.TcpProbe
			if effective != nil && !effective.UseGlobal && !slices.Equal(effective.Targets, current.ProbeSource.Targets) &&
				slices.EqualFunc(effective.Targets, v.TcpProbe.Targets, v1.SameProbeTarget) && slices.Equal(effective.Names, v.TcpProbe.Names) {
				v.TcpProbe = current.ProbeSource
				method = current.ProbeMethod
			} else if len(v.TcpProbe.Targets) > 0 {
				method = "tcp"
				for _, target := range v.TcpProbe.Targets {
					if strings.HasPrefix(target, v1.ICMPPrefix) {
						method = "icmp"
						break
					}
				}
			}
		}
		raw, err := json.Marshal(v.TcpProbe)
		if err != nil {
			return empty, err
		}
		probe = string(raw)
	}
	rawTraffic, err := json.Marshal(v.Traffic)
	if err != nil {
		return empty, err
	}
	updated, err := tx.ExecContext(ctx, `INSERT INTO node_telemetry_settings(node_id,revision,collection_seconds,http_report_seconds,wss_report_seconds,connection_mode,log_level,traffic_json,tcp_probe_json,probe_method) VALUES(?,?,?,?,?,?,?,?,?,NULLIF(?,'')) ON CONFLICT(node_id) DO UPDATE SET revision=excluded.revision,collection_seconds=excluded.collection_seconds,http_report_seconds=excluded.http_report_seconds,wss_report_seconds=excluded.wss_report_seconds,connection_mode=excluded.connection_mode,log_level=excluded.log_level,traffic_json=excluded.traffic_json,tcp_probe_json=excluded.tcp_probe_json,probe_method=COALESCE(excluded.probe_method,node_telemetry_settings.probe_method),result_json=NULL,probe_delivery=NULL,probe_concurrency_delivered=0 WHERE node_telemetry_settings.revision=?`, node, v.Revision+1, v.CollectionSeconds, v.HttpReportSeconds, v.WssReportSeconds, v.ConnectionMode, v.LogLevel, string(rawTraffic), probe, method, v.Revision)
	if err != nil {
		return empty, err
	}
	n, err := updated.RowsAffected()
	if err != nil {
		return empty, err
	}
	if n == 0 {
		return empty, auth.ErrConflict
	}
	if err = audit(ctx, tx, actor, "node.telemetry_settings.update", "node", node); err != nil {
		return empty, err
	}
	return readTelemetrySettings(ctx, tx, node)
}
func (s *Store) RecordTelemetrySettingsResult(ctx context.Context, node string, result v1.TelemetrySettingsResult) error {
	if result.Validate() != nil {
		return auth.ErrInvalid
	}
	raw, err := json.Marshal(result)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Materialize defaults only for an existing node; deletion cannot resurrect it.
	defaults := v1.DefaultTelemetrySettings()
	_, err = tx.ExecContext(ctx, `INSERT INTO node_telemetry_settings(node_id,revision,collection_seconds,http_report_seconds,wss_report_seconds,connection_mode) SELECT id,?,?,?,?,? FROM nodes WHERE id=? ON CONFLICT(node_id) DO NOTHING`, defaults.Revision, defaults.CollectionSeconds, defaults.HttpReportSeconds, defaults.WssReportSeconds, defaults.ConnectionMode, node)
	if err != nil {
		return err
	}
	changed, err := tx.ExecContext(ctx, `UPDATE node_telemetry_settings SET result_json=? WHERE node_id=? AND revision=? AND (result_json IS NULL OR json_extract(result_json,'$.state')!='applied')`, string(raw), node, result.Revision)
	if err != nil {
		return err
	}
	n, err := changed.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return nil
	}
	return s.commitChanges(tx, realtime.Change{Kind: "telemetry_settings_result", NodeID: node})
}
func (s *Store) TelemetrySettingsResult(ctx context.Context, node string) (*v1.TelemetrySettingsResult, error) {
	var raw sql.NullString
	err := s.db.QueryRowContext(ctx, `SELECT t.result_json FROM nodes n LEFT JOIN node_telemetry_settings t ON t.node_id=n.id WHERE n.id=?`, node).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, auth.ErrNotFound
	}
	if err != nil || !raw.Valid {
		return nil, err
	}
	var result v1.TelemetrySettingsResult
	if err = json.Unmarshal([]byte(raw.String), &result); err != nil {
		return nil, err
	}
	return &result, result.Validate()
}

// ReserveProbeDelivery binds a revision to the negotiated probe subset before
// the socket write. A user edit has already advanced the revision and cleared
// probe_delivery. Ordinary reconnects must preserve the revision and receipt.
func (s *Store) ReserveProbeDelivery(ctx context.Context, node string, expected uint64, delivery string, concurrencyDelivered bool) (uint64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var previous sql.NullString
	var previousConcurrency bool
	var revision uint64
	err = tx.QueryRowContext(ctx, `SELECT COALESCE(t.revision,1),t.probe_delivery,COALESCE(t.probe_concurrency_delivered,0) FROM nodes n
		LEFT JOIN node_telemetry_settings t ON t.node_id=n.id WHERE n.id=?`, node).Scan(&revision, &previous, &previousConcurrency)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, auth.ErrNotFound
	}
	if err != nil {
		return 0, err
	}
	if revision != expected {
		return 0, auth.ErrConflict
	}
	if previous.Valid && previous.String == delivery && previousConcurrency == concurrencyDelivered {
		return revision, nil
	}
	if previous.Valid {
		if revision == math.MaxInt64 {
			return 0, auth.ErrInvalid
		}
		revision++
	}
	d := v1.DefaultTelemetrySettings()
	changed, err := tx.ExecContext(ctx, `INSERT INTO node_telemetry_settings(node_id,revision,collection_seconds,http_report_seconds,wss_report_seconds,connection_mode,probe_delivery,probe_concurrency_delivered)
		VALUES(?,?,?,?,?,?,?,?) ON CONFLICT(node_id) DO UPDATE SET revision=excluded.revision,probe_delivery=excluded.probe_delivery,
			probe_concurrency_delivered=excluded.probe_concurrency_delivered,result_json=NULL
		WHERE node_telemetry_settings.revision=?`, node, revision, d.CollectionSeconds, d.HttpReportSeconds, d.WssReportSeconds, d.ConnectionMode, delivery, concurrencyDelivered, expected)
	if err != nil {
		return 0, err
	}
	if n, err := changed.RowsAffected(); err != nil {
		return 0, err
	} else if n != 1 {
		return 0, auth.ErrConflict
	}
	if !previous.Valid {
		return revision, tx.Commit()
	}
	return revision, s.commitChanges(tx, realtime.Change{Kind: "telemetry_settings", NodeID: node, Revision: revision})
}
