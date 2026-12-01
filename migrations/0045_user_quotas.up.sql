CREATE TABLE user_quotas (
 user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 kind TEXT NOT NULL CHECK(kind IN ('relay','subscription')),
 limit_bytes BIGINT NOT NULL DEFAULT 0 CHECK(limit_bytes>=0),
 used_bytes BIGINT NOT NULL DEFAULT 0 CHECK(used_bytes>=0),
 reset_day INTEGER NOT NULL DEFAULT 1 CHECK(reset_day BETWEEN 1 AND 31),
 expires_at TEXT NOT NULL DEFAULT '',
 period_start TEXT NOT NULL DEFAULT '',
 PRIMARY KEY(user_id,kind)
);
ALTER TABLE relay_routes ADD COLUMN quota_user_id TEXT REFERENCES users(id) ON DELETE SET NULL;
ALTER TABLE relay_routes ADD COLUMN quota_assigned_at TEXT NOT NULL DEFAULT '';
ALTER TABLE relay_routes ADD COLUMN quota_apply_revision BIGINT NOT NULL DEFAULT 0 CHECK(quota_apply_revision>=0);
CREATE INDEX relay_quota_owner ON relay_routes(quota_user_id,engine_id);

CREATE TABLE service_quota_cursors (
 engine_id TEXT NOT NULL REFERENCES engines(id) ON DELETE CASCADE,
 service_id TEXT NOT NULL,
 user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 kind TEXT NOT NULL CHECK(kind IN ('relay','subscription')),
 counter_epoch TEXT NOT NULL,
 total_bytes BIGINT NOT NULL CHECK(total_bytes>=0),
 sampled_at TEXT NOT NULL,
 assigned_at TEXT NOT NULL,
 PRIMARY KEY(engine_id,service_id)
);
-- Index the services masked in the encrypted target so removing the last
-- assignment also reconciles the original published enable switch.
CREATE TABLE quota_service_masks (
 engine_id TEXT NOT NULL REFERENCES engines(id) ON DELETE CASCADE,
 service_id TEXT NOT NULL,
 PRIMARY KEY(engine_id,service_id)
);
