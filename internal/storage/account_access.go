package storage

import (
	"context"
	"database/sql"
	"errors"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/proxy"
	"github.com/vioira/viorka/internal/realtime"
)

func activeAdmin(ctx context.Context, q engineQuery, actor string) error {
	var active bool
	if err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE id=? AND disabled=0 AND role='admin')`, actor).Scan(&active); err != nil {
		return err
	}
	if !active {
		return proxy.ErrForbidden
	}
	return nil
}

// Transfer ownership before a console administrator loses the privileges used
// to render their subscriptions. Choose the acting administrator when possible.
func transferAdminOwnership(ctx context.Context, tx *sql.Tx, actor, source string) error {
	var owned bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM subscriptions s JOIN users u ON u.id=s.owner_id WHERE u.id=? AND u.role='admin')`, source).Scan(&owned); err != nil || !owned {
		return err
	}
	var recipient string
	err := tx.QueryRowContext(ctx, `SELECT id FROM users WHERE id!=? AND role='admin' AND disabled=0 ORDER BY CASE WHEN id=? THEN 0 ELSE 1 END,created_at,id LIMIT 1`, source, actor).Scan(&recipient)
	if errors.Is(err, sql.ErrNoRows) {
		return auth.ErrConflict
	}
	if err != nil {
		return err
	}
	_, err = transferSubscriptionOwners(ctx, tx, actor, source, recipient)
	return err
}

func transferSubscriptionOwners(ctx context.Context, tx *sql.Tx, actor, source, recipient string) (int64, error) {
	if source == recipient {
		return 0, auth.ErrInvalid
	}
	if err := activeAdmin(ctx, tx, recipient); err != nil {
		return 0, err
	}
	result, err := tx.ExecContext(ctx, `UPDATE subscriptions SET owner_id=?,version=version+1,updated_at=? WHERE owner_id=?`, recipient, now(), source)
	if err != nil {
		return 0, err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return 0, err
	}
	if count != 0 {
		err = audit(ctx, tx, actor, "subscription.transfer", "user", source, map[string]any{"recipient_id": recipient, "subscription_count": count})
	}
	return count, err
}

func (s *Store) TransferSubscriptionOwners(ctx context.Context, actor, source, recipient string) (int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if err = activeAdmin(ctx, tx, actor); err != nil {
		return 0, err
	}
	var exists bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE id=? AND deleted_at='' AND role!='member')`, source).Scan(&exists); err != nil {
		return 0, err
	}
	if !exists {
		return 0, auth.ErrNotFound
	}
	count, err := transferSubscriptionOwners(ctx, tx, actor, source, recipient)
	if err != nil {
		return 0, err
	}
	if err = s.syncMemberGrants(ctx, tx); err != nil {
		return 0, err
	}
	return count, s.commitChanges(tx, realtime.Change{Kind: "engines"}, realtime.Change{Kind: "tasks"})
}

func (s *Store) EngineGrants(ctx context.Context, actor, node, user string) ([]proxy.NodeGrant, error) {
	if (node == "") == (user == "") {
		return nil, auth.ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err = activeAdmin(ctx, tx, actor); err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT g.user_id,g.node_id,u.username,n.name,u.role,g.can_manage,g.can_export FROM engine_node_grants g JOIN users u ON u.id=g.user_id JOIN nodes n ON n.id=g.node_id WHERE (?='' OR g.node_id=?) AND (?='' OR g.user_id=?) AND u.disabled=0 AND u.role IN ('operator','viewer') ORDER BY u.username,n.name,g.user_id,g.node_id`, node, node, user, user)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []proxy.NodeGrant{}
	for rows.Next() {
		var g proxy.NodeGrant
		if err := rows.Scan(&g.UserID, &g.NodeID, &g.Username, &g.NodeName, &g.Role, &g.CanManage, &g.CanExport); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

func (s *Store) DeleteEngineGrant(ctx context.Context, actor, node, user string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = activeAdmin(ctx, tx, actor); err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, `DELETE FROM engine_node_grants WHERE user_id=? AND node_id=?`, user, node)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return auth.ErrNotFound
	}
	if err = s.syncMemberGrants(ctx, tx); err != nil {
		return err
	}
	if err = audit(ctx, tx, actor, "engine.access.revoke", "node", node, map[string]any{"user_id": user}); err != nil {
		return err
	}
	return s.commitChanges(tx, realtime.Change{Kind: "access", UserID: user}, realtime.Change{Kind: "engines", NodeID: node})
}
