package storage

import (
	"context"
	"database/sql"
	"time"

	"github.com/vioira/viorka/internal/realtime"
)

// ExpireOffline applies the same heartbeat window to connected and disconnected
// nodes. Selection, state changes and notifications share a transaction so a
// concurrent heartbeat or settings edit cannot invalidate the decision.
func (s *Store) ExpireOffline(ctx context.Context, current time.Time) error {
	due, err := s.presenceDue(ctx, current)
	if err != nil || !due {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var seconds, minutes int
	query := "SELECT heartbeat_timeout_seconds,offline_alert_minutes FROM system_settings WHERE id=1"
	if s.postgres {
		query += " FOR SHARE"
	}
	if err = tx.QueryRowContext(ctx, query).Scan(&seconds, &minutes); err == sql.ErrNoRows {
		seconds = 60
	} else if err != nil {
		return err
	}
	var since any
	if minutes > 0 {
		since = at(current)
	}
	cutoff := at(current.Add(-time.Duration(seconds) * time.Second))
	nodes, err := updatePresence(ctx, tx, `UPDATE nodes SET state='offline',outage_since=?,offline_alert_since=?
      WHERE state='online' AND (last_seen_at IS NULL OR last_seen_at<?) AND id IN
      (SELECT id FROM nodes WHERE state='online' AND (last_seen_at IS NULL OR last_seen_at<?) ORDER BY last_seen_at NULLS FIRST,id LIMIT 100)
      RETURNING id`, at(current), since, cutoff, cutoff)
	if err != nil {
		return err
	}
	var changes []realtime.Change
	for _, id := range nodes {
		changes = append(changes, realtime.Change{Kind: "node", NodeID: id})
	}
	changed, err := s.offlineRulesDue(ctx, tx, current)
	if err != nil {
		return err
	}
	return s.commitAlertEvents(tx, changed, changes...)
}

// Avoid a write transaction on an idle tick. A positive read is only a hint:
// ExpireOffline rechecks deadlines and authorization inside the write transaction.
func (s *Store) presenceDue(ctx context.Context, current time.Time) (bool, error) {
	var oldest sql.NullString
	var seconds int
	var offline bool
	if err := s.reader().QueryRowContext(ctx, `SELECT
		(SELECT coalesce(last_seen_at,'') FROM nodes WHERE state='online' ORDER BY last_seen_at NULLS FIRST LIMIT 1),
		coalesce((SELECT heartbeat_timeout_seconds FROM system_settings WHERE id=1),60),
		(EXISTS(SELECT 1 FROM nodes WHERE state='offline' AND outage_since IS NOT NULL) OR
		 EXISTS(SELECT 1 FROM nodes WHERE state='offline' AND offline_alert_since IS NOT NULL))`).Scan(&oldest, &seconds, &offline); err != nil {
		return false, err
	}
	if oldest.Valid && oldest.String < at(current.Add(-time.Duration(seconds)*time.Second)) {
		return true, nil
	}
	if !offline {
		return false, nil
	}
	cached := s.monitoringCache.alerts.Load()
	if cached == nil {
		tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if err != nil {
			return false, err
		}
		cached, err = s.cachedAlertConfig(ctx, tx)
		tx.Rollback()
		if err != nil {
			return false, err
		}
	}
	for _, rule := range cached.Rules {
		if !rule.Enabled || rule.Metric != "offline" || cached.Silenced(rule.ID, current) {
			continue
		}
		_, from, args := dueOfflineRule(rule, current)
		var due bool
		if err := s.reader().QueryRowContext(ctx, "SELECT EXISTS(SELECT 1"+from+")", args...).Scan(&due); err != nil {
			return false, err
		}
		if due {
			return true, nil
		}
	}
	return false, nil
}

func updatePresence(ctx context.Context, tx *sql.Tx, query string, args ...any) ([]string, error) {
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
