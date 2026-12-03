CREATE TABLE engines (
  observed_at TEXT NOT NULL DEFAULT '',
  observed_revision INTEGER NOT NULL DEFAULT 0 CHECK(observed_revision>=0 AND observed_revision<=desired_revision),
  desired_revision INTEGER NOT NULL DEFAULT 0 CHECK(desired_revision>=0),
  run_intent TEXT NOT NULL DEFAULT 'running' CHECK(run_intent IN ('running','stopped')),
  id TEXT NOT NULL PRIMARY KEY,
  node_id TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
  name TEXT NOT NULL CHECK(name IN ('sing-box','xray','realm')),
  version TEXT,
  binary_path TEXT,
  ownership TEXT NOT NULL DEFAULT 'observed' CHECK(ownership IN ('managed','observed')),
  status TEXT NOT NULL DEFAULT 'unknown',
  last_absent_revision INTEGER NOT NULL DEFAULT 0 CHECK(last_absent_revision>=0),
  singbox_metering INTEGER NOT NULL DEFAULT 0 CHECK(singbox_metering IN (0,1)),
  UNIQUE(node_id,name)
);

CREATE TABLE engine_credentials (
  engine_id TEXT NOT NULL PRIMARY KEY REFERENCES engines(id) ON DELETE CASCADE,
  encrypted TEXT NOT NULL
);

CREATE TABLE engine_drafts (
  engine_id TEXT NOT NULL PRIMARY KEY REFERENCES engines(id) ON DELETE CASCADE,
  version INTEGER NOT NULL DEFAULT 0 CHECK(version>=0),
  services_json TEXT NOT NULL DEFAULT '[]' CHECK(json_valid(services_json)),
  updated_by TEXT REFERENCES users(id),
  updated_at TEXT NOT NULL,
  routing_json TEXT NOT NULL DEFAULT 'null'
);

CREATE TABLE engine_node_grants (
  user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  node_id TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
  can_manage INTEGER NOT NULL DEFAULT 0 CHECK(can_manage IN (0,1)),
  can_export INTEGER NOT NULL DEFAULT 0 CHECK(can_export IN (0,1)),
  PRIMARY KEY(user_id,node_id)
);

CREATE TABLE engine_port_reservations (
  node_id TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
  engine_id TEXT NOT NULL REFERENCES engines(id) ON DELETE CASCADE,
  service_id TEXT NOT NULL,
  listen_host TEXT NOT NULL,
  listen_port INTEGER NOT NULL CHECK(listen_port BETWEEN 1 AND 65535),
  network TEXT NOT NULL DEFAULT 'tcp' CHECK(network IN ('tcp','udp')),
  PRIMARY KEY(engine_id,service_id,listen_host,listen_port,network),
  UNIQUE(node_id,listen_host,listen_port,network)
);

CREATE TABLE engine_operations (
  task_id TEXT NOT NULL PRIMARY KEY REFERENCES tasks(id) ON DELETE CASCADE,
  engine_id TEXT NOT NULL REFERENCES engines(id),
  draft_version INTEGER NOT NULL,
  command_encrypted TEXT NOT NULL,
  request_json TEXT NOT NULL,
  public_snapshot TEXT NOT NULL CHECK(json_valid(public_snapshot)),
  credential_encrypted TEXT NOT NULL,
  operation TEXT NOT NULL,
  revision INTEGER NOT NULL,
  active INTEGER NOT NULL DEFAULT 1 CHECK(active IN (0,1)),
  requires_ss_outbound INTEGER NOT NULL DEFAULT 0 CHECK(requires_ss_outbound IN (0,1)),
  requires_ss_inbound INTEGER NOT NULL DEFAULT 0 CHECK(requires_ss_inbound IN (0,1)),
  requires_hysteria2 INTEGER NOT NULL DEFAULT 0 CHECK(requires_hysteria2 IN (0,1)),
  requires_tuic INTEGER NOT NULL DEFAULT 0 CHECK(requires_tuic IN (0,1)),
  requires_certificate INTEGER NOT NULL DEFAULT 0 CHECK(requires_certificate IN (0,1)),
  requires_socks5 INTEGER NOT NULL DEFAULT 0 CHECK(requires_socks5 IN (0,1)),
  requires_http INTEGER NOT NULL DEFAULT 0 CHECK(requires_http IN (0,1)),
  requires_realm_udp INTEGER NOT NULL DEFAULT 0 CHECK(requires_realm_udp IN (0,1)),
  requires_shared_users INTEGER NOT NULL DEFAULT 0 CHECK(requires_shared_users IN (0,1)),
  requires_relay_admission INTEGER NOT NULL DEFAULT 0 CHECK(requires_relay_admission IN (0,1)),
  requires_singbox_users INTEGER NOT NULL DEFAULT 0 CHECK(requires_singbox_users IN (0,1))
);

CREATE UNIQUE INDEX engine_operation_mutex ON engine_operations(engine_id) WHERE active=1;

CREATE TABLE engine_targets (
  engine_id TEXT NOT NULL PRIMARY KEY REFERENCES engines(id) ON DELETE CASCADE,
  revision INTEGER NOT NULL CHECK(revision > 0),
  command_encrypted TEXT NOT NULL,
  public_snapshot TEXT NOT NULL CHECK(json_valid(public_snapshot)),
  credential_encrypted TEXT NOT NULL,
  updated_by TEXT NOT NULL REFERENCES users(id),
  sync_error TEXT NOT NULL DEFAULT '',
  requires_ss_outbound INTEGER NOT NULL DEFAULT 0 CHECK(requires_ss_outbound IN (0,1)),
  requires_ss_inbound INTEGER NOT NULL DEFAULT 0 CHECK(requires_ss_inbound IN (0,1)),
  requires_hysteria2 INTEGER NOT NULL DEFAULT 0 CHECK(requires_hysteria2 IN (0,1)),
  requires_tuic INTEGER NOT NULL DEFAULT 0 CHECK(requires_tuic IN (0,1)),
  requires_certificate INTEGER NOT NULL DEFAULT 0 CHECK(requires_certificate IN (0,1)),
  requires_socks5 INTEGER NOT NULL DEFAULT 0 CHECK(requires_socks5 IN (0,1)),
  requires_http INTEGER NOT NULL DEFAULT 0 CHECK(requires_http IN (0,1)),
  requires_realm_udp INTEGER NOT NULL DEFAULT 0 CHECK(requires_realm_udp IN (0,1)),
  requires_shared_users INTEGER NOT NULL DEFAULT 0 CHECK(requires_shared_users IN (0,1)),
  requires_relay_admission INTEGER NOT NULL DEFAULT 0 CHECK(requires_relay_admission IN (0,1)),
  requires_singbox_users INTEGER NOT NULL DEFAULT 0 CHECK(requires_singbox_users IN (0,1))
);

CREATE TABLE engine_recovery_metadata (
  engine_id TEXT NOT NULL PRIMARY KEY,
  command_digest TEXT NOT NULL,
  snapshot_encrypted TEXT NOT NULL
);

CREATE TABLE config_revisions (
  id TEXT NOT NULL PRIMARY KEY,
  node_id TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
  resource_kind TEXT NOT NULL,
  resource_id TEXT NOT NULL,
  revision INTEGER NOT NULL CHECK(revision > 0),
  sha256 TEXT NOT NULL,
  desired_json TEXT NOT NULL,
  created_by TEXT REFERENCES users(id),
  created_at TEXT NOT NULL,
  UNIQUE(node_id,resource_kind,resource_id,revision)
);

CREATE TABLE managed_engine_recoveries (
  task_id TEXT NOT NULL PRIMARY KEY REFERENCES tasks(id) ON DELETE CASCADE,
  snapshot_encrypted TEXT NOT NULL,
  recovered_engine_id TEXT NOT NULL DEFAULT ''
);

CREATE TABLE outbound_configs (
  id TEXT NOT NULL PRIMARY KEY,
  name TEXT NOT NULL UNIQUE,
  version INTEGER NOT NULL CHECK(version > 0),
  config_encrypted TEXT NOT NULL,
  created_at TEXT NOT NULL
);

CREATE TABLE protocol_presets (
  id TEXT NOT NULL PRIMARY KEY,
  name TEXT NOT NULL UNIQUE CHECK(length(name) BETWEEN 1 AND 128),
  protocol TEXT NOT NULL CHECK(protocol IN ('vless','shadowsocks','hysteria2','tuic','socks5','http')),
  config_json TEXT NOT NULL CHECK(json_valid(config_json)),
  created_at TEXT NOT NULL
);
