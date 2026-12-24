package storage

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"time"

	"github.com/vioira/viorka/internal/alerts"
	"github.com/vioira/viorka/internal/auth"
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

// Check new references in batches. A deleted category may remain in its original
// selector, where it matches nothing, until the administrator removes it.
func validateAlertScope(ctx context.Context, tx *sql.Tx, r, old alerts.Rule) error {
	const nodes = "SELECT count(*) FROM nodes WHERE id IN ("
	const categories = "SELECT count(*) FROM node_categories WHERE id IN ("
	for _, list := range []struct {
		query         string
		ids, previous []string
	}{
		{nodes, r.Nodes, old.Nodes},
		{nodes, r.ExcludeNodes, old.ExcludeNodes},
		{categories, r.Categories, old.Categories},
		{categories, r.ExcludeCategories, old.ExcludeCategories},
	} {
		if slices.Equal(list.ids, list.previous) {
			continue
		}
		var args []any
		for _, id := range list.ids {
			if !slices.Contains(list.previous, id) {
				args = append(args, id)
			}
		}
		if len(args) == 0 {
			continue
		}
		var found int
		if err := tx.QueryRowContext(ctx, list.query+placeholders(len(args))+")", args...).Scan(&found); err != nil {
			return err
		}
		if found != len(args) {
			return auth.ErrInvalid
		}
	}
	return nil
}

// Keep status, offline scheduling and sampling previews in sync with Rule.Applies.
func alertNodeScope(r alerts.Rule) (string, []any) {
	var condition string
	var args []any
	bind := func(ids []string) string {
		for _, id := range ids {
			args = append(args, id)
		}
		return "(" + placeholders(len(ids)) + ")"
	}
	const members = "(SELECT node_id FROM node_category_members WHERE category_id IN "
	if len(r.Nodes) > 0 {
		condition += " AND n.id IN " + bind(r.Nodes)
	}
	if len(r.Categories) > 0 {
		condition += " AND n.id IN " + members + bind(r.Categories) + ")"
	}
	if len(r.ExcludeNodes) > 0 {
		condition += " AND n.id NOT IN " + bind(r.ExcludeNodes)
	}
	if len(r.ExcludeCategories) > 0 {
		condition += " AND n.id NOT IN " + members + bind(r.ExcludeCategories) + ")"
	}
	return condition, args
}

func removedExclusion(previous, next []string) bool {
	return slices.ContainsFunc(previous, func(id string) bool { return !slices.Contains(next, id) })
}

func pruneRuleAlertStates(ctx context.Context, tx *sql.Tx, rule alerts.Rule) error {
	scope, args := alertNodeScope(rule)
	_, err := tx.ExecContext(ctx, "DELETE FROM alert_states WHERE rule_id=? AND node_id NOT IN (SELECT n.id FROM nodes n WHERE 1=1"+scope+")", append([]any{rule.ID}, args...)...)
	return err
}

// Membership edits close incidents whose nodes just left a dynamic rule.
func pruneCategoryAlertStates(ctx context.Context, tx *sql.Tx) error {
	c, err := readAlertConfig(ctx, tx)
	if err != nil {
		return err
	}
	for _, rule := range c.Rules {
		if len(rule.Categories) == 0 && len(rule.ExcludeCategories) == 0 {
			continue
		}
		if err = pruneRuleAlertStates(ctx, tx, rule); err != nil {
			return err
		}
	}
	return nil
}

func alertNodeCategories(ctx context.Context, tx *sql.Tx, rules []alerts.Rule, node string) ([]string, error) {
	if !slices.ContainsFunc(rules, func(r alerts.Rule) bool {
		return r.Enabled && (len(r.Categories) > 0 || len(r.ExcludeCategories) > 0)
	}) {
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
