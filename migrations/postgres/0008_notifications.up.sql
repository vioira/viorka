CREATE TABLE notifications (
  id TEXT NOT NULL,
  node_id TEXT NOT NULL,
  created_at TEXT NOT NULL,
  message TEXT NOT NULL,
  title TEXT DEFAULT '节点离线' NOT NULL,
  event_kind TEXT DEFAULT 'trigger' NOT NULL,
  CONSTRAINT notifications_event_kind_check CHECK ((event_kind IN ('trigger', 'repeat', 'recovery'))),
  CONSTRAINT notifications_pkey PRIMARY KEY (id),
  CONSTRAINT notifications_node_id_fkey FOREIGN KEY (node_id) REFERENCES nodes(id) ON DELETE CASCADE
);

CREATE TABLE notification_reads (
  user_id TEXT NOT NULL,
  notification_id TEXT NOT NULL,
  CONSTRAINT notification_reads_pkey PRIMARY KEY (user_id, notification_id),
  CONSTRAINT notification_reads_notification_id_fkey FOREIGN KEY (notification_id) REFERENCES notifications(id) ON DELETE CASCADE,
  CONSTRAINT notification_reads_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
);

CREATE INDEX notification_reads_notification ON notification_reads (notification_id);

CREATE TABLE alert_config (
  id BIGINT NOT NULL,
  revision BIGINT NOT NULL,
  config_json TEXT NOT NULL,
  CONSTRAINT alert_config_id_check CHECK ((id = 1)),
  CONSTRAINT alert_config_revision_check CHECK ((revision >= 1)),
  CONSTRAINT alert_config_pkey PRIMARY KEY (id)
);

INSERT INTO alert_config (id, revision, config_json) VALUES
  (1, 1, '');

CREATE TABLE alert_channels (
  id TEXT NOT NULL,
  secret_encrypted TEXT NOT NULL,
  last_state TEXT DEFAULT '' NOT NULL,
  last_at TEXT DEFAULT '' NOT NULL,
  last_detail TEXT DEFAULT '' NOT NULL,
  CONSTRAINT alert_channels_pkey PRIMARY KEY (id)
);

CREATE TABLE alert_states (
  rule_id TEXT NOT NULL,
  node_id TEXT NOT NULL,
  started_ms BIGINT NOT NULL,
  last_sent_ms BIGINT NOT NULL,
  evaluated_ms BIGINT NOT NULL,
  period_ms BIGINT NOT NULL,
  CONSTRAINT alert_states_pkey PRIMARY KEY (rule_id, node_id),
  CONSTRAINT alert_states_node_id_fkey FOREIGN KEY (node_id) REFERENCES nodes(id) ON DELETE CASCADE
);

CREATE TABLE alert_deliveries (
  id TEXT NOT NULL,
  channel_id TEXT NOT NULL,
  title TEXT NOT NULL,
  body TEXT NOT NULL,
  attempts BIGINT DEFAULT 0 NOT NULL,
  due_ms BIGINT NOT NULL,
  created_ms BIGINT NOT NULL,
  "position" BIGINT NOT NULL,
  CONSTRAINT alert_deliveries_channel_id_position_key UNIQUE (channel_id, "position"),
  CONSTRAINT alert_deliveries_pkey PRIMARY KEY (id),
  CONSTRAINT alert_deliveries_channel_id_fkey FOREIGN KEY (channel_id) REFERENCES alert_channels(id) ON DELETE CASCADE
);

CREATE INDEX alert_deliveries_due ON alert_deliveries (due_ms, created_ms, id);
