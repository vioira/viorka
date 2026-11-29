ALTER TABLE system_settings RENAME COLUMN tcp_probe_targets TO old_tcp_probe_targets;
ALTER TABLE system_settings ADD COLUMN tcp_probe_targets TEXT NOT NULL DEFAULT '["zj-ct-v4.ip.zstaticcdn.com:80","zj-cu-v4.ip.zstaticcdn.com:80","zj-cm-v4.ip.zstaticcdn.com:80"]' CHECK(json_valid(tcp_probe_targets) AND json_type(tcp_probe_targets)='array' AND json_array_length(tcp_probe_targets)<=30);
UPDATE system_settings SET tcp_probe_targets=old_tcp_probe_targets;
ALTER TABLE system_settings DROP COLUMN old_tcp_probe_targets;
ALTER TABLE system_settings RENAME COLUMN tcp_probe_names TO old_tcp_probe_names;
ALTER TABLE system_settings ADD COLUMN tcp_probe_names TEXT NOT NULL DEFAULT '["电信","联通","移动"]' CHECK(json_valid(tcp_probe_names) AND json_type(tcp_probe_names)='array' AND json_array_length(tcp_probe_names)<=30);
UPDATE system_settings SET tcp_probe_names=old_tcp_probe_names;
ALTER TABLE system_settings DROP COLUMN old_tcp_probe_names;
ALTER TABLE system_settings ADD COLUMN tcp_probe_display_targets TEXT CHECK(tcp_probe_display_targets IS NULL OR (json_valid(tcp_probe_display_targets) AND json_type(tcp_probe_display_targets)='array' AND json_array_length(tcp_probe_display_targets)<=8));
INSERT INTO node_telemetry_settings(node_id,revision,collection_seconds,http_report_seconds,wss_report_seconds,connection_mode)
 SELECT id,2,30,60,2,'auto_http_wss' FROM nodes WHERE EXISTS (SELECT 1 FROM system_settings WHERE (revision=1 AND json_array_length(tcp_probe_targets)=0 AND json_array_length(tcp_probe_names)=0)
 OR (tcp_probe_targets='["zj-ct-v4.ip.zstaticcdn.com:80","zj-cu-v4.ip.zstaticcdn.com:80","zj-cm-v4.ip.zstaticcdn.com:80"]' AND tcp_probe_names='["浙江电信","浙江联通","浙江移动"]'))
 ON CONFLICT(node_id) DO UPDATE SET revision=node_telemetry_settings.revision+1,result_json=NULL WHERE node_telemetry_settings.tcp_probe_json IS NULL;
UPDATE system_settings SET revision=revision+1,tcp_probe_targets='["zj-ct-v4.ip.zstaticcdn.com:80","zj-cu-v4.ip.zstaticcdn.com:80","zj-cm-v4.ip.zstaticcdn.com:80"]',tcp_probe_names='["电信","联通","移动"]'
 WHERE (revision=1 AND json_array_length(tcp_probe_targets)=0 AND json_array_length(tcp_probe_names)=0)
 OR (tcp_probe_targets='["zj-ct-v4.ip.zstaticcdn.com:80","zj-cu-v4.ip.zstaticcdn.com:80","zj-cm-v4.ip.zstaticcdn.com:80"]' AND tcp_probe_names='["浙江电信","浙江联通","浙江移动"]');
ALTER TABLE tcp_probe_history ADD COLUMN extra_targets TEXT NOT NULL DEFAULT '[]' CHECK(json_valid(extra_targets) AND json_type(extra_targets)='array' AND json_array_length(extra_targets)<=27 AND (json_array_length(extra_targets)=0 OR target_3 IS NOT NULL));
ALTER TABLE tcp_probe_history_old ADD COLUMN extra_targets TEXT NOT NULL DEFAULT '[]' CHECK(json_valid(extra_targets) AND json_type(extra_targets)='array' AND json_array_length(extra_targets)<=27 AND (json_array_length(extra_targets)=0 OR target_3 IS NOT NULL));
