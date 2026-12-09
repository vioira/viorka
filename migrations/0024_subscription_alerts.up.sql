CREATE TABLE notifications_new (
  id TEXT NOT NULL PRIMARY KEY,
  node_id TEXT REFERENCES nodes(id) ON DELETE CASCADE,
  created_at TEXT NOT NULL,
  message TEXT NOT NULL,
  title TEXT NOT NULL DEFAULT '节点离线',
  event_kind TEXT NOT NULL DEFAULT 'trigger' CHECK(event_kind IN ('trigger','repeat','recovery','engine','backup','quota','security','rental')),
  min_role TEXT NOT NULL DEFAULT 'viewer' CHECK(min_role IN ('viewer','operator','admin')),
  target_user_id TEXT REFERENCES users(id) ON DELETE CASCADE,
  CHECK ((event_kind NOT IN ('security','backup','engine','rental') OR min_role='admin')
    AND (event_kind!='quota' OR min_role='admin' OR (min_role='operator' AND target_user_id IS NOT NULL)))
);
INSERT INTO notifications_new(id,node_id,created_at,message,title,event_kind)
SELECT id,node_id,created_at,message,title,event_kind FROM notifications;
CREATE TABLE notification_reads_new (
  user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  notification_id TEXT NOT NULL REFERENCES notifications_new(id) ON DELETE CASCADE,
  PRIMARY KEY(user_id,notification_id)
);
INSERT INTO notification_reads_new SELECT user_id,notification_id FROM notification_reads;
DROP TABLE notification_reads;
DROP TABLE notifications;
ALTER TABLE notifications_new RENAME TO notifications;
ALTER TABLE notification_reads_new RENAME TO notification_reads;
CREATE INDEX notification_reads_notification ON notification_reads(notification_id);

ALTER TABLE system_settings ADD COLUMN subscription_portal_header INTEGER NOT NULL DEFAULT 0 CHECK(subscription_portal_header IN (0,1));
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
