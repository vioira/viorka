-- The delivery describes the negotiated subset of the current revision only.
ALTER TABLE node_telemetry_settings ADD COLUMN probe_delivery TEXT
  CHECK (probe_delivery IN ('full','omitted','tcp_only','first_three','tcp_first_three','legacy'));

-- Online was recorded before settings were sent. A previously connected
-- Agent may have persisted even the implicit revision 1 without a receipt.
INSERT INTO node_telemetry_settings(node_id,revision,collection_seconds,http_report_seconds,wss_report_seconds,connection_mode,probe_delivery)
SELECT id,1,30,60,2,'auto_http_wss','legacy' FROM nodes WHERE last_seen_at IS NOT NULL
ON CONFLICT(node_id) DO UPDATE SET probe_delivery='legacy'
WHERE node_telemetry_settings.result_json IS NULL;

-- With no global targets, an old successful receipt could mean either an
-- omitted probe field or an explicit empty list. Reserve a new revision once.
UPDATE node_telemetry_settings SET probe_delivery = CASE
  WHEN tcp_probe_json IS NULL AND COALESCE((SELECT json_array_length(tcp_probe_targets) FROM system_settings WHERE id=1),0)=0
  THEN 'legacy' ELSE 'full' END
WHERE json_extract(result_json,'$.state') = 'applied';

-- Older Panels marked a successfully applied subset as invalid_settings.
UPDATE node_telemetry_settings SET probe_delivery = 'legacy'
WHERE json_extract(result_json,'$.error_code') IN ('invalid_settings','revision_conflict')
  AND CAST(json_extract(result_json,'$.applied_revision') AS BIGINT) = revision;
