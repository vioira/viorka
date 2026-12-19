package storage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"strings"
	"time"
)

// Keep the read set local to the subscription. Public endpoint edits can keep
// the engine revision, and a rollback may serve an earlier route publication.
// Include public endpoint metadata and the nonce of any resealed observation.
const subscriptionFenceSQL = `WITH sub AS (SELECT * FROM subscriptions WHERE id=?),
 links AS (SELECT l.* FROM subscription_service_links l JOIN sub ON sub.id=l.subscription_id),
 routes AS MATERIALIZED (
   SELECT r.id,r.engine_id,r.landing_engine_id,r.landing_service_id,r.draft_version,r.target_revision,r.confirmed_revision,
          r.verify_after,r.stopped_at,r.quota_user_id,r.quota_drain_user_id,r.quota_assigned_at,r.quota_apply_revision
   FROM relay_routes r WHERE r.deleted=0 AND r.id IN (
     SELECT owned.id FROM relay_routes owned WHERE owned.quota_user_id=(SELECT user_id FROM sub)
     UNION SELECT linked.id FROM links l JOIN relay_routes linked ON linked.id=l.service_id AND linked.engine_id=l.engine_id)
 ),
 pubs AS MATERIALIZED (
   SELECT p.route_id,p.revision,p.path_json,p.landing_confirmation,p.task_id,p.operation,p.admin_reviewed_port
   FROM routes r CROSS JOIN relay_publications p WHERE p.route_id=r.id AND p.revision IN (r.target_revision,r.confirmed_revision,` + latestRelayPublicationRevision + `)
 ),
 relevant AS (
   SELECT engine_id FROM links UNION SELECT engine_id FROM routes UNION SELECT landing_engine_id FROM routes
   UNION SELECT json_extract(path_json,'$.landing_engine_id') FROM pubs
 ),
 engines_in_scope AS MATERIALIZED (SELECT e.* FROM engines e WHERE e.id IN (SELECT engine_id FROM relevant)),
 meter_cutoff AS (SELECT CAST(? AS TEXT) AS stamp),
 facts AS (
 SELECT json_array('sub',s.id,s.version,s.owner_id,s.user_id,s.mihomo_port,s.token_hash,o.disabled,o.role,u.disabled)
 FROM sub s JOIN users o ON o.id=s.owner_id JOIN users u ON u.id=s.user_id
 UNION ALL SELECT json_array('rule',r.id,r.position,r.version,r.enabled,t.id,t.version) FROM subscription_rule_links l JOIN sub ON sub.id=l.subscription_id
    JOIN subscription_rules r ON r.id=l.rule_id JOIN subscription_templates t ON t.id=r.template_id
 UNION ALL SELECT json_array('selection',position,node_id,engine_id,service_id,invalidated,assigned_at) FROM links
 UNION ALL SELECT json_array('engine',e.id,e.node_id,e.name,e.version,e.status,e.ownership,e.run_intent,e.observed_revision,e.last_absent_revision,
    e.singbox_metering,t.revision,t.sync_error,substr(t.command_encrypted,1,16),substr(t.credential_encrypted,1,16),d.version,
    (SELECT max(o.revision) FROM engine_operations o JOIN tasks task ON task.id=o.task_id
      WHERE o.engine_id=e.id AND o.operation='engine.apply' AND task.state='succeeded' AND ` + currentInstallationOperation + `),
    EXISTS(SELECT 1 FROM engine_operations o WHERE o.engine_id=e.id AND o.active=1))
    FROM engines_in_scope e LEFT JOIN engine_targets t ON t.engine_id=e.id LEFT JOIN engine_drafts d ON d.engine_id=e.id
 UNION ALL SELECT json_array('endpoint',t.engine_id,json_extract(svc.value,'$.id'),json_extract(svc.value,'$.public_host'),json_extract(svc.value,'$.public_port'))
    FROM engine_targets t CROSS JOIN json_each(t.public_snapshot,'$.services') svc WHERE t.engine_id IN (SELECT engine_id FROM relevant)
 UNION ALL SELECT json_array('node',n.id,n.name,n.geo_country_code,n.geo_subdivision,(SELECT c.name FROM node_category_members m JOIN node_categories c ON c.id=m.category_id WHERE m.node_id=n.id AND m.kind='group'),n.state,n.kind,n.shared_users_capable,n.singbox_users_capable,n.relay_admission_capable,
    json_extract(n.inventory_json,'$.public_ipv4'),json_extract(n.inventory_json,'$.public_ipv6'),g.can_export)
    FROM nodes n LEFT JOIN engine_node_grants g ON g.node_id=n.id AND g.user_id=(SELECT owner_id FROM sub)
    WHERE n.id IN (SELECT node_id FROM links UNION SELECT node_id FROM engines_in_scope)
 UNION ALL SELECT json_array('restore',z.engine_id,z.state,z.reason,z.task_id,z.observed_revision,z.draft_needs_review,substr(z.observed_encrypted,1,16))
    FROM subscription_restore_engines z WHERE z.engine_id IN (SELECT engine_id FROM relevant)
 UNION ALL SELECT json_array('confirmed',e.engine_id,e.service_id,e.public_host,e.public_port) FROM subscription_restore_endpoints e WHERE e.engine_id IN (SELECT engine_id FROM relevant)
 UNION ALL SELECT json_array('route',r.id,r.engine_id,r.landing_engine_id,r.landing_service_id,r.draft_version,r.target_revision,r.confirmed_revision,r.verify_after,r.stopped_at,r.quota_user_id,r.quota_drain_user_id,r.quota_assigned_at,r.quota_apply_revision)
    FROM routes r
 UNION ALL SELECT json_array('publication',p.route_id,p.revision,p.task_id,p.operation,p.admin_reviewed_port,p.landing_confirmation,t.state,t.updated_at)
    FROM pubs p JOIN tasks t ON t.id=p.task_id
 UNION ALL SELECT json_array('probe',p.route_id,p.revision,q.state,q.host,q.port,q.address,
    (SELECT task.id FROM relay_probe_tasks v JOIN tasks task ON task.id=v.task_id WHERE v.route_id=p.route_id AND v.revision=p.revision
      AND (task.state='succeeded' OR (task.state='failed' AND json_extract(task.result_json,'$.engine.error_code') IN ('engine_result_unknown','engine_config_unavailable')))
      ORDER BY task.created_at DESC,task.id DESC LIMIT 1))
    FROM pubs p JOIN routes r ON r.id=p.route_id LEFT JOIN relay_public_probes q ON q.route_id=p.route_id AND q.revision=p.revision AND q.epoch=r.verify_after
 UNION ALL SELECT json_array('binding',b.route_id,b.host,b.port,b.transport) FROM relay_public_bindings b WHERE b.route_id IN (SELECT id FROM routes)
 UNION ALL SELECT json_array('port',a.node_id,a.public_host,a.public_port,a.private_host,a.private_port,a.transport,a.state) FROM port_allocations a
    WHERE a.public_port IN (SELECT CAST(json_extract(path_json,'$.public.port') AS INTEGER) FROM pubs)
 UNION ALL SELECT json_array('quota',q.kind,q.limit_bytes,q.reset_day,q.period_start,q.expires_at,q.used_bytes>=q.limit_bytes) FROM user_quotas q JOIN sub ON sub.user_id=q.user_id
 UNION ALL SELECT json_array('admission',a.engine_id,a.service_id,a.grant_id,a.requested,a.confirmed) FROM singbox_admission_blocks a WHERE a.engine_id IN (SELECT engine_id FROM relevant)
 UNION ALL SELECT json_array('mask',m.engine_id,m.service_id) FROM quota_service_masks m WHERE m.engine_id IN (SELECT engine_id FROM relevant)
 UNION ALL SELECT json_array('shared',k.engine_id,k.service_id) FROM shared_user_services k WHERE k.engine_id IN (SELECT engine_id FROM relevant)
 UNION ALL SELECT json_array('grant',g.id,g.engine_id,g.service_id,g.version,g.credential_version,g.linked,g.desired_present,g.observed_version,g.observed_revision,g.observed_present,g.restore_pending,g.last_error)
    FROM shared_user_grants g JOIN sub ON sub.user_id=g.user_id WHERE g.engine_id IN (SELECT engine_id FROM relevant)
 UNION ALL SELECT json_array('meter',m.kind,m.engine_id,m.service_id,m.assigned_at,substr(m.sampled_at,1,10),m.sampled_at>=(SELECT stamp FROM meter_cutoff)) FROM service_quota_cursors m
    JOIN sub ON sub.user_id=m.user_id WHERE m.engine_id IN (SELECT engine_id FROM relevant)
 UNION ALL SELECT json_array('xray_meter',g.id,substr(max(m.sampled_at),1,10),max(m.sampled_at)>=(SELECT stamp FROM meter_cutoff))
    FROM shared_user_grants g JOIN sub ON sub.user_id=g.user_id JOIN shared_grant_quota_cursors m ON m.grant_id=g.id AND m.user_id=g.user_id AND m.version=g.version
    WHERE g.engine_id IN (SELECT engine_id FROM relevant) GROUP BY g.id
 UNION ALL SELECT json_array('singbox_meter',g.id,m.credential_version,m.intent_version,m.base_revision,substr(m.sampled_at,1,10),m.sampled_at>=(SELECT stamp FROM meter_cutoff))
    FROM shared_user_grants g JOIN sub ON sub.user_id=g.user_id JOIN singbox_grant_meters m ON m.grant_id=g.id AND m.active=1 WHERE g.engine_id IN (SELECT engine_id FROM relevant)
 )
 SELECT * FROM facts ORDER BY 1`

var postgresSubscriptionFenceSQL = strings.ReplaceAll(subscriptionFenceSQL, "json_array(", "jsonb_build_array(")

func (s *Store) subscriptionFingerprint(ctx context.Context, tx *sql.Tx, id string, clock time.Time) ([32]byte, error) {
	query := subscriptionFenceSQL
	if s.postgres {
		query = postgresSubscriptionFenceSQL
	}
	rows, err := tx.QueryContext(ctx, query, id, at(clock.Add(-quotaMeterMaxAge)))
	if err != nil {
		return [32]byte{}, err
	}
	defer rows.Close()
	h := sha256.New()
	h.Write([]byte(clock.UTC().Format(time.DateOnly)))
	for rows.Next() {
		var fact string
		if err := rows.Scan(&fact); err != nil {
			return [32]byte{}, err
		}
		h.Write([]byte{0})
		h.Write([]byte(fact))
	}
	var sum [32]byte
	copy(sum[:], h.Sum(nil))
	return sum, rows.Err()
}
