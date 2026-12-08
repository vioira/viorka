package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/inventory"
	"github.com/vioira/viorka/internal/realtime"
	v1 "github.com/vioira/viorka/protocol/v1"
	"math/big"
	"time"
)

func (s *Store) StatusVersion(ctx context.Context) (revision, categories int64, enabled bool, err error) {
	if err = ctx.Err(); err != nil {
		return
	}
	if v := s.monitoringCache.publication.Load(); v != nil {
		return v.revision, v.categories, v.enabled, nil
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return 0, 0, false, err
	}
	defer tx.Rollback()
	if v := s.monitoringCache.publication.Load(); v != nil {
		return v.revision, v.categories, v.enabled, nil
	}
	err = tx.QueryRowContext(ctx, "SELECT revision,category_revision,enabled FROM status_publication WHERE id=1").Scan(&revision, &categories, &enabled)
	if err == nil {
		s.monitoringCache.publication.Store(&publicationVersion{revision, categories, enabled})
	}
	return
}
func (s *Store) StatusPublication(ctx context.Context) (inventory.StatusPublication, error) {
	p := inventory.StatusPublication{Nodes: []inventory.PublishedNode{}}
	// Read the revision and all its members in the same statement.
	rows, err := s.db.QueryContext(ctx, `SELECT p.revision,p.enabled,p.show_billing,n.node_id,n.alias FROM status_publication p LEFT JOIN status_nodes n ON 1=1 WHERE p.id=1 ORDER BY n.position`)
	if err != nil {
		return p, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, alias sql.NullString
		if err = rows.Scan(&p.Revision, &p.Enabled, &p.ShowBilling, &id, &alias); err != nil {
			return p, err
		}
		if id.Valid {
			p.Nodes = append(p.Nodes, inventory.PublishedNode{ID: id.String, Alias: alias.String})
		}
	}
	return p, rows.Err()
}
func (s *Store) SaveStatusPublication(ctx context.Context, actor string, p inventory.StatusPublication) error {
	if err := p.Validate(); err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, "UPDATE status_publication SET enabled=?,show_billing=?,revision=revision+1 WHERE id=1 AND revision=?", p.Enabled, p.ShowBilling, p.Revision)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return auth.ErrConflict
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM status_nodes"); err != nil {
		return err
	}
	for i, node := range p.Nodes {
		result, err = tx.ExecContext(ctx, `INSERT INTO status_nodes(node_id,alias,position) SELECT id,?,? FROM nodes WHERE id=?`, node.Alias, i, node.ID)
		if err != nil {
			return err
		}
		n, err = result.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			return auth.ErrNotFound
		}
	}
	if err = audit(ctx, tx, actor, "status.publish", "settings", "public_status"); err != nil {
		return err
	}
	return s.commitChanges(tx, realtime.Change{Kind: "public_status"})
}
func (s *Store) StatusLifetime(ctx context.Context, node string, now time.Time) (*inventory.TrafficLifetime, error) {
	items, err := s.StatusLifetimes(ctx, []string{node}, now)
	return items[node], err
}

func (s *Store) StatusLifetimes(ctx context.Context, nodes []string, now time.Time) (map[string]*inventory.TrafficLifetime, error) {
	out := make(map[string]*inventory.TrafficLifetime)
	if len(nodes) == 0 {
		return out, nil
	}
	ids := make([]any, len(nodes))
	for i, id := range nodes {
		ids[i] = id
	}
	rows, err := s.db.QueryContext(ctx, `SELECT d.node_id,d.day_start,d.day_end,d.rx_bytes,d.tx_bytes,d.quality,d.sampled_at FROM node_daily_traffic d WHERE d.node_id IN (`+placeholders(len(ids))+`) AND `+latestDailyTraffic+` ORDER BY d.node_id,d.day_start`, ids...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var rx, tx, part big.Int
	var lastEnd, lastSample int64
	var previous string
	finish := func() {
		if total := out[previous]; total != nil {
			total.RX, total.TX = rx.String(), tx.String()
			total.Partial = total.Partial || lastEnd <= now.UnixMilli() || now.Sub(time.UnixMilli(lastSample)) > 5*time.Minute
		}
	}
	for rows.Next() {
		var id string
		var start, end, in, eg, quality, sample int64
		if err = rows.Scan(&id, &start, &end, &in, &eg, &quality, &sample); err != nil {
			return nil, err
		}
		if previous != id {
			finish()
			out[id] = &inventory.TrafficLifetime{Start: time.UnixMilli(start).UTC()}
			previous, lastEnd = id, 0
			rx.SetInt64(0)
			tx.SetInt64(0)
		}
		total := out[id]
		total.Partial = total.Partial || uint64(quality)&v1.DailyTrafficHistoryGap != 0 || (lastEnd != 0 && lastEnd != start)
		lastEnd, lastSample = end, sample
		rx.Add(&rx, part.SetInt64(in))
		tx.Add(&tx, part.SetInt64(eg))
	}
	finish()
	return out, rows.Err()
}

// StatusNodeData batches the nodes selected for publication or administrator preview.
func (s *Store) StatusNodeData(ctx context.Context, entries []inventory.PublishedNode, now time.Time) (map[string]inventory.StatusNodeData, error) {
	out := make(map[string]inventory.StatusNodeData, len(entries))
	if len(entries) == 0 {
		return out, nil
	}
	if len(entries) > 128 {
		return nil, auth.ErrInvalid
	}
	ids := make([]any, len(entries))
	nodeIDs := make([]string, len(entries))
	for i, entry := range entries {
		ids[i], nodeIDs[i] = entry.ID, entry.ID
	}
	in := " IN (" + placeholders(len(ids)) + ")"
	rows, err := s.db.QueryContext(ctx, nodeSelect+" WHERE id"+in, ids...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	nodes := make([]inventory.Node, 0, len(entries))
	for rows.Next() {
		node, err := scanNode(rows)
		if err != nil {
			return nil, err
		}
		nodes = append(nodes, node)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(nodes) != len(entries) {
		return nil, auth.ErrNotFound
	}
	if err := s.loadNodeCategories(ctx, nodes); err != nil {
		return nil, err
	}
	lifetime, err := s.StatusLifetimes(ctx, nodeIDs, now)
	if err != nil {
		return nil, err
	}
	for _, n := range nodes {
		out[n.ID] = inventory.StatusNodeData{Node: n, Lifetime: lifetime[n.ID]}
	}
	settings, err := s.db.QueryContext(ctx, "SELECT n.id,"+telemetrySettingsColumns+" FROM nodes n LEFT JOIN node_telemetry_settings t ON t.node_id=n.id WHERE n.id"+in, ids...)
	if err != nil {
		return nil, err
	}
	defer settings.Close()
	for settings.Next() {
		var id string
		cfg, err := scanTelemetrySettings(settings, &id)
		if err != nil {
			return nil, err
		}
		v := out[id]
		v.Probes = cfg.TcpProbe
		out[id] = v
	}
	return out, settings.Err()
}

// Check publication membership while reading the effective probe configuration
// so history cache hits never need to load the entire public directory.
func (s *Store) PublicHistoryProbes(ctx context.Context, id string, publication int64) (*v1.TelemetryTCPProbeSettings, error) {
	row := s.db.QueryRowContext(ctx, "SELECT n.id,"+telemetrySettingsColumns+` FROM nodes n
 JOIN status_nodes sn ON sn.node_id=n.id JOIN status_publication p ON p.id=1 AND p.enabled=1
 LEFT JOIN node_telemetry_settings t ON t.node_id=n.id WHERE n.id=? AND p.revision=?`, id, publication)
	cfg, err := scanTelemetrySettings(row, &id)
	return cfg.TcpProbe, err
}

func (s *Store) StatusRates(ctx context.Context) (inventory.ExchangeRates, error) {
	var r inventory.ExchangeRates
	var raw string
	err := s.db.QueryRowContext(ctx, "SELECT fetched_day,quotes FROM status_exchange_rates WHERE id=1").Scan(&r.Day, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return r, nil
	}
	if err == nil {
		err = json.Unmarshal([]byte(raw), &r.Quotes)
	}
	return r, err
}
func (s *Store) SaveStatusRates(ctx context.Context, r inventory.ExchangeRates) error {
	raw, err := json.Marshal(r.Quotes)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO status_exchange_rates(id,fetched_day,quotes) VALUES(1,?,?) ON CONFLICT(id) DO UPDATE SET fetched_day=excluded.fetched_day,quotes=excluded.quotes WHERE status_exchange_rates.fetched_day<=excluded.fetched_day`, r.Day, string(raw))
	return err
}
