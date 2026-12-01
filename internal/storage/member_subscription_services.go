package storage

import (
	"context"
	"database/sql"

	"github.com/vioira/viorka/internal/subscription"
)

// A published service currently has one inbound credential. Its bytes and
// peers can only be attributed to an account if every subscription using it
// belongs to that account and it is not also a managed relay landing.
func validateMemberSubscriptionsTx(ctx context.Context, tx *sql.Tx, userID string) error {
	var conflict bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(
		SELECT 1 FROM member_subscriptions m
		JOIN subscription_service_links l ON l.subscription_id=m.subscription_id
		LEFT JOIN engines e ON e.id=l.engine_id AND e.node_id=l.node_id
		WHERE m.user_id=? AND l.invalidated=0 AND (
			e.id IS NULL OR e.name NOT IN ('sing-box','xray') OR
			EXISTS(SELECT 1 FROM subscription_service_links other
				LEFT JOIN member_subscriptions om ON om.subscription_id=other.subscription_id
				WHERE other.invalidated=0 AND other.engine_id=l.engine_id AND other.service_id=l.service_id
				AND (om.user_id IS NULL OR om.user_id!=m.user_id)) OR
			EXISTS(SELECT 1 FROM relay_routes r WHERE r.deleted=0 AND
				(r.landing_engine_id=l.engine_id AND r.landing_service_id=l.service_id OR
				EXISTS(SELECT 1 FROM relay_publications p WHERE p.route_id=r.id
					AND p.revision IN (r.confirmed_revision,r.target_revision)
					AND p.operation='publish' AND json_extract(p.path_json,'$.landing_engine_id')=l.engine_id
					AND json_extract(p.path_json,'$.landing_service_id')=l.service_id)))
		))`, userID).Scan(&conflict)
	if err == nil && conflict {
		return subscription.ErrConflict
	}
	return err
}

func validateSubscriptionAssignmentTx(ctx context.Context, tx *sql.Tx, id string) error {
	var member string
	err := tx.QueryRowContext(ctx, `SELECT user_id FROM member_subscriptions WHERE subscription_id=?`, id).Scan(&member)
	if err == nil {
		return validateMemberSubscriptionsTx(ctx, tx, member)
	}
	if err != sql.ErrNoRows {
		return err
	}
	var conflict bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM subscription_service_links l
		JOIN quota_subscription_services q ON q.engine_id=l.engine_id AND q.service_id=l.service_id
		WHERE l.subscription_id=? AND l.invalidated=0)`, id).Scan(&conflict)
	if err == nil && conflict {
		return subscription.ErrConflict
	}
	return err
}
