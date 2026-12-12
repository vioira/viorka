-- Agents reject different targets at the same revision. A missing row may
-- already have been delivered as revision 1 before its receipt reached us.
INSERT INTO node_telemetry_settings(node_id, revision, collection_seconds, http_report_seconds, wss_report_seconds, connection_mode)
SELECT n.id, 2, 30, 60, 2, 'auto_http_wss'
FROM nodes n LEFT JOIN node_telemetry_settings t ON t.node_id = n.id
WHERE t.probe_method IS NULL
  AND CASE WHEN t.tcp_probe_json IS NULL
           THEN (SELECT json_array_length(tcp_probe_targets) FROM system_settings WHERE id = 1)
           ELSE json_array_length(json_extract(t.tcp_probe_json, '$.targets'))
      END > 0
ON CONFLICT(node_id) DO UPDATE SET revision = node_telemetry_settings.revision + 1, result_json = NULL;
