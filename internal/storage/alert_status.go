package storage

import (
	"context"
	"database/sql"
	"sync"
	"time"

	"github.com/vioira/viorka/internal/alerts"
	"github.com/vioira/viorka/internal/auth"
)

type alertReadingCache struct {
	sync.Mutex
	entries   map[string]map[string]alerts.Reading
	lastSweep time.Time
}

func (s *Store) recordAlertReadings(node string, entries map[string]alerts.Reading, now time.Time) {
	c := &s.alertReadings
	c.Lock()
	defer c.Unlock()
	if c.entries == nil {
		c.entries = map[string]map[string]alerts.Reading{}
	}
	if now.Sub(c.lastSweep) >= time.Minute {
		for n, list := range c.entries {
			for k, v := range list {
				if v.ExpiresMS < now.UnixMilli() {
					delete(list, k)
				}
			}
			if len(list) == 0 {
				delete(c.entries, n)
			}
		}
		c.lastSweep = now
	}
	if len(entries) == 0 {
		return
	}
	if c.entries[node] == nil {
		c.entries[node] = map[string]alerts.Reading{}
	}
	for k, v := range entries {
		if old := c.entries[node][k]; v.SampleMS >= old.SampleMS {
			c.entries[node][k] = v
		}
	}
}
func (s *Store) AlertRuleStatus(ctx context.Context, id string, offset, limit int) (alerts.StatusPage, error) {
	out := alerts.StatusPage{Items: []alerts.NodeStatus{}}
	if offset < 0 || limit < 1 || limit > 50 {
		return out, auth.ErrInvalid
	}
	tx, e := s.reader().BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if e != nil {
		return out, e
	}
	defer tx.Rollback()
	cfg, e := readAlertConfig(ctx, tx)
	if e != nil {
		return out, e
	}
	var rule alerts.Rule
	for _, r := range cfg.Rules {
		if r.ID == id {
			rule = r
			break
		}
	}
	if rule.ID == "" {
		return out, auth.ErrNotFound
	}
	columns := `SELECT n.id,n.name,n.state,` + offlineSinceColumn(rule) + ` IS NOT NULL,coalesce(s.started_ms,0)`
	query := ` FROM nodes n LEFT JOIN alert_states s ON s.node_id=n.id AND s.rule_id=? WHERE 1=1`
	args := []any{id}
	scope, selected := alertNodeScope(rule)
	query += scope
	args = append(args, selected...)
	if e := tx.QueryRowContext(ctx, "SELECT count(*)"+query, args...).Scan(&out.Total); e != nil {
		return out, e
	}
	rows, e := tx.QueryContext(ctx, columns+query+" ORDER BY n.id LIMIT ? OFFSET ?", append(args, limit, offset)...)
	if e != nil {
		return out, e
	}
	defer rows.Close()
	s.alertReadings.Lock()
	defer s.alertReadings.Unlock()
	now := time.Now().UnixMilli()
	for rows.Next() {
		var item alerts.NodeStatus
		var state string
		var timerActive bool
		var started int64
		if e = rows.Scan(&item.ID, &item.Name, &state, &timerActive, &started); e != nil {
			return out, e
		}
		item.Active = started > 0
		item.State = "insufficient"
		switch {
		case cfg.Silenced(rule.ID, time.UnixMilli(now)):
			item.State = "silenced"
		case !rule.Enabled:
			item.State = "disabled"
		case rule.Metric == "offline":
			switch {
			case state == "online":
				item.State = "normal"
			case state == "offline" && item.Active:
				item.State = "high"
			case state == "offline" && timerActive:
				item.State = "waiting"
			case state == "offline":
				item.State = "skipped"
			}
		default:
			v, ok := s.alertReadings.entries[item.ID][rule.ID]
			if ok && v.Since == rule.Since && v.ExpiresMS >= now {
				item.State = v.State
			}
		}
		out.Items = append(out.Items, item)
	}
	return out, rows.Err()
}
