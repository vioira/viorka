ALTER TABLE users ADD COLUMN deleted_at TEXT NOT NULL DEFAULT '' CHECK(deleted_at='' OR disabled=1);

WITH ranked AS (
    SELECT session_id, ip,
           row_number() OVER (PARTITION BY session_id ORDER BY last_used_at DESC, ip) AS position
    FROM login_ips
)
DELETE FROM login_ips WHERE (session_id, ip) IN (
    SELECT session_id, ip FROM ranked WHERE position > 100
);

ALTER TABLE engine_targets ADD COLUMN export_metadata TEXT NOT NULL DEFAULT '';
ALTER TABLE engine_operations ADD COLUMN export_metadata TEXT NOT NULL DEFAULT '';
ALTER TABLE subscription_restore_endpoints ADD COLUMN export_metadata TEXT;
CREATE INDEX unprojected_restore_endpoints ON subscription_restore_endpoints(engine_id,service_id) WHERE export_metadata IS NULL;
