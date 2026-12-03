CREATE TABLE engines (
  observed_at TEXT DEFAULT '' NOT NULL,
  observed_revision BIGINT DEFAULT 0 NOT NULL,
  desired_revision BIGINT DEFAULT 0 NOT NULL,
  run_intent TEXT DEFAULT 'running' NOT NULL,
  id TEXT NOT NULL,
  node_id TEXT NOT NULL,
  name TEXT NOT NULL,
  version TEXT,
  binary_path TEXT,
  ownership TEXT DEFAULT 'observed' NOT NULL,
  status TEXT DEFAULT 'unknown' NOT NULL,
  last_absent_revision BIGINT DEFAULT 0 NOT NULL,
  singbox_metering INTEGER DEFAULT 0 NOT NULL,
  CONSTRAINT engines_check CHECK (((observed_revision >= 0) AND (observed_revision <= desired_revision))),
  CONSTRAINT engines_desired_revision_check CHECK ((desired_revision >= 0)),
  CONSTRAINT engines_last_absent_revision_check CHECK ((last_absent_revision >= 0)),
  CONSTRAINT engines_name_check CHECK ((name IN ('sing-box', 'xray', 'realm'))),
  CONSTRAINT engines_ownership_check CHECK ((ownership IN ('managed', 'observed'))),
  CONSTRAINT engines_run_intent_check CHECK ((run_intent IN ('running', 'stopped'))),
  CONSTRAINT engines_singbox_metering_check CHECK ((singbox_metering IN (0, 1))),
  CONSTRAINT engines_node_id_name_key UNIQUE (node_id, name),
  CONSTRAINT engines_pkey PRIMARY KEY (id),
  CONSTRAINT engines_node_id_fkey FOREIGN KEY (node_id) REFERENCES nodes(id) ON DELETE CASCADE
);

CREATE TABLE engine_credentials (
  engine_id TEXT NOT NULL,
  encrypted TEXT NOT NULL,
  CONSTRAINT engine_credentials_pkey PRIMARY KEY (engine_id),
  CONSTRAINT engine_credentials_engine_id_fkey FOREIGN KEY (engine_id) REFERENCES engines(id) ON DELETE CASCADE
);

CREATE TABLE engine_drafts (
  engine_id TEXT NOT NULL,
  version BIGINT DEFAULT 0 NOT NULL,
  services_json TEXT DEFAULT '[]' NOT NULL,
  updated_by TEXT,
  updated_at TEXT NOT NULL,
  routing_json TEXT DEFAULT 'null' NOT NULL,
  CONSTRAINT engine_drafts_services_json_check CHECK (json_valid(services_json)),
  CONSTRAINT engine_drafts_version_check CHECK ((version >= 0)),
  CONSTRAINT engine_drafts_pkey PRIMARY KEY (engine_id),
  CONSTRAINT engine_drafts_engine_id_fkey FOREIGN KEY (engine_id) REFERENCES engines(id) ON DELETE CASCADE,
  CONSTRAINT engine_drafts_updated_by_fkey FOREIGN KEY (updated_by) REFERENCES users(id)
);

CREATE TABLE engine_node_grants (
  user_id TEXT NOT NULL,
  node_id TEXT NOT NULL,
  can_manage BIGINT DEFAULT 0 NOT NULL,
  can_export BIGINT DEFAULT 0 NOT NULL,
  CONSTRAINT engine_node_grants_can_export_check CHECK ((can_export IN ((0)::bigint, (1)::bigint))),
  CONSTRAINT engine_node_grants_can_manage_check CHECK ((can_manage IN ((0)::bigint, (1)::bigint))),
  CONSTRAINT engine_node_grants_pkey PRIMARY KEY (user_id, node_id),
  CONSTRAINT engine_node_grants_node_id_fkey FOREIGN KEY (node_id) REFERENCES nodes(id) ON DELETE CASCADE,
  CONSTRAINT engine_node_grants_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
);

CREATE TABLE engine_port_reservations (
  node_id TEXT NOT NULL,
  engine_id TEXT NOT NULL,
  service_id TEXT NOT NULL,
  listen_host TEXT NOT NULL,
  listen_port BIGINT NOT NULL,
  network TEXT DEFAULT 'tcp' NOT NULL,
  CONSTRAINT engine_port_reservations_new_listen_port_check CHECK (((listen_port >= 1) AND (listen_port <= 65535))),
  CONSTRAINT engine_port_reservations_new_network_check CHECK ((network IN ('tcp', 'udp'))),
  CONSTRAINT engine_port_reservations_new_node_id_listen_host_listen_por_key UNIQUE (node_id, listen_host, listen_port, network),
  CONSTRAINT engine_port_reservations_new_pkey PRIMARY KEY (engine_id, service_id, listen_host, listen_port, network),
  CONSTRAINT engine_port_reservations_new_engine_id_fkey FOREIGN KEY (engine_id) REFERENCES engines(id) ON DELETE CASCADE,
  CONSTRAINT engine_port_reservations_new_node_id_fkey FOREIGN KEY (node_id) REFERENCES nodes(id) ON DELETE CASCADE
);

CREATE TABLE engine_operations (
  task_id TEXT NOT NULL,
  engine_id TEXT NOT NULL,
  draft_version BIGINT NOT NULL,
  command_encrypted TEXT NOT NULL,
  request_json TEXT NOT NULL,
  public_snapshot TEXT NOT NULL,
  credential_encrypted TEXT NOT NULL,
  operation TEXT NOT NULL,
  revision BIGINT NOT NULL,
  active BIGINT DEFAULT 1 NOT NULL,
  requires_ss_outbound INTEGER DEFAULT 0 NOT NULL,
  requires_ss_inbound INTEGER DEFAULT 0 NOT NULL,
  requires_hysteria2 INTEGER DEFAULT 0 NOT NULL,
  requires_tuic INTEGER DEFAULT 0 NOT NULL,
  requires_certificate INTEGER DEFAULT 0 NOT NULL,
  requires_socks5 INTEGER DEFAULT 0 NOT NULL,
  requires_http INTEGER DEFAULT 0 NOT NULL,
  requires_realm_udp INTEGER DEFAULT 0 NOT NULL,
  requires_shared_users INTEGER DEFAULT 0 NOT NULL,
  requires_relay_admission INTEGER DEFAULT 0 NOT NULL,
  requires_singbox_users INTEGER DEFAULT 0 NOT NULL,
  CONSTRAINT engine_operations_active_check CHECK ((active IN ((0)::bigint, (1)::bigint))),
  CONSTRAINT engine_operations_public_snapshot_check CHECK (json_valid(public_snapshot)),
  CONSTRAINT engine_operations_requires_certificate_check CHECK ((requires_certificate IN (0, 1))),
  CONSTRAINT engine_operations_requires_http_check CHECK ((requires_http IN (0, 1))),
  CONSTRAINT engine_operations_requires_hysteria2_check CHECK ((requires_hysteria2 IN (0, 1))),
  CONSTRAINT engine_operations_requires_realm_udp_check CHECK ((requires_realm_udp IN (0, 1))),
  CONSTRAINT engine_operations_requires_relay_admission_check CHECK ((requires_relay_admission IN (0, 1))),
  CONSTRAINT engine_operations_requires_shared_users_check CHECK ((requires_shared_users IN (0, 1))),
  CONSTRAINT engine_operations_requires_singbox_users_check CHECK ((requires_singbox_users IN (0, 1))),
  CONSTRAINT engine_operations_requires_socks5_check CHECK ((requires_socks5 IN (0, 1))),
  CONSTRAINT engine_operations_requires_ss_inbound_check CHECK ((requires_ss_inbound IN (0, 1))),
  CONSTRAINT engine_operations_requires_ss_outbound_check CHECK ((requires_ss_outbound IN (0, 1))),
  CONSTRAINT engine_operations_requires_tuic_check CHECK ((requires_tuic IN (0, 1))),
  CONSTRAINT engine_operations_pkey PRIMARY KEY (task_id),
  CONSTRAINT engine_operations_engine_id_fkey FOREIGN KEY (engine_id) REFERENCES engines(id),
  CONSTRAINT engine_operations_task_id_fkey FOREIGN KEY (task_id) REFERENCES tasks(id) ON DELETE CASCADE
);

CREATE UNIQUE INDEX engine_operation_mutex ON engine_operations (engine_id) WHERE (active = 1);

CREATE TABLE engine_targets (
  engine_id TEXT NOT NULL,
  revision BIGINT NOT NULL,
  command_encrypted TEXT NOT NULL,
  public_snapshot TEXT NOT NULL,
  credential_encrypted TEXT NOT NULL,
  updated_by TEXT NOT NULL,
  sync_error TEXT DEFAULT '' NOT NULL,
  requires_ss_outbound INTEGER DEFAULT 0 NOT NULL,
  requires_ss_inbound INTEGER DEFAULT 0 NOT NULL,
  requires_hysteria2 INTEGER DEFAULT 0 NOT NULL,
  requires_tuic INTEGER DEFAULT 0 NOT NULL,
  requires_certificate INTEGER DEFAULT 0 NOT NULL,
  requires_socks5 INTEGER DEFAULT 0 NOT NULL,
  requires_http INTEGER DEFAULT 0 NOT NULL,
  requires_realm_udp INTEGER DEFAULT 0 NOT NULL,
  requires_shared_users INTEGER DEFAULT 0 NOT NULL,
  requires_relay_admission INTEGER DEFAULT 0 NOT NULL,
  requires_singbox_users INTEGER DEFAULT 0 NOT NULL,
  CONSTRAINT engine_targets_public_snapshot_check CHECK (json_valid(public_snapshot)),
  CONSTRAINT engine_targets_requires_certificate_check CHECK ((requires_certificate IN (0, 1))),
  CONSTRAINT engine_targets_requires_http_check CHECK ((requires_http IN (0, 1))),
  CONSTRAINT engine_targets_requires_hysteria2_check CHECK ((requires_hysteria2 IN (0, 1))),
  CONSTRAINT engine_targets_requires_realm_udp_check CHECK ((requires_realm_udp IN (0, 1))),
  CONSTRAINT engine_targets_requires_relay_admission_check CHECK ((requires_relay_admission IN (0, 1))),
  CONSTRAINT engine_targets_requires_shared_users_check CHECK ((requires_shared_users IN (0, 1))),
  CONSTRAINT engine_targets_requires_singbox_users_check CHECK ((requires_singbox_users IN (0, 1))),
  CONSTRAINT engine_targets_requires_socks5_check CHECK ((requires_socks5 IN (0, 1))),
  CONSTRAINT engine_targets_requires_ss_inbound_check CHECK ((requires_ss_inbound IN (0, 1))),
  CONSTRAINT engine_targets_requires_ss_outbound_check CHECK ((requires_ss_outbound IN (0, 1))),
  CONSTRAINT engine_targets_requires_tuic_check CHECK ((requires_tuic IN (0, 1))),
  CONSTRAINT engine_targets_revision_check CHECK ((revision > 0)),
  CONSTRAINT engine_targets_pkey PRIMARY KEY (engine_id),
  CONSTRAINT engine_targets_engine_id_fkey FOREIGN KEY (engine_id) REFERENCES engines(id) ON DELETE CASCADE,
  CONSTRAINT engine_targets_updated_by_fkey FOREIGN KEY (updated_by) REFERENCES users(id)
);

CREATE TABLE engine_recovery_metadata (
  engine_id TEXT NOT NULL,
  command_digest TEXT NOT NULL,
  snapshot_encrypted TEXT NOT NULL,
  CONSTRAINT engine_recovery_metadata_pkey PRIMARY KEY (engine_id)
);

CREATE TABLE config_revisions (
  id TEXT NOT NULL,
  node_id TEXT NOT NULL,
  resource_kind TEXT NOT NULL,
  resource_id TEXT NOT NULL,
  revision BIGINT NOT NULL,
  sha256 TEXT NOT NULL,
  desired_json TEXT NOT NULL,
  created_by TEXT,
  created_at TEXT NOT NULL,
  CONSTRAINT config_revisions_revision_check CHECK ((revision > 0)),
  CONSTRAINT config_revisions_node_id_resource_kind_resource_id_revision_key UNIQUE (node_id, resource_kind, resource_id, revision),
  CONSTRAINT config_revisions_pkey PRIMARY KEY (id),
  CONSTRAINT config_revisions_created_by_fkey FOREIGN KEY (created_by) REFERENCES users(id),
  CONSTRAINT config_revisions_node_id_fkey FOREIGN KEY (node_id) REFERENCES nodes(id) ON DELETE CASCADE
);

CREATE TABLE managed_engine_recoveries (
  task_id TEXT NOT NULL,
  snapshot_encrypted TEXT NOT NULL,
  recovered_engine_id TEXT DEFAULT '' NOT NULL,
  CONSTRAINT managed_engine_recoveries_pkey PRIMARY KEY (task_id),
  CONSTRAINT managed_engine_recoveries_task_id_fkey FOREIGN KEY (task_id) REFERENCES tasks(id) ON DELETE CASCADE
);

CREATE TABLE outbound_configs (
  id TEXT NOT NULL,
  name TEXT NOT NULL,
  version BIGINT NOT NULL,
  config_encrypted TEXT NOT NULL,
  created_at TEXT NOT NULL,
  CONSTRAINT outbound_configs_version_check CHECK ((version > 0)),
  CONSTRAINT outbound_configs_name_key UNIQUE (name),
  CONSTRAINT outbound_configs_pkey PRIMARY KEY (id)
);

CREATE TABLE protocol_presets (
  id TEXT NOT NULL,
  name TEXT NOT NULL,
  protocol TEXT NOT NULL,
  config_json TEXT NOT NULL,
  created_at TEXT NOT NULL,
  CONSTRAINT protocol_presets_config_json_check CHECK (json_valid(config_json)),
  CONSTRAINT protocol_presets_name_check CHECK (((length(name) >= 1) AND (length(name) <= 128))),
  CONSTRAINT protocol_presets_protocol_check CHECK ((protocol IN ('vless', 'shadowsocks', 'hysteria2', 'tuic', 'socks5', 'http'))),
  CONSTRAINT protocol_presets_name_key UNIQUE (name),
  CONSTRAINT protocol_presets_pkey PRIMARY KEY (id)
);
