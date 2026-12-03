CREATE TABLE metric_history_partitions (
  role TEXT NOT NULL PRIMARY KEY CHECK(role IN ('current','previous')),
  week_start INTEGER NOT NULL CHECK(week_start>=0 AND (week_start+345600)%604800=0),
  schema_version INTEGER NOT NULL CHECK(schema_version=1)
) STRICT;

CREATE TABLE metrics_history (
  node_id TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
  bucket_start INTEGER NOT NULL CHECK(bucket_start>=0 AND bucket_start%30=0),
  last_sample_at INTEGER NOT NULL CHECK(last_sample_at>=bucket_start*1000 AND last_sample_at<(bucket_start+30)*1000),
  cpu_avg REAL CHECK(cpu_avg>=0),
  ram_used_avg REAL CHECK(ram_used_avg>=0),
  swap_used_avg REAL CHECK(swap_used_avg>=0),
  net_in_speed_max REAL CHECK(net_in_speed_max>=0),
  net_out_speed_max REAL CHECK(net_out_speed_max>=0),
  tcp_count_max INTEGER CHECK(tcp_count_max BETWEEN 0 AND 1048576),
  udp_count_max INTEGER CHECK(udp_count_max BETWEEN 0 AND 1048576),
  process_count_max INTEGER CHECK(process_count_max BETWEEN 0 AND 1048576),
  disk_read_speed_max REAL CHECK(disk_read_speed_max>=0),
  disk_write_speed_max REAL CHECK(disk_write_speed_max>=0),
  disk_read_iops_max REAL CHECK(disk_read_iops_max>=0),
  disk_write_iops_max REAL CHECK(disk_write_iops_max>=0),
  disk_await_ms_max REAL CHECK(disk_await_ms_max>=0),
  disk_util_percent_max REAL CHECK(disk_util_percent_max>=0 AND disk_util_percent_max<=100),
  ram_total INTEGER CHECK(ram_total>=0),
  swap_total INTEGER CHECK(swap_total>=0),
  net_in_total INTEGER CHECK(net_in_total>=0),
  net_out_total INTEGER CHECK(net_out_total>=0),
  net_month_in INTEGER CHECK(net_month_in>=0),
  net_month_out INTEGER CHECK(net_month_out>=0),
  traffic_period_start INTEGER CHECK(traffic_period_start>=0),
  disk_total INTEGER CHECK(disk_total>=0),
  disk_used INTEGER CHECK(disk_used>=0),
  disk_available INTEGER CHECK(disk_available>=0),
  load_1 REAL CHECK(load_1>=0),
  load_5 REAL CHECK(load_5>=0),
  load_15 REAL CHECK(load_15>=0),
  uptime_seconds REAL CHECK(uptime_seconds>=0),
  updated_at INTEGER NOT NULL CHECK(updated_at>=0),
  PRIMARY KEY(node_id,bucket_start)
) STRICT;

CREATE INDEX idx_metrics_history_time ON metrics_history(bucket_start);

CREATE TABLE metrics_history_old (
  node_id TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
  bucket_start INTEGER NOT NULL CHECK(bucket_start>=0 AND bucket_start%30=0),
  last_sample_at INTEGER NOT NULL CHECK(last_sample_at>=bucket_start*1000 AND last_sample_at<(bucket_start+30)*1000),
  cpu_avg REAL CHECK(cpu_avg>=0),
  ram_used_avg REAL CHECK(ram_used_avg>=0),
  swap_used_avg REAL CHECK(swap_used_avg>=0),
  net_in_speed_max REAL CHECK(net_in_speed_max>=0),
  net_out_speed_max REAL CHECK(net_out_speed_max>=0),
  tcp_count_max INTEGER CHECK(tcp_count_max BETWEEN 0 AND 1048576),
  udp_count_max INTEGER CHECK(udp_count_max BETWEEN 0 AND 1048576),
  process_count_max INTEGER CHECK(process_count_max BETWEEN 0 AND 1048576),
  disk_read_speed_max REAL CHECK(disk_read_speed_max>=0),
  disk_write_speed_max REAL CHECK(disk_write_speed_max>=0),
  disk_read_iops_max REAL CHECK(disk_read_iops_max>=0),
  disk_write_iops_max REAL CHECK(disk_write_iops_max>=0),
  disk_await_ms_max REAL CHECK(disk_await_ms_max>=0),
  disk_util_percent_max REAL CHECK(disk_util_percent_max>=0 AND disk_util_percent_max<=100),
  ram_total INTEGER CHECK(ram_total>=0),
  swap_total INTEGER CHECK(swap_total>=0),
  net_in_total INTEGER CHECK(net_in_total>=0),
  net_out_total INTEGER CHECK(net_out_total>=0),
  net_month_in INTEGER CHECK(net_month_in>=0),
  net_month_out INTEGER CHECK(net_month_out>=0),
  traffic_period_start INTEGER CHECK(traffic_period_start>=0),
  disk_total INTEGER CHECK(disk_total>=0),
  disk_used INTEGER CHECK(disk_used>=0),
  disk_available INTEGER CHECK(disk_available>=0),
  load_1 REAL CHECK(load_1>=0),
  load_5 REAL CHECK(load_5>=0),
  load_15 REAL CHECK(load_15>=0),
  uptime_seconds REAL CHECK(uptime_seconds>=0),
  updated_at INTEGER NOT NULL CHECK(updated_at>=0),
  PRIMARY KEY(node_id,bucket_start)
) STRICT;

CREATE INDEX idx_metrics_history_old_time ON metrics_history_old(bucket_start);

CREATE TABLE metric_ingest_checkpoints (
  node_id TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
  run_id TEXT NOT NULL CHECK(length(run_id) BETWEEN 1 AND 128),
  metric_group TEXT NOT NULL CHECK(metric_group IN ('fast','full','public_ip','legacy')),
  committed_sequence INTEGER NOT NULL CHECK(committed_sequence>0),
  sampled_at INTEGER NOT NULL CHECK(sampled_at>=0),
  PRIMARY KEY(node_id,run_id,metric_group)
) STRICT;

CREATE TABLE tcp_probe_history (
  node_id TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
  bucket_start INTEGER NOT NULL CHECK(bucket_start>=0 AND bucket_start%60=0),
  sampled_at INTEGER NOT NULL CHECK(sampled_at>=bucket_start*1000 AND sampled_at<(bucket_start+60)*1000),
  targets_json TEXT NOT NULL CHECK (json_valid(targets_json) AND json_type(targets_json) = 'array' AND json_array_length(targets_json) BETWEEN 1 AND 30),
  PRIMARY KEY(node_id,bucket_start)
);

CREATE TABLE tcp_probe_history_old (
  node_id TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
  bucket_start INTEGER NOT NULL CHECK(bucket_start>=0 AND bucket_start%60=0),
  sampled_at INTEGER NOT NULL CHECK(sampled_at>=bucket_start*1000 AND sampled_at<(bucket_start+60)*1000),
  targets_json TEXT NOT NULL CHECK (json_valid(targets_json) AND json_type(targets_json) = 'array' AND json_array_length(targets_json) BETWEEN 1 AND 30),
  PRIMARY KEY(node_id,bucket_start)
);

CREATE TABLE node_daily_traffic (
  registration_at TEXT NOT NULL,
  node_id TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
  day_start INTEGER NOT NULL CHECK(day_start>=0),
  day_end INTEGER NOT NULL CHECK(day_end>day_start AND day_end-day_start<=93600000),
  rx_bytes INTEGER NOT NULL CHECK(rx_bytes>=0),
  tx_bytes INTEGER NOT NULL CHECK(tx_bytes>=0),
  sampled_at INTEGER NOT NULL CHECK(sampled_at>=day_start AND sampled_at<=day_end),
  revision INTEGER NOT NULL CHECK(revision>0),
  quality INTEGER NOT NULL CHECK(quality BETWEEN 0 AND 15),
  PRIMARY KEY(node_id,registration_at,day_start)
) STRICT;

CREATE INDEX idx_daily_traffic_interval ON node_daily_traffic(node_id,day_start,day_end,registration_at);

CREATE TABLE node_system_info (
  node_id TEXT NOT NULL PRIMARY KEY REFERENCES nodes(id) ON DELETE CASCADE,
  os_id TEXT NOT NULL CHECK(length(os_id)<=128),
  os_name TEXT NOT NULL CHECK(length(os_name)<=256),
  os_version TEXT NOT NULL CHECK(length(os_version)<=256),
  sampled_at INTEGER NOT NULL CHECK(sampled_at>=0),
  unavailable INTEGER NOT NULL CHECK(unavailable IN (0,1))
) STRICT;

CREATE TABLE node_public_addresses (
  node_id TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
  family INTEGER NOT NULL CHECK(family IN (4,6)),
  address TEXT NOT NULL CHECK(length(address)<=45),
  sampled_at INTEGER NOT NULL CHECK(sampled_at>=0),
  unavailable INTEGER NOT NULL CHECK(unavailable IN (0,1)),
  CHECK((unavailable=1 AND address='') OR (unavailable=0 AND address!='')),
  PRIMARY KEY(node_id,family)
) STRICT;

CREATE TABLE node_telemetry_settings (
  traffic_json TEXT CHECK(traffic_json IS NULL OR json_valid(traffic_json)),
  node_id TEXT NOT NULL PRIMARY KEY REFERENCES nodes(id) ON DELETE CASCADE,
  revision INTEGER NOT NULL CHECK(revision BETWEEN 1 AND 9223372036854775807),
  collection_seconds INTEGER NOT NULL CHECK(collection_seconds BETWEEN 1 AND 60),
  http_report_seconds INTEGER NOT NULL CHECK(http_report_seconds BETWEEN 30 AND 180),
  wss_report_seconds INTEGER NOT NULL CHECK(wss_report_seconds BETWEEN 1 AND 5),
  connection_mode TEXT NOT NULL CHECK(connection_mode='auto_http_wss'),
  log_level TEXT NOT NULL DEFAULT 'warn' CHECK(log_level IN ('debug','info','warn','error')),
  result_json TEXT CHECK(result_json IS NULL OR json_valid(result_json)),
  tcp_probe_json TEXT CHECK(tcp_probe_json IS NULL OR json_valid(tcp_probe_json)),
  probe_method TEXT CHECK(probe_method IN ('icmp','tcp'))
);
