UPDATE node_telemetry_settings SET revision=revision+1,result_json=NULL;
ALTER TABLE node_telemetry_settings DROP COLUMN probe_method;
