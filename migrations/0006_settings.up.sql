CREATE TABLE system_settings (
  id INTEGER PRIMARY KEY CHECK(id=1),
  revision INTEGER NOT NULL CHECK(revision>=1),
  panel_name TEXT NOT NULL CHECK(length(panel_name) BETWEEN 1 AND 128),
  public_origin TEXT NOT NULL,
  realtime_updates INTEGER NOT NULL CHECK(realtime_updates IN (0,1)),
  auto_backup INTEGER NOT NULL CHECK(auto_backup IN (0,1)),
  heartbeat_timeout_seconds INTEGER NOT NULL DEFAULT 60 CHECK(heartbeat_timeout_seconds BETWEEN 60 AND 3600),
  offline_alert_minutes INTEGER NOT NULL DEFAULT 5 CHECK(offline_alert_minutes IN (0,5,6,7,8,9,10,15,20,25,30,60)),
  tcp_probe_names TEXT NOT NULL DEFAULT '["电信","联通","移动"]' CHECK(json_valid(tcp_probe_names) AND json_type(tcp_probe_names)='array' AND json_array_length(tcp_probe_names)<=30),
  tcp_probe_display_targets TEXT CHECK(tcp_probe_display_targets IS NULL OR (json_valid(tcp_probe_display_targets) AND json_type(tcp_probe_display_targets)='array' AND json_array_length(tcp_probe_display_targets)<=8)),
  tcp_probe_targets TEXT NOT NULL DEFAULT '["icmp:zj-ct-v4.ip.zstaticcdn.com","icmp:zj-cu-v4.ip.zstaticcdn.com","icmp:zj-cm-v4.ip.zstaticcdn.com"]' CHECK(json_valid(tcp_probe_targets) AND json_type(tcp_probe_targets)='array' AND json_array_length(tcp_probe_targets)<=30)
);

CREATE TABLE backup_policy (
  id INTEGER PRIMARY KEY CHECK(id=1),
  revision INTEGER NOT NULL CHECK(revision>=1),
  enabled INTEGER NOT NULL CHECK(enabled IN (0,1)),
  cron TEXT NOT NULL CHECK(length(cron) BETWEEN 9 AND 128),
  retention_days INTEGER NOT NULL CHECK(retention_days BETWEEN 0 AND 36500),
  max_copies INTEGER NOT NULL CHECK(max_copies BETWEEN 0 AND 10000),
  s3_json TEXT NOT NULL CHECK(json_valid(s3_json)),
  secret_encrypted TEXT NOT NULL
);

INSERT INTO backup_policy (id, revision, enabled, cron, retention_days, max_copies, s3_json, secret_encrypted) VALUES
  (1, 1, 0, '0 3 * * *', 14, 0, '{}', '');
