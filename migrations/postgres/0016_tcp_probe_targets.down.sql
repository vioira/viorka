-- Reject a downgrade before modifying tables if it would lose configured targets or observations.
CREATE TEMP TABLE tcp_downgrade_guard (target_count INTEGER CHECK(target_count=0));
INSERT INTO tcp_downgrade_guard SELECT 1 WHERE
 EXISTS(SELECT 1 FROM system_settings WHERE json_array_length(tcp_probe_targets)>3 OR json_array_length(tcp_probe_names)>3)
 OR EXISTS(SELECT 1 FROM node_telemetry_settings WHERE json_array_length(json_extract(tcp_probe_json,'$.targets'))>3)
 OR EXISTS(SELECT 1 FROM tcp_probe_history WHERE json_array_length(extra_targets)>0)
 OR EXISTS(SELECT 1 FROM tcp_probe_history_old WHERE json_array_length(extra_targets)>0);
DROP TABLE tcp_downgrade_guard;
ALTER TABLE system_settings RENAME COLUMN tcp_probe_targets TO old_tcp_probe_targets;
ALTER TABLE system_settings ADD COLUMN tcp_probe_targets TEXT NOT NULL DEFAULT '[]' CHECK(json_valid(tcp_probe_targets) AND json_type(tcp_probe_targets)='array' AND json_array_length(tcp_probe_targets)<=3);
UPDATE system_settings SET tcp_probe_targets=old_tcp_probe_targets;
ALTER TABLE system_settings DROP COLUMN old_tcp_probe_targets;
ALTER TABLE system_settings RENAME COLUMN tcp_probe_names TO old_tcp_probe_names;
ALTER TABLE system_settings ADD COLUMN tcp_probe_names TEXT NOT NULL DEFAULT '[]' CHECK(json_valid(tcp_probe_names) AND json_type(tcp_probe_names)='array' AND json_array_length(tcp_probe_names)<=3);
UPDATE system_settings SET tcp_probe_names=old_tcp_probe_names;
ALTER TABLE system_settings DROP COLUMN old_tcp_probe_names;
ALTER TABLE system_settings DROP COLUMN tcp_probe_display_targets;
ALTER TABLE tcp_probe_history DROP COLUMN extra_targets;
ALTER TABLE tcp_probe_history_old DROP COLUMN extra_targets;
