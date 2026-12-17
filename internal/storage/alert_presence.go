package storage

import (
	"context"
	"database/sql"
	"time"

	"github.com/vioira/viorka/internal/alerts"
)

// Disabling the built-in rule cancels its timer without ending the outage
// tracked by custom rules. Scheduling and status must use the same clock.
func offlineSinceColumn(r alerts.Rule) string {
	if r.ID == alerts.Builtin {
		return "n.offline_alert_since"
	}
	return "n.outage_since"
}

func dueOfflineRule(r alerts.Rule, now time.Time) (col string, query string, args []any) {
	col = offlineSinceColumn(r)
	query = " FROM nodes n LEFT JOIN alert_states s ON s.node_id=n.id AND s.rule_id=? WHERE n.state='offline' AND " + col + "<=? AND (coalesce(s.started_ms,0)=0 OR (? > 0 AND s.last_sent_ms<=?))"
	args = []any{r.ID, at(now.Add(-time.Duration(r.WindowMinutes) * time.Minute)), r.RepeatMinutes, now.Add(-time.Duration(r.RepeatMinutes) * time.Minute).UnixMilli()}
	scope, selected := alertNodeScope(r)
	query += scope
	args = append(args, selected...)
	return
}

func (s *Store) offlineRulesDue(ctx context.Context, tx *sql.Tx, now time.Time) (bool, error) {
	cfg, e := s.cachedAlertConfig(ctx, tx)
	if e != nil {
		return false, e
	}
	changed := false
	remaining := 100
	for _, r := range cfg.Rules {
		if remaining == 0 {
			break
		}
		if !r.Enabled || r.Metric != "offline" || cfg.Silenced(r.ID, now) {
			continue
		}
		col, from, args := dueOfflineRule(r, now)
		query := "SELECT n.id,n.name," + col + from
		args = append(args, remaining)
		rows, e := tx.QueryContext(ctx, query+" ORDER BY "+col+",n.id LIMIT ?", args...)
		if e != nil {
			return false, e
		}
		type item struct{ id, name, since string }
		var items []item
		for rows.Next() {
			var n item
			if e = rows.Scan(&n.id, &n.name, &n.since); e != nil {
				rows.Close()
				return false, e
			}
			items = append(items, n)
		}
		if e = rows.Err(); e != nil {
			rows.Close()
			return false, e
		}
		rows.Close()
		remaining -= len(items)
		for _, n := range items {
			sent, e := applyOfflineRule(ctx, tx, cfg.Config, r, n.id, n.name, n.since, now)
			if e != nil {
				return false, e
			}
			changed = changed || sent
		}
	}
	return changed, nil
}

func applyOfflineRule(ctx context.Context, tx *sql.Tx, cfg alerts.Config, r alerts.Rule, node, name, since string, now time.Time) (bool, error) {
	start, err := time.Parse(time.RFC3339Nano, since)
	if err != nil {
		return false, err
	}
	elapsed := now.Sub(start)
	if elapsed < time.Duration(r.WindowMinutes)*time.Minute {
		return false, nil
	}
	return applyAlert(ctx, tx, cfg, node, name, alerts.Decision{Rule: r, At: now, High: true, Value: elapsed.Minutes()}, now)
}

func (s *Store) recoverOfflineRules(ctx context.Context, tx *sql.Tx, node string, now time.Time) (bool, error) {
	cfg, e := s.cachedAlertConfig(ctx, tx)
	if e != nil {
		return false, e
	}
	categories, e := alertNodeCategories(ctx, tx, cfg.Rules, node)
	if e != nil {
		return false, e
	}
	changed := false
	for _, r := range cfg.Rules {
		if r.Metric != "offline" || !r.Applies(node, categories...) {
			continue
		}
		var name string
		var since sql.NullString
		var last int64
		e := tx.QueryRowContext(ctx, `SELECT n.name,`+offlineSinceColumn(r)+`,coalesce(s.evaluated_ms,0) FROM nodes n
			LEFT JOIN alert_states s ON s.node_id=n.id AND s.rule_id=? AND s.started_ms>0
			WHERE n.id=? AND n.state='offline'`, r.ID, node).Scan(&name, &since, &last)
		if e == sql.ErrNoRows {
			continue
		}
		if e != nil {
			return false, e
		}
		// A hello can beat the next expiry tick. Catch up only the first
		// trigger, never a repeat for an incident that is already ending.
		if last == 0 {
			if !since.Valid {
				continue
			}
			sent, err := applyOfflineRule(ctx, tx, cfg.Config, r, node, name, since.String, now)
			if err != nil {
				return false, err
			}
			if !sent {
				continue
			}
			changed = true
			last = now.UnixMilli()
		}
		sample := now
		if sample.UnixMilli() <= last {
			sample = time.UnixMilli(last + 1)
		}
		sent, e := applyAlert(ctx, tx, cfg.Config, node, name, alerts.Decision{Rule: r, At: sample, Normal: true}, now)
		if e != nil {
			return false, e
		}
		changed = changed || sent
		if _, e = tx.ExecContext(ctx, "DELETE FROM alert_states WHERE rule_id=? AND node_id=?", r.ID, node); e != nil {
			return false, e
		}
	}
	return changed, nil
}
