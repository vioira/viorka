CREATE TABLE nodes (
  engine_capable BIGINT DEFAULT 0 NOT NULL,
  id TEXT NOT NULL,
  name TEXT NOT NULL,
  kind TEXT NOT NULL,
  state TEXT DEFAULT 'pending' NOT NULL,
  os TEXT,
  arch TEXT,
  agent_version TEXT,
  last_seen_at TEXT,
  enrollment_token_hash TEXT,
  enrollment_expires_at TEXT,
  enrollment_used_at TEXT,
  enrollment_revoked_at TEXT,
  created_by TEXT,
  created_at TEXT NOT NULL,
  inventory_json TEXT,
  geo_country_code TEXT DEFAULT '' NOT NULL,
  geo_subdivision TEXT DEFAULT '' NOT NULL,
  geo_city TEXT DEFAULT '' NOT NULL,
  engine_recovery_capable INTEGER DEFAULT 0 NOT NULL,
  offline_alert_since TEXT,
  origin_capable INTEGER DEFAULT -1 NOT NULL,
  origin_migration TEXT DEFAULT '' NOT NULL,
  outage_since TEXT,
  uptime_seconds DOUBLE PRECISION,
  uptime_sampled_at TEXT,
  price_minor BIGINT,
  currency TEXT,
  rental_expires_at TEXT,
  billing_revision BIGINT DEFAULT 1 NOT NULL,
  observed_cpu_cores INTEGER,
  agent_management_connected INTEGER DEFAULT 0 NOT NULL,
  agent_update_capable INTEGER DEFAULT 0 NOT NULL,
  agent_auto_update INTEGER DEFAULT 0 NOT NULL,
  agent_update_last_target TEXT DEFAULT '' NOT NULL,
  ss_outbound_capable INTEGER DEFAULT 0 NOT NULL,
  relay_probe_capable INTEGER DEFAULT 0 NOT NULL,
  domain TEXT DEFAULT '' NOT NULL,
  agent_update_proxy TEXT DEFAULT '' NOT NULL,
  agent_update_delivery INTEGER DEFAULT 0 NOT NULL,
  ss_inbound_capable INTEGER DEFAULT 0 NOT NULL,
  period_months BIGINT,
  hysteria2_capable INTEGER DEFAULT 0 NOT NULL,
  tuic_capable INTEGER DEFAULT 0 NOT NULL,
  certificate_capable INTEGER DEFAULT 0 NOT NULL,
  socks5_capable INTEGER DEFAULT 0 NOT NULL,
  http_capable INTEGER DEFAULT 0 NOT NULL,
  realm_udp_capable INTEGER DEFAULT 0 NOT NULL,
  shared_users_capable INTEGER DEFAULT 0 NOT NULL,
  relay_admission_capable INTEGER DEFAULT 0 NOT NULL,
  singbox_users_capable INTEGER DEFAULT 0 NOT NULL,
  CONSTRAINT nodes_agent_auto_update_check CHECK ((agent_auto_update IN (0, 1))),
  CONSTRAINT nodes_agent_management_connected_check CHECK ((agent_management_connected IN (0, 1))),
  CONSTRAINT nodes_agent_update_capable_check CHECK ((agent_update_capable IN (0, 1))),
  CONSTRAINT nodes_agent_update_delivery_check CHECK ((agent_update_delivery IN (0, 1))),
  CONSTRAINT nodes_agent_update_proxy_check CHECK ((length(agent_update_proxy) <= 512)),
  CONSTRAINT nodes_billing_period_check CHECK (((period_months IN ((1)::bigint, (3)::bigint, (6)::bigint, (12)::bigint, (24)::bigint, (36)::bigint, (48)::bigint, (60)::bigint)) AND ((price_minor IS NULL) = (period_months IS NULL)))),
  CONSTRAINT nodes_billing_revision_check CHECK ((billing_revision >= 1)),
  CONSTRAINT nodes_certificate_capable_check CHECK ((certificate_capable IN (0, 1))),
  CONSTRAINT nodes_check CHECK (((uptime_seconds IS NULL) = (uptime_sampled_at IS NULL))),
  CONSTRAINT nodes_check1 CHECK (((currency IN ('CNY', 'USD', 'EUR', 'JPY')) AND ((price_minor IS NULL) = (currency IS NULL)))),
  CONSTRAINT nodes_domain_check CHECK ((length(domain) <= 253)),
  CONSTRAINT nodes_engine_capable_check CHECK ((engine_capable IN ((0)::bigint, (1)::bigint))),
  CONSTRAINT nodes_engine_recovery_capable_check CHECK ((engine_recovery_capable IN (0, 1))),
  CONSTRAINT nodes_geo_city_check CHECK ((length(geo_city) <= 256)),
  CONSTRAINT nodes_geo_country_code_check CHECK (((geo_country_code = '') OR ((length(geo_country_code) = 2) AND (geo_country_code ~ '^[A-Z]{2}$')))),
  CONSTRAINT nodes_geo_subdivision_check CHECK ((length(geo_subdivision) <= 256)),
  CONSTRAINT nodes_http_capable_check CHECK ((http_capable IN (0, 1))),
  CONSTRAINT nodes_hysteria2_capable_check CHECK ((hysteria2_capable IN (0, 1))),
  CONSTRAINT nodes_inventory_json_check CHECK (((inventory_json IS NULL) OR json_valid(inventory_json))),
  CONSTRAINT nodes_kind_check CHECK ((kind IN ('vps', 'nat'))),
  CONSTRAINT nodes_name_check CHECK (((length(name) >= 1) AND (length(name) <= 128))),
  CONSTRAINT nodes_observed_cpu_cores_check CHECK (((observed_cpu_cores >= 1) AND (observed_cpu_cores <= 65536))),
  CONSTRAINT nodes_origin_capable_check CHECK ((origin_capable IN (-1, 0, 1))),
  CONSTRAINT nodes_origin_migration_check CHECK ((origin_migration IN ('', 'pending', 'confirmed', 'upgrade_required'))),
  CONSTRAINT nodes_price_minor_check CHECK ((price_minor >= 0)),
  CONSTRAINT nodes_realm_udp_capable_check CHECK ((realm_udp_capable IN (0, 1))),
  CONSTRAINT nodes_relay_admission_capable_check CHECK ((relay_admission_capable IN (0, 1))),
  CONSTRAINT nodes_relay_probe_capable_check CHECK ((relay_probe_capable IN (0, 1))),
  CONSTRAINT nodes_shared_users_capable_check CHECK ((shared_users_capable IN (0, 1))),
  CONSTRAINT nodes_singbox_users_capable_check CHECK ((singbox_users_capable IN (0, 1))),
  CONSTRAINT nodes_socks5_capable_check CHECK ((socks5_capable IN (0, 1))),
  CONSTRAINT nodes_ss_inbound_capable_check CHECK ((ss_inbound_capable IN (0, 1))),
  CONSTRAINT nodes_ss_outbound_capable_check CHECK ((ss_outbound_capable IN (0, 1))),
  CONSTRAINT nodes_state_check CHECK ((state IN ('pending', 'online', 'offline', 'disabled'))),
  CONSTRAINT nodes_tuic_capable_check CHECK ((tuic_capable IN (0, 1))),
  CONSTRAINT nodes_uptime_seconds_check CHECK (((uptime_seconds >= (0)::double precision) AND (uptime_seconds <= ('100000000000000000000'::numeric)::double precision))),
  CONSTRAINT nodes_enrollment_token_hash_key UNIQUE (enrollment_token_hash),
  CONSTRAINT nodes_pkey PRIMARY KEY (id),
  CONSTRAINT nodes_created_by_fkey FOREIGN KEY (created_by) REFERENCES users(id)
);

CREATE INDEX nodes_alert_outage ON nodes (outage_since, id) WHERE ((state = 'offline') AND (outage_since IS NOT NULL));

CREATE INDEX nodes_pending_offline_alert ON nodes (offline_alert_since, id) WHERE ((state = 'offline') AND (offline_alert_since IS NOT NULL));

CREATE TABLE agent_credentials (
  id TEXT NOT NULL,
  node_id TEXT NOT NULL,
  public_key TEXT NOT NULL,
  status TEXT NOT NULL,
  created_at TEXT NOT NULL,
  revoked_at TEXT,
  CONSTRAINT agent_credentials_status_check CHECK ((status IN ('active', 'revoked'))),
  CONSTRAINT agent_credentials_pkey PRIMARY KEY (id),
  CONSTRAINT agent_credentials_node_id_fkey FOREIGN KEY (node_id) REFERENCES nodes(id) ON DELETE CASCADE
);

CREATE INDEX idx_agent_credentials_node ON agent_credentials (node_id);

CREATE UNIQUE INDEX idx_agent_public_key ON agent_credentials (public_key);

CREATE TABLE agent_challenges (
  id TEXT NOT NULL,
  node_id TEXT NOT NULL,
  message TEXT NOT NULL,
  expires_at TEXT NOT NULL,
  CONSTRAINT agent_challenges_pkey PRIMARY KEY (id),
  CONSTRAINT agent_challenges_node_id_fkey FOREIGN KEY (node_id) REFERENCES nodes(id) ON DELETE CASCADE
);

CREATE INDEX idx_agent_challenges_expiry ON agent_challenges (expires_at);

CREATE TABLE agent_sessions (
  token_hash TEXT NOT NULL,
  node_id TEXT NOT NULL,
  expires_at TEXT NOT NULL,
  signed_origin TEXT DEFAULT '' NOT NULL,
  CONSTRAINT agent_sessions_pkey PRIMARY KEY (token_hash),
  CONSTRAINT agent_sessions_node_id_fkey FOREIGN KEY (node_id) REFERENCES nodes(id) ON DELETE CASCADE
);

CREATE INDEX idx_agent_sessions_expiry ON agent_sessions (expires_at);

CREATE TABLE node_registration_tokens (
  id TEXT NOT NULL,
  token_hash TEXT NOT NULL,
  token_encrypted TEXT NOT NULL,
  name TEXT NOT NULL,
  kind TEXT NOT NULL,
  name_prefix TEXT NOT NULL,
  max_uses BIGINT NOT NULL,
  used_count BIGINT DEFAULT 0 NOT NULL,
  created_by TEXT NOT NULL,
  created_at TEXT NOT NULL,
  expires_at TEXT NOT NULL,
  revoked_at TEXT,
  CONSTRAINT node_registration_tokens_check CHECK (((used_count >= 0) AND (used_count <= max_uses))),
  CONSTRAINT node_registration_tokens_kind_check CHECK ((kind IN ('vps', 'nat'))),
  CONSTRAINT node_registration_tokens_max_uses_check CHECK (((max_uses >= 1) AND (max_uses <= 10000))),
  CONSTRAINT node_registration_tokens_name_check CHECK (((length(name) >= 1) AND (length(name) <= 128))),
  CONSTRAINT node_registration_tokens_name_prefix_check CHECK ((length(name_prefix) <= 32)),
  CONSTRAINT node_registration_tokens_pkey PRIMARY KEY (id),
  CONSTRAINT node_registration_tokens_token_hash_key UNIQUE (token_hash),
  CONSTRAINT node_registration_tokens_created_by_fkey FOREIGN KEY (created_by) REFERENCES users(id)
);

CREATE TABLE node_registrations (
  id TEXT NOT NULL,
  token_id TEXT NOT NULL,
  public_key TEXT NOT NULL,
  node_id TEXT,
  created_at TEXT NOT NULL,
  CONSTRAINT node_registrations_pkey PRIMARY KEY (id),
  CONSTRAINT node_registrations_public_key_key UNIQUE (public_key),
  CONSTRAINT node_registrations_token_id_public_key_key UNIQUE (token_id, public_key),
  CONSTRAINT node_registrations_node_id_fkey FOREIGN KEY (node_id) REFERENCES nodes(id) ON DELETE SET NULL,
  CONSTRAINT node_registrations_token_id_fkey FOREIGN KEY (token_id) REFERENCES node_registration_tokens(id)
);

CREATE INDEX idx_node_registrations_token ON node_registrations (token_id, id);

CREATE TABLE port_allocations (
  id TEXT NOT NULL,
  node_id TEXT NOT NULL,
  public_host TEXT NOT NULL,
  public_port BIGINT NOT NULL,
  private_host TEXT NOT NULL,
  private_port BIGINT NOT NULL,
  transport TEXT NOT NULL,
  owner TEXT NOT NULL,
  state TEXT DEFAULT 'assigned' NOT NULL,
  provider_name TEXT,
  note TEXT,
  created_at TEXT NOT NULL,
  CONSTRAINT port_allocations_owner_check CHECK ((owner IN ('provider', 'node', 'manual'))),
  CONSTRAINT port_allocations_private_port_check CHECK (((private_port >= 1) AND (private_port <= 65535))),
  CONSTRAINT port_allocations_public_port_check CHECK (((public_port >= 1) AND (public_port <= 65535))),
  CONSTRAINT port_allocations_state_check CHECK ((state IN ('assigned', 'active', 'inactive'))),
  CONSTRAINT port_allocations_transport_check CHECK ((transport IN ('tcp', 'udp'))),
  CONSTRAINT port_allocations_node_id_public_host_public_port_transport_key UNIQUE (node_id, public_host, public_port, transport),
  CONSTRAINT port_allocations_pkey PRIMARY KEY (id),
  CONSTRAINT port_allocations_node_id_fkey FOREIGN KEY (node_id) REFERENCES nodes(id) ON DELETE CASCADE
);
