ALTER TABLE system_settings ADD COLUMN tcp_probe_concurrency INTEGER NOT NULL DEFAULT 8
  CHECK (typeof(tcp_probe_concurrency)='integer' AND tcp_probe_concurrency BETWEEN 1 AND 30);
ALTER TABLE system_settings ADD COLUMN tcp_probe_low_resource_concurrency INTEGER NOT NULL DEFAULT 2
  CHECK (typeof(tcp_probe_low_resource_concurrency)='integer' AND tcp_probe_low_resource_concurrency BETWEEN 1 AND 30);

-- Earlier deliveries used the Agent defaults. Keep their revisions and receipts.
ALTER TABLE node_telemetry_settings ADD COLUMN probe_concurrency_delivered INTEGER NOT NULL DEFAULT 0
  CHECK (probe_concurrency_delivered IN (0,1));
