DROP TABLE quota_service_masks;
DROP TABLE service_quota_cursors;
DROP INDEX relay_quota_owner;
ALTER TABLE relay_routes DROP COLUMN quota_apply_revision;
ALTER TABLE relay_routes DROP COLUMN quota_assigned_at;
ALTER TABLE relay_routes DROP COLUMN quota_user_id;
DROP TABLE user_quotas;
