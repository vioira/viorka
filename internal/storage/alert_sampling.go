package storage

import (
	"context"
	"database/sql"
	"errors"

	"github.com/vioira/viorka/internal/alerts"
	"github.com/vioira/viorka/internal/auth"
	v1 "github.com/vioira/viorka/protocol/v1"
)

// Check the proposed rule against current desired settings, or the proposed
// settings against enabled rules. Neither preview updates alert state.
func (s *Store) CheckAlertSampling(ctx context.Context, q alerts.SamplingCheck, offset, limit int) (alerts.SamplingPage, error) {
	out := alerts.SamplingPage{Items: []alerts.SamplingRisk{}}
	if q.Validate() != nil || limit < 1 || limit > 50 || offset < 0 {
		return out, auth.ErrInvalid
	}
	add := func(risk alerts.SamplingRisk, affected bool) {
		if !affected {
			return
		}
		if out.Total >= offset && len(out.Items) < limit {
			out.Items = append(out.Items, risk)
		}
		out.Total++
	}
	if n := q.Node; n != nil {
		tx, err := s.reader().BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
		if err != nil {
			return out, err
		}
		defer tx.Rollback()
		var name string
		err = tx.QueryRowContext(ctx, "SELECT name FROM nodes WHERE id=?", n.ID).Scan(&name)
		if errors.Is(err, sql.ErrNoRows) {
			return out, auth.ErrNotFound
		}
		if err != nil {
			return out, err
		}
		cfg, err := readAlertConfig(ctx, tx)
		if err != nil {
			return out, err
		}
		categories, err := alertNodeCategories(ctx, tx, cfg.Rules, n.ID)
		if err != nil {
			return out, err
		}
		for _, r := range cfg.Rules {
			if r.Applies(n.ID, categories...) {
				add(r.SamplingRisk(n.ID, name, n.Settings()))
			}
		}
		return out, nil
	}

	draft := q.Rule
	r := alerts.Rule{Metric: draft.Metric, WindowMinutes: draft.WindowMinutes, Nodes: draft.Nodes, Categories: draft.Categories}
	scope, args := alertNodeScope(r)
	// A single ordered read including nodes without explicit telemetry settings.
	// Only the requested page of warnings is retained.
	c := v1.DefaultTelemetrySettings()
	rows, err := s.reader().QueryContext(ctx, `SELECT n.id,n.name,COALESCE(t.collection_seconds,?),COALESCE(t.http_report_seconds,?)
		FROM nodes n LEFT JOIN node_telemetry_settings t ON t.node_id=n.id WHERE 1=1`+scope+" ORDER BY n.id",
		append([]any{c.CollectionSeconds, c.HttpReportSeconds}, args...)...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, name string
		if err = rows.Scan(&id, &name, &c.CollectionSeconds, &c.HttpReportSeconds); err != nil {
			return out, err
		}
		add(r.SamplingRisk(id, name, c))
	}
	return out, rows.Err()
}
