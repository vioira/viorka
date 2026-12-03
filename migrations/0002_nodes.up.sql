CREATE TABLE nodes (
  engine_capable INTEGER NOT NULL DEFAULT 0 CHECK(engine_capable IN (0,1)),
  id TEXT NOT NULL PRIMARY KEY,
  name TEXT NOT NULL CHECK(length(name) BETWEEN 1 AND 128),
  kind TEXT NOT NULL CHECK(kind IN ('vps','nat')),
  state TEXT NOT NULL DEFAULT 'pending' CHECK(state IN ('pending','online','offline','disabled')),
  os TEXT,
  arch TEXT,
  agent_version TEXT,
  last_seen_at TEXT,
  enrollment_token_hash TEXT UNIQUE,
  enrollment_expires_at TEXT,
  enrollment_used_at TEXT,
  enrollment_revoked_at TEXT,
  created_by TEXT REFERENCES users(id),
  created_at TEXT NOT NULL,
  inventory_json TEXT CHECK (inventory_json IS NULL OR json_valid(inventory_json)),
  geo_country_code TEXT NOT NULL DEFAULT '' CHECK(geo_country_code='' OR (length(geo_country_code)=2 AND geo_country_code GLOB '[A-Z][A-Z]')),
  geo_subdivision TEXT NOT NULL DEFAULT '' CHECK(length(geo_subdivision)<=256),
  geo_city TEXT NOT NULL DEFAULT '' CHECK(length(geo_city)<=256),
  offline_alert_since TEXT,
  engine_recovery_capable INTEGER NOT NULL DEFAULT 0 CHECK(engine_recovery_capable IN (0,1)),
  origin_capable INTEGER NOT NULL DEFAULT -1 CHECK(origin_capable IN (-1,0,1)),
  origin_migration TEXT NOT NULL DEFAULT '' CHECK(origin_migration IN ('','pending','confirmed','upgrade_required')),
  outage_since TEXT,
  uptime_seconds REAL CHECK (uptime_seconds IS NULL OR (typeof(uptime_seconds)='real' AND uptime_seconds BETWEEN 0 AND 1e20)),
  uptime_sampled_at TEXT CHECK ((uptime_seconds IS NULL) = (uptime_sampled_at IS NULL)),
  price_minor INTEGER CHECK (price_minor IS NULL OR (typeof(price_minor)='integer' AND price_minor >= 0)),
  currency TEXT CHECK (currency IN ('CNY','USD','EUR','JPY') AND (price_minor IS NULL) = (currency IS NULL)),
  rental_expires_at TEXT,
  billing_revision INTEGER NOT NULL DEFAULT 1 CHECK (billing_revision >= 1),
  observed_cpu_cores INTEGER CHECK(observed_cpu_cores BETWEEN 1 AND 65536),
  agent_management_connected INTEGER NOT NULL DEFAULT 0 CHECK(agent_management_connected IN (0,1)),
  agent_update_capable INTEGER NOT NULL DEFAULT 0 CHECK(agent_update_capable IN (0,1)),
  agent_auto_update INTEGER NOT NULL DEFAULT 0 CHECK(agent_auto_update IN (0,1)),
  agent_update_last_target TEXT NOT NULL DEFAULT '',
  ss_outbound_capable INTEGER NOT NULL DEFAULT 0 CHECK(ss_outbound_capable IN (0,1)),
  relay_probe_capable INTEGER NOT NULL DEFAULT 0 CHECK(relay_probe_capable IN (0,1)),
  domain TEXT NOT NULL DEFAULT '' CHECK (length(domain) <= 253),
  agent_update_proxy TEXT NOT NULL DEFAULT '' CHECK(length(agent_update_proxy) <= 512),
  agent_update_delivery INTEGER NOT NULL DEFAULT 0 CHECK(agent_update_delivery IN (0,1)),
  ss_inbound_capable INTEGER NOT NULL DEFAULT 0 CHECK(ss_inbound_capable IN (0,1)),
  period_months INTEGER CHECK (period_months IN (1,3,6,12,24,36,48,60) AND (price_minor IS NULL) = (period_months IS NULL)),
  hysteria2_capable INTEGER NOT NULL DEFAULT 0 CHECK(hysteria2_capable IN (0,1)),
  tuic_capable INTEGER NOT NULL DEFAULT 0 CHECK(tuic_capable IN (0,1)),
  certificate_capable INTEGER NOT NULL DEFAULT 0 CHECK(certificate_capable IN (0,1)),
  socks5_capable INTEGER NOT NULL DEFAULT 0 CHECK(socks5_capable IN (0,1)),
  http_capable INTEGER NOT NULL DEFAULT 0 CHECK(http_capable IN (0,1)),
  realm_udp_capable INTEGER NOT NULL DEFAULT 0 CHECK(realm_udp_capable IN (0,1)),
  shared_users_capable INTEGER NOT NULL DEFAULT 0 CHECK(shared_users_capable IN (0,1)),
  relay_admission_capable INTEGER NOT NULL DEFAULT 0 CHECK(relay_admission_capable IN (0,1)),
  singbox_users_capable INTEGER NOT NULL DEFAULT 0 CHECK(singbox_users_capable IN (0,1))
);

CREATE INDEX nodes_alert_outage ON nodes(outage_since,id) WHERE state='offline' AND outage_since IS NOT NULL;

CREATE INDEX nodes_pending_offline_alert ON nodes(offline_alert_since,id) WHERE state='offline' AND offline_alert_since IS NOT NULL;

CREATE TABLE agent_credentials (
  id TEXT NOT NULL PRIMARY KEY,
  node_id TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
  public_key TEXT NOT NULL,
  status TEXT NOT NULL CHECK(status IN ('active','revoked')),
  created_at TEXT NOT NULL,
  revoked_at TEXT
);

CREATE INDEX idx_agent_credentials_node ON agent_credentials(node_id);

CREATE UNIQUE INDEX idx_agent_public_key ON agent_credentials(public_key);

CREATE TABLE agent_challenges (
  id TEXT NOT NULL PRIMARY KEY,
  node_id TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
  message TEXT NOT NULL,
  expires_at TEXT NOT NULL
);

CREATE INDEX idx_agent_challenges_expiry ON agent_challenges(expires_at);

CREATE TABLE agent_sessions (
  token_hash TEXT NOT NULL PRIMARY KEY,
  node_id TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
  expires_at TEXT NOT NULL,
  signed_origin TEXT NOT NULL DEFAULT ''
);

CREATE INDEX idx_agent_sessions_expiry ON agent_sessions(expires_at);

CREATE TABLE node_registration_tokens (
  id TEXT NOT NULL PRIMARY KEY,
  token_hash TEXT NOT NULL UNIQUE,
  token_encrypted TEXT NOT NULL,
  name TEXT NOT NULL CHECK(length(name) BETWEEN 1 AND 128),
  kind TEXT NOT NULL CHECK(kind IN ('vps','nat')),
  name_prefix TEXT NOT NULL CHECK(length(name_prefix)<=32),
  max_uses INTEGER NOT NULL CHECK(max_uses BETWEEN 1 AND 10000),
  used_count INTEGER NOT NULL DEFAULT 0 CHECK(used_count>=0 AND used_count<=max_uses),
  created_by TEXT NOT NULL REFERENCES users(id),
  created_at TEXT NOT NULL,
  expires_at TEXT NOT NULL,
  revoked_at TEXT
);

CREATE TABLE node_registrations (
  id TEXT NOT NULL PRIMARY KEY,
  token_id TEXT NOT NULL REFERENCES node_registration_tokens(id),
  public_key TEXT NOT NULL UNIQUE,
  node_id TEXT REFERENCES nodes(id) ON DELETE SET NULL,
  created_at TEXT NOT NULL,
  UNIQUE(token_id,public_key)
);

CREATE INDEX idx_node_registrations_token ON node_registrations(token_id,id);

CREATE TABLE port_allocations (
  id TEXT NOT NULL PRIMARY KEY,
  node_id TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
  public_host TEXT NOT NULL,
  public_port INTEGER NOT NULL CHECK(public_port BETWEEN 1 AND 65535),
  private_host TEXT NOT NULL,
  private_port INTEGER NOT NULL CHECK(private_port BETWEEN 1 AND 65535),
  transport TEXT NOT NULL CHECK(transport IN ('tcp','udp')),
  owner TEXT NOT NULL CHECK(owner IN ('provider','node','manual')),
  state TEXT NOT NULL DEFAULT 'assigned' CHECK(state IN ('assigned','active','inactive')),
  provider_name TEXT,
  note TEXT,
  created_at TEXT NOT NULL,
  UNIQUE(node_id,public_host,public_port,transport)
);
