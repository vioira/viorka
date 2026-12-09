package storage

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"time"

	"github.com/vioira/viorka/internal/alerts"
)

func loadSilences(ctx context.Context, q alertReader) ([]alerts.Silence, error) {
	rows, err := q.QueryContext(ctx, "SELECT id,name,rule_id,starts_at,ends_at,recurrence FROM alert_silences ORDER BY starts_at,id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []alerts.Silence{}
	for rows.Next() {
		var s alerts.Silence
		var start, end string
		if err = rows.Scan(&s.ID, &s.Name, &s.RuleID, &start, &end, &s.Recurrence); err != nil {
			return nil, err
		}
		if s.StartsAt, err = time.Parse(time.RFC3339Nano, start); err != nil {
			return nil, err
		}
		if s.EndsAt, err = time.Parse(time.RFC3339Nano, end); err != nil {
			return nil, err
		}
		list = append(list, s)
	}
	return list, rows.Err()
}
func saveSilences(ctx context.Context, tx *sql.Tx, list []alerts.Silence) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM alert_silences"); err != nil {
		return err
	}
	for _, s := range list {
		if _, err := tx.ExecContext(ctx, "INSERT INTO alert_silences(id,name,rule_id,starts_at,ends_at,recurrence) VALUES(?,?,?,?,?,?)", s.ID, s.Name, s.RuleID, at(s.StartsAt), at(s.EndsAt), s.Recurrence); err != nil {
			return err
		}
	}
	return nil
}
func alertNodeScope(r alerts.Rule) (string, []any) {
	ids := r.Nodes
	condition := " AND n.id IN ("
	if len(r.Categories) > 0 {
		ids = r.Categories
		condition = " AND n.id IN (SELECT node_id FROM node_category_members WHERE category_id IN ("
	}
	if len(ids) == 0 {
		return "", nil
	}
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	condition += placeholders(len(ids)) + ")"
	if len(r.Categories) > 0 {
		condition += ")"
	}
	return condition, args
}

// Membership edits close incidents whose nodes just left a dynamic rule.
func pruneCategoryAlertStates(ctx context.Context, tx *sql.Tx) error {
	c, err := readAlertConfig(ctx, tx)
	if err != nil {
		return err
	}
	for _, rule := range c.Rules {
		if len(rule.Categories) == 0 {
			continue
		}
		scope, args := alertNodeScope(rule)
		if _, err = tx.ExecContext(ctx, "DELETE FROM alert_states WHERE rule_id=? AND node_id NOT IN (SELECT n.id FROM nodes n WHERE 1=1"+scope+")", append([]any{rule.ID}, args...)...); err != nil {
			return err
		}
	}
	return nil
}

func alertNodeCategories(ctx context.Context, tx *sql.Tx, rules []alerts.Rule, node string) ([]string, error) {
	if !slices.ContainsFunc(rules, func(r alerts.Rule) bool { return r.Enabled && len(r.Categories) > 0 }) {
		return nil, nil
	}
	return memberResourceIDs(ctx, tx, "SELECT category_id FROM node_category_members WHERE node_id=?", node)
}

func validateSnapshotAlerts(ctx context.Context, db *sql.DB) error {
	c, err := readAlertConfig(ctx, db)
	if err != nil {
		return err
	}
	if err = c.Validate(); err != nil {
		return err
	}
	var bad bool
	err = db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM notifications WHERE (event_kind IN ('security','backup','engine','rental') AND min_role!='admin')
 OR (event_kind='quota' AND (min_role='viewer' OR min_role='operator' AND target_user_id IS NULL)))
 OR EXISTS(SELECT 1 FROM user_quotas WHERE upload_bytes<0 OR upload_bytes>used_bytes)`).Scan(&bad)
	if err != nil {
		return err
	}
	if bad {
		return errors.New("invalid notification audience or subscription usage in snapshot")
	}
	return nil
}
