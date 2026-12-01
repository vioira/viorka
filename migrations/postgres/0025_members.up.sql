-- Preserve the legacy console role constraint. Members have no console access.
ALTER TABLE users ADD COLUMN is_member INTEGER NOT NULL DEFAULT 0 CHECK(is_member=0 OR (is_member=1 AND role='viewer'));
ALTER TABLE users ADD COLUMN allocation_version BIGINT NOT NULL DEFAULT 0 CHECK(allocation_version>=0);

CREATE TABLE member_subscriptions (
 subscription_id TEXT PRIMARY KEY REFERENCES subscriptions(id) ON DELETE CASCADE,
 user_id TEXT NOT NULL REFERENCES users(id),
 created_at TEXT NOT NULL,
 token_hash TEXT UNIQUE,
 token_encrypted TEXT NOT NULL CHECK((token_hash IS NULL AND token_encrypted='') OR (token_hash IS NOT NULL AND length(token_hash)=64 AND token_encrypted!=''))
);
CREATE INDEX member_subscriptions_user ON member_subscriptions(user_id,subscription_id);
