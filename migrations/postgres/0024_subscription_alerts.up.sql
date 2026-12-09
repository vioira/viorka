ALTER TABLE notifications ALTER COLUMN node_id DROP NOT NULL;
ALTER TABLE notifications DROP CONSTRAINT notifications_event_kind_check;
ALTER TABLE notifications ADD CHECK(event_kind IN ('trigger','repeat','recovery','engine','backup','quota','security','rental'));
ALTER TABLE notifications ADD COLUMN min_role TEXT NOT NULL DEFAULT 'viewer' CHECK(min_role IN ('viewer','operator','admin'));
ALTER TABLE notifications ADD COLUMN target_user_id TEXT REFERENCES users(id) ON DELETE CASCADE;

ALTER TABLE notifications ADD CHECK ((event_kind NOT IN ('security','backup','engine','rental') OR min_role='admin')
    AND (event_kind!='quota' OR min_role='admin' OR (min_role='operator' AND target_user_id IS NOT NULL)));

ALTER TABLE system_settings ADD COLUMN subscription_portal_header BIGINT NOT NULL DEFAULT 0 CHECK(subscription_portal_header IN (0,1));
ALTER TABLE user_quotas ADD COLUMN upload_bytes BIGINT NOT NULL DEFAULT 0 CHECK(upload_bytes>=0 AND upload_bytes<=used_bytes);
ALTER TABLE subscription_templates ADD COLUMN node_name TEXT NOT NULL DEFAULT '';
ALTER TABLE subscription_template_history ADD COLUMN node_name TEXT NOT NULL DEFAULT '';

CREATE TABLE alert_silences (
  id TEXT NOT NULL PRIMARY KEY,
  name TEXT NOT NULL,
  starts_at TEXT NOT NULL,
  ends_at TEXT NOT NULL,
  recurrence TEXT NOT NULL CHECK(recurrence IN ('once','daily','weekly')),
  rule_id TEXT NOT NULL DEFAULT ''
);

CREATE TABLE operational_alert_states (
  kind TEXT NOT NULL,
  resource_id TEXT NOT NULL,
  condition_key TEXT NOT NULL,
  PRIMARY KEY(kind,resource_id)
);
CREATE INDEX notifications_created ON notifications(created_at DESC,id DESC);
