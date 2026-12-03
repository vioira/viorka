CREATE TABLE system_settings (
  id BIGINT NOT NULL,
  revision BIGINT NOT NULL,
  panel_name TEXT NOT NULL,
  public_origin TEXT NOT NULL,
  heartbeat_timeout_seconds BIGINT DEFAULT 60 NOT NULL,
  realtime_updates BIGINT NOT NULL,
  auto_backup BIGINT NOT NULL,
  offline_alert_minutes INTEGER DEFAULT 5 NOT NULL,
  tcp_probe_names TEXT DEFAULT '["电信","联通","移动"]' NOT NULL,
  tcp_probe_display_targets TEXT,
  tcp_probe_targets TEXT DEFAULT '["icmp:zj-ct-v4.ip.zstaticcdn.com","icmp:zj-cu-v4.ip.zstaticcdn.com","icmp:zj-cm-v4.ip.zstaticcdn.com"]' NOT NULL,
  CONSTRAINT system_settings_auto_backup_check CHECK ((auto_backup IN ((0)::bigint, (1)::bigint))),
  CONSTRAINT system_settings_heartbeat_timeout_seconds_check CHECK (((heartbeat_timeout_seconds >= 60) AND (heartbeat_timeout_seconds <= 3600))),
  CONSTRAINT system_settings_id_check CHECK ((id = 1)),
  CONSTRAINT system_settings_offline_alert_minutes_check CHECK ((offline_alert_minutes IN (0, 5, 6, 7, 8, 9, 10, 15, 20, 25, 30, 60))),
  CONSTRAINT system_settings_panel_name_check CHECK (((length(panel_name) >= 1) AND (length(panel_name) <= 128))),
  CONSTRAINT system_settings_revision_check CHECK ((revision >= 1)),
  CONSTRAINT system_settings_realtime_updates_check CHECK ((realtime_updates IN ((0)::bigint, (1)::bigint))),
  CONSTRAINT system_settings_tcp_probe_display_targets_check CHECK (((tcp_probe_display_targets IS NULL) OR (json_valid(tcp_probe_display_targets) AND (json_type(tcp_probe_display_targets) = 'array') AND (json_array_length(tcp_probe_display_targets) <= 8)))),
  CONSTRAINT system_settings_tcp_probe_names_check1 CHECK ((json_valid(tcp_probe_names) AND (json_type(tcp_probe_names) = 'array') AND (json_array_length(tcp_probe_names) <= 30))),
  CONSTRAINT system_settings_tcp_probe_targets_check CHECK ((json_valid(tcp_probe_targets) AND (json_type(tcp_probe_targets) = 'array') AND (json_array_length(tcp_probe_targets) <= 30))),
  CONSTRAINT system_settings_pkey PRIMARY KEY (id)
);

CREATE TABLE backup_policy (
  id BIGINT NOT NULL,
  revision BIGINT NOT NULL,
  enabled BIGINT NOT NULL,
  cron TEXT NOT NULL,
  retention_days BIGINT NOT NULL,
  max_copies BIGINT NOT NULL,
  s3_json TEXT NOT NULL,
  secret_encrypted TEXT NOT NULL,
  CONSTRAINT backup_policy_cron_check CHECK (((length(cron) >= 9) AND (length(cron) <= 128))),
  CONSTRAINT backup_policy_enabled_check CHECK ((enabled IN ((0)::bigint, (1)::bigint))),
  CONSTRAINT backup_policy_id_check CHECK ((id = 1)),
  CONSTRAINT backup_policy_max_copies_check CHECK (((max_copies >= 0) AND (max_copies <= 10000))),
  CONSTRAINT backup_policy_retention_days_check CHECK (((retention_days >= 0) AND (retention_days <= 36500))),
  CONSTRAINT backup_policy_revision_check CHECK ((revision >= 1)),
  CONSTRAINT backup_policy_s3_json_check CHECK (json_valid(s3_json)),
  CONSTRAINT backup_policy_pkey PRIMARY KEY (id)
);

INSERT INTO backup_policy (id, revision, enabled, cron, retention_days, max_copies, s3_json, secret_encrypted) VALUES
  (1, 1, 0, '0 3 * * *', 14, 0, '{}', '');
