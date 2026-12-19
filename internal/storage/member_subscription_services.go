package storage

import (
	"context"
	"database/sql"

	"github.com/vioira/viorka/internal/proxy"
	"github.com/vioira/viorka/internal/subscription"
)

// A dedicated service has a single exported credential and billing owner.
// Shared listeners isolate accounts using confirmed per-user authorizations.
const dedicatedSubscriptionServiceAssigned = `NOT EXISTS(SELECT 1 FROM shared_user_services sh
		WHERE sh.engine_id=l.engine_id AND sh.service_id=l.service_id) AND
	EXISTS(SELECT 1 FROM subscription_service_links other JOIN subscriptions os ON os.id=other.subscription_id
		WHERE other.invalidated=0 AND other.engine_id=l.engine_id AND other.service_id=l.service_id AND os.user_id!=l.user_id)`

func validateMemberSubscriptionsTx(ctx context.Context, tx *sql.Tx, userID string) error {
	var conflict, dedicatedAssigned bool
	err := tx.QueryRowContext(ctx, `WITH links AS (
		SELECT l.engine_id,l.service_id,s.user_id,e.name AS engine_name FROM subscriptions s
		JOIN subscription_service_links l ON l.subscription_id=s.id
		LEFT JOIN engines e ON e.id=l.engine_id AND e.node_id=l.node_id
		WHERE s.user_id=? AND l.invalidated=0
	)
	SELECT EXISTS(SELECT 1 FROM links l WHERE
		l.engine_name IS NULL OR l.engine_name NOT IN ('sing-box','xray','realm') OR
		(l.engine_name='realm' AND EXISTS(SELECT 1 FROM relay_routes r WHERE r.id=l.service_id AND r.quota_user_id IS NOT NULL)) OR
		(l.engine_name='xray' AND EXISTS(SELECT 1 FROM shared_user_services sh WHERE sh.engine_id=l.engine_id)
		 AND NOT EXISTS(SELECT 1 FROM shared_user_services sh WHERE sh.engine_id=l.engine_id AND sh.service_id=l.service_id))),
	EXISTS(SELECT 1 FROM links l WHERE l.engine_name IN ('sing-box','xray') AND `+dedicatedSubscriptionServiceAssigned+`)`, userID).Scan(&conflict, &dedicatedAssigned)
	if err != nil {
		return err
	}
	if conflict {
		return subscription.ErrConflict
	}
	if dedicatedAssigned {
		return subscription.ErrDedicatedServiceAssigned
	}
	return validateRelayBilling(ctx, tx, "", userID)
}

func validateMemberServiceSelectionTx(ctx context.Context, tx *sql.Tx, memberID string, view subscription.ServiceView) error {
	if view.Status == "forbidden" {
		return subscription.ErrForbidden
	}
	if selectableSubscriptionService(view) {
		return nil
	}
	// A stopped dedicated listener has no connection to export and retains
	// its existing assignment.
	if view.Status == "unavailable" && !view.SharedUsers && (view.Engine == "sing-box" || view.Engine == "xray") {
		var assigned bool
		err := tx.QueryRowContext(ctx, `WITH links(engine_id,service_id,user_id) AS (VALUES(?,?,?))
		SELECT `+dedicatedSubscriptionServiceAssigned+` FROM links l`, view.EngineID, view.ServiceID, memberID).Scan(&assigned)
		if err != nil {
			return err
		}
		if assigned {
			return subscription.ErrDedicatedServiceAssigned
		}
	}
	return subscription.ErrConflict
}

func validateSubscriptionAssignmentTx(ctx context.Context, tx *sql.Tx, id string) error {
	var member string
	err := tx.QueryRowContext(ctx, `SELECT user_id FROM subscriptions WHERE id=?`, id).Scan(&member)
	if err == nil {
		return validateMemberSubscriptionsTx(ctx, tx, member)
	}
	if err != sql.ErrNoRows {
		return err
	}
	return nil
}

const latestRelayPublicationRevision = `(SELECT max(applied.revision) FROM relay_publications applied JOIN tasks task ON task.id=applied.task_id
			 WHERE applied.route_id=r.id AND task.state='succeeded')`

const relayBillingPaths = `SELECT r.id,r.landing_engine_id AS engine_id,r.landing_service_id AS service_id FROM relay_routes r WHERE r.deleted=0
		UNION SELECT r.id,json_extract(p.path_json,'$.landing_engine_id'),json_extract(p.path_json,'$.landing_service_id')
		FROM relay_routes r JOIN relay_publications p ON p.route_id=r.id
		WHERE r.deleted=0 AND p.operation='publish' AND p.revision IN (r.target_revision,r.confirmed_revision,
			` + latestRelayPublicationRevision + `)`

const relayLandingOwners = `SELECT paths.id,q.engine_id,q.service_id,q.user_id,q.assigned_at
	FROM (` + relayBillingPaths + `) paths JOIN relay_routes r ON r.id=paths.id JOIN quota_subscription_services q
	ON q.engine_id=paths.engine_id AND q.service_id=paths.service_id AND r.quota_user_id=q.user_id`

// A draft must retain the serving path's billing owner until withdrawal or
// replacement is confirmed. The target can differ from the confirmed path.
func validateRelayBilling(ctx context.Context, tx *sql.Tx, route, member string) error {
	var conflict proxy.RelayBillingConflict
	err := tx.QueryRowContext(ctx, `WITH paths AS (`+relayBillingPaths+`
	), owners AS (
		SELECT paths.id,coalesce(q.user_id,'') AS owner FROM paths LEFT JOIN quota_subscription_services q
		ON q.engine_id=paths.engine_id AND q.service_id=paths.service_id
	), conflicts AS (
		SELECT r.id,CASE
			WHEN r.quota_user_id IS NOT NULL AND r.quota_user_id!=o.owner THEN 'owner'
			WHEN EXISTS(SELECT 1 FROM owners other WHERE other.id=r.id AND other.owner!=o.owner) THEN 'revision'
			WHEN EXISTS(SELECT 1 FROM subscription_service_links l WHERE l.engine_id=r.engine_id AND l.service_id=r.id AND l.invalidated=0) THEN 'shared'
			WHEN (SELECT count(*) FROM (`+relayBillingBindings+`) b WHERE b.user_id=o.owner)>100 THEN 'limit'
		END AS reason FROM relay_routes r JOIN owners o ON o.id=r.id
		WHERE o.owner!='' AND (r.id=? OR o.owner=? OR r.quota_user_id=?)
	)
	SELECT id,reason FROM conflicts WHERE reason IS NOT NULL ORDER BY id,reason LIMIT 1`, route, member, member).Scan(&conflict.RouteID, &conflict.Reason)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	return &conflict
}
