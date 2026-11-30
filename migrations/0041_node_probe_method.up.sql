ALTER TABLE node_telemetry_settings ADD COLUMN probe_method TEXT CHECK(probe_method IN ('icmp','tcp'));
INSERT INTO node_telemetry_settings(node_id,revision,collection_seconds,http_report_seconds,wss_report_seconds,connection_mode)
 SELECT id,1,30,60,2,'auto_http_wss' FROM nodes WHERE EXISTS(SELECT 1 FROM system_settings WHERE id=1)
 ON CONFLICT(node_id) DO NOTHING;
UPDATE node_telemetry_settings SET revision=revision+1,result_json=NULL,probe_method=CASE
 WHEN COALESCE(json_extract(tcp_probe_json,'$.targets'),(SELECT tcp_probe_targets FROM system_settings WHERE id=1),'[]') NOT LIKE '%"icmp:%'
 AND json_array_length(COALESCE(json_extract(tcp_probe_json,'$.targets'),(SELECT tcp_probe_targets FROM system_settings WHERE id=1),'[]'))>0 THEN 'tcp'
 ELSE 'icmp' END;
