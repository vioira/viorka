CREATE TABLE subscription_templates (
  id TEXT NOT NULL,
  name TEXT NOT NULL,
  format TEXT NOT NULL,
  body TEXT NOT NULL,
  replacements_json TEXT NOT NULL,
  script TEXT DEFAULT '' NOT NULL,
  version BIGINT DEFAULT 1 NOT NULL,
  builtin BIGINT DEFAULT 0 NOT NULL,
  CONSTRAINT subscription_templates_body_check CHECK (((length(body) >= 1) AND (length(body) <= 131072))),
  CONSTRAINT subscription_templates_builtin_check CHECK ((builtin IN ((0)::bigint, (1)::bigint))),
  CONSTRAINT subscription_templates_format_check CHECK ((format IN ('mihomo', 'sing-box', 'loon', 'shadowrocket', 'quantumult-x', 'surge', 'stash', 'generic'))),
  CONSTRAINT subscription_templates_name_check CHECK (((length(name) >= 1) AND (length(name) <= 128))),
  CONSTRAINT subscription_templates_replacements_json_check CHECK ((json_valid(replacements_json) AND (json_type(replacements_json) = 'array') AND (json_array_length(replacements_json) <= 32))),
  CONSTRAINT subscription_templates_script_check CHECK ((length(script) <= 16384)),
  CONSTRAINT subscription_templates_version_check CHECK ((version > 0)),
  CONSTRAINT subscription_templates_name_key UNIQUE (name),
  CONSTRAINT subscription_templates_pkey PRIMARY KEY (id)
);

INSERT INTO subscription_templates (id, name, format, body, replacements_json, script, version, builtin) VALUES
  ('mihomo', 'Mihomo 默认模板', 'mihomo', 'mixed-port: {{port}}
allow-lan: false
bind-address: 127.0.0.1
mode: rule
ipv6: true
dns:
  enable: false
proxies: {{proxies}}
proxy-groups:
  - name: 节点选择
    type: select
    proxies: {{proxy_choices}}
rules:
  - IP-CIDR,127.0.0.0/8,DIRECT,no-resolve
  - IP-CIDR,10.0.0.0/8,DIRECT,no-resolve
  - IP-CIDR,172.16.0.0/12,DIRECT,no-resolve
  - IP-CIDR,192.168.0.0/16,DIRECT,no-resolve
  - IP-CIDR,169.254.0.0/16,DIRECT,no-resolve
  - IP-CIDR6,::1/128,DIRECT,no-resolve
  - IP-CIDR6,fc00::/7,DIRECT,no-resolve
  - IP-CIDR6,fe80::/10,DIRECT,no-resolve
  - MATCH,节点选择
', '[]', '', 1, 1),
  ('sing-box', 'sing-box 默认模板', 'sing-box', '{
  "log": {"level": "warn"},
  "dns": {"servers": [{"type": "local", "tag": "system-dns"}], "final": "system-dns"},
  "inbounds": [{"type": "tun", "tag": "tun-in", "address": ["172.19.0.1/30", "fdfe:dcba:9876::1/126"], "auto_route": true}],
  "outbounds": [
    {"type": "selector", "tag": "节点选择", "outbounds": {{proxy_choices}}, "default": {{default_proxy}}},
    {"type": "direct", "tag": "direct"},
    {{proxies}}
  ],
  "route": {
    "auto_detect_interface": true,
    "default_domain_resolver": "system-dns",
    "rules": [{"ip_is_private": true, "action": "route", "outbound": "direct"}],
    "final": "节点选择"
  }
}
', '[]', '', 1, 1),
  ('loon', 'Loon 默认模板', 'loon', '[General]
dns-server = system
udp-fallback-mode = REJECT

[Proxy]
{{proxies}}
[Proxy Group]
节点选择 = select, {{proxy_choices}}

[Rule]
IP-CIDR,127.0.0.0/8,DIRECT,no-resolve
IP-CIDR,10.0.0.0/8,DIRECT,no-resolve
IP-CIDR,172.16.0.0/12,DIRECT,no-resolve
IP-CIDR,192.168.0.0/16,DIRECT,no-resolve
IP-CIDR,169.254.0.0/16,DIRECT,no-resolve
IP-CIDR6,::1/128,DIRECT,no-resolve
IP-CIDR6,fc00::/7,DIRECT,no-resolve
IP-CIDR6,fe80::/10,DIRECT,no-resolve
FINAL,节点选择
', '[{"pattern": "(tls-profile=|fp=)chrome([,\\r\\n]|$)", "replacement": "${1}chrome147${2}", "parameter": "support-x25519mlkem768", "value": "true"}]', '', 1, 1),
  ('shadowrocket', 'Shadowrocket 默认模板', 'shadowrocket', '{{proxies}}', '[]', '', 1, 1),
  ('quantumult-x', 'Quantumult X 默认模板', 'quantumult-x', '{{proxies}}', '[]', '', 1, 1),
  ('surge', 'Surge 默认模板', 'surge', '{{proxies}}', '[]', '', 1, 1),
  ('stash', 'Stash 默认模板', 'stash', 'mode: rule
proxies: {{proxies}}
proxy-groups:
  - name: 节点选择
    type: select
    proxies: {{proxy_choices}}
rules:
  - IP-CIDR,127.0.0.0/8,DIRECT,no-resolve
  - IP-CIDR,10.0.0.0/8,DIRECT,no-resolve
  - IP-CIDR,172.16.0.0/12,DIRECT,no-resolve
  - IP-CIDR,192.168.0.0/16,DIRECT,no-resolve
  - IP-CIDR,169.254.0.0/16,DIRECT,no-resolve
  - IP-CIDR6,::1/128,DIRECT,no-resolve
  - IP-CIDR6,fc00::/7,DIRECT,no-resolve
  - IP-CIDR6,fe80::/10,DIRECT,no-resolve
  - MATCH,节点选择
', '[]', '', 1, 1),
  ('generic', '通用 默认模板', 'generic', '{{proxies}}', '[]', '', 1, 1);

CREATE TABLE subscription_template_history (
  template_id TEXT NOT NULL,
  version BIGINT NOT NULL,
  name TEXT NOT NULL,
  body TEXT NOT NULL,
  replacements_json TEXT NOT NULL,
  script TEXT NOT NULL,
  archived_at TEXT NOT NULL,
  CONSTRAINT subscription_template_history_body_check CHECK (((length(body) >= 1) AND (length(body) <= 131072))),
  CONSTRAINT subscription_template_history_name_check CHECK (((length(name) >= 1) AND (length(name) <= 128))),
  CONSTRAINT subscription_template_history_replacements_json_check CHECK ((json_valid(replacements_json) AND (json_type(replacements_json) = 'array') AND (json_array_length(replacements_json) <= 32))),
  CONSTRAINT subscription_template_history_script_check CHECK ((length(script) <= 16384)),
  CONSTRAINT subscription_template_history_version_check CHECK ((version > 0)),
  CONSTRAINT subscription_template_history_pkey PRIMARY KEY (template_id, version),
  CONSTRAINT subscription_template_history_template_id_fkey FOREIGN KEY (template_id) REFERENCES subscription_templates(id) ON DELETE CASCADE
);

CREATE TABLE subscription_rules (
  id TEXT NOT NULL,
  name TEXT NOT NULL,
  template_id TEXT NOT NULL,
  conditions_json TEXT NOT NULL,
  "position" BIGINT NOT NULL,
  version BIGINT DEFAULT 1 NOT NULL,
  enabled BIGINT NOT NULL,
  CONSTRAINT subscription_rules_conditions_json_check CHECK ((json_valid(conditions_json) AND (json_type(conditions_json) = 'array') AND (json_array_length(conditions_json) <= 32))),
  CONSTRAINT subscription_rules_enabled_check CHECK ((enabled IN ((0)::bigint, (1)::bigint))),
  CONSTRAINT subscription_rules_name_check CHECK (((length(name) >= 1) AND (length(name) <= 128))),
  CONSTRAINT subscription_rules_position_check CHECK ((("position" >= 0) AND ("position" <= 10000))),
  CONSTRAINT subscription_rules_version_check CHECK ((version > 0)),
  CONSTRAINT subscription_rules_name_key UNIQUE (name),
  CONSTRAINT subscription_rules_pkey PRIMARY KEY (id),
  CONSTRAINT subscription_rules_template_id_fkey FOREIGN KEY (template_id) REFERENCES subscription_templates(id) ON DELETE RESTRICT
);

INSERT INTO subscription_rules (id, name, template_id, conditions_json, position, version, enabled) VALUES
  ('mihomo', 'mihomo', 'mihomo', '[{"kind":"contains","pattern":"clash.meta"},{"kind":"contains","pattern":"clash-verge"}]', 100, 1, 1),
  ('sing-box', 'sing-box', 'sing-box', '[{"kind":"contains","pattern":"sing-box"}]', 200, 1, 1),
  ('loon', 'loon', 'loon', '[{"kind":"regex","pattern":"^Loon(/[^[:space:]]+)?([[:space:]]|$)"}]', 300, 1, 1),
  ('shadowrocket', 'Shadowrocket', 'shadowrocket', '[{"kind":"contains","pattern":"Shadowrocket"}]', 400, 1, 1),
  ('quantumult-x', 'Quantumult X', 'quantumult-x', '[{"kind":"contains","pattern":"Quantumult X"},{"kind":"contains","pattern":"Quantumult%20X"},{"kind":"contains","pattern":"QuantumultX"}]', 500, 1, 1),
  ('surge', 'Surge', 'surge', '[{"kind":"contains","pattern":"Surge"}]', 600, 1, 1),
  ('stash', 'Stash', 'stash', '[{"kind":"contains","pattern":"Stash"}]', 700, 1, 1),
  ('generic', '通用', 'generic', '[{"kind":"regex","pattern":".*"}]', 10000, 1, 1);

CREATE TABLE subscriptions (
  id TEXT NOT NULL,
  user_id TEXT NOT NULL,
  owner_id TEXT NOT NULL,
  name TEXT NOT NULL,
  token_hash TEXT,
  mihomo_port BIGINT NOT NULL,
  version BIGINT DEFAULT 1 NOT NULL,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  token_encrypted TEXT DEFAULT '' NOT NULL,
  CONSTRAINT subscriptions_mihomo_port_check CHECK (((mihomo_port >= 1) AND (mihomo_port <= 65535))),
  CONSTRAINT subscriptions_name_check CHECK (((length(name) >= 1) AND (length(name) <= 128))),
  CONSTRAINT subscriptions_version_check CHECK ((version > 0)),
  CONSTRAINT subscriptions_pkey PRIMARY KEY (id),
  CONSTRAINT subscriptions_token_hash_key UNIQUE (token_hash),
  CONSTRAINT subscriptions_owner_id_fkey FOREIGN KEY (owner_id) REFERENCES users(id),
  CONSTRAINT subscriptions_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE,
  UNIQUE (user_id),
  CHECK ((token_hash IS NULL AND token_encrypted = '') OR (token_hash IS NOT NULL AND length(token_hash) = 64 AND token_encrypted <> ''))
);

CREATE INDEX subscriptions_owner_id ON subscriptions (owner_id, id);

CREATE TABLE subscription_rule_links (
  subscription_id TEXT NOT NULL,
  rule_id TEXT NOT NULL,
  CONSTRAINT subscription_rule_links_pkey PRIMARY KEY (subscription_id, rule_id),
  CONSTRAINT subscription_rule_links_rule_id_fkey FOREIGN KEY (rule_id) REFERENCES subscription_rules(id) ON DELETE RESTRICT,
  CONSTRAINT subscription_rule_links_subscription_id_fkey FOREIGN KEY (subscription_id) REFERENCES subscriptions(id) ON DELETE CASCADE
);

CREATE INDEX subscription_rule_links_rule ON subscription_rule_links (rule_id, subscription_id);

CREATE TABLE subscription_service_links (
  subscription_id TEXT NOT NULL,
  node_id TEXT NOT NULL,
  engine_id TEXT NOT NULL,
  service_id TEXT NOT NULL,
  "position" BIGINT NOT NULL,
  invalidated BIGINT DEFAULT 0 NOT NULL,
  assigned_at TEXT NOT NULL,
  CONSTRAINT subscription_service_links_invalidated_check CHECK ((invalidated IN ((0)::bigint, (1)::bigint))),
  CONSTRAINT subscription_service_links_position_check CHECK (("position" >= 0)),
  CONSTRAINT subscription_service_links_pkey PRIMARY KEY (subscription_id, node_id, engine_id, service_id),
  CONSTRAINT subscription_service_links_subscription_id_position_key UNIQUE (subscription_id, "position"),
  CONSTRAINT subscription_service_links_subscription_id_fkey FOREIGN KEY (subscription_id) REFERENCES subscriptions(id) ON DELETE CASCADE
);

CREATE INDEX subscription_service_links_engine ON subscription_service_links (node_id, engine_id, service_id);

CREATE TABLE subscription_accesses (
  id BIGINT GENERATED BY DEFAULT AS IDENTITY,
  subscription_id TEXT NOT NULL,
  at TEXT NOT NULL,
  user_agent TEXT NOT NULL,
  rule_id TEXT NOT NULL,
  format TEXT NOT NULL,
  result TEXT NOT NULL,
  CONSTRAINT subscription_accesses_result_check CHECK ((result IN ('ok', 'unrecognized', 'no_services', 'forbidden', 'unavailable'))),
  CONSTRAINT subscription_accesses_user_agent_check CHECK ((length(user_agent) <= 1024)),
  CONSTRAINT subscription_accesses_pkey PRIMARY KEY (id),
  CONSTRAINT subscription_accesses_subscription_id_fkey FOREIGN KEY (subscription_id) REFERENCES subscriptions(id) ON DELETE CASCADE
);

CREATE INDEX subscription_accesses_recent ON subscription_accesses (subscription_id, id DESC);

CREATE TABLE subscription_restore_engines (
  engine_id TEXT NOT NULL,
  restored_at TEXT NOT NULL,
  state TEXT NOT NULL,
  task_id TEXT DEFAULT '' NOT NULL,
  requested_by TEXT DEFAULT '' NOT NULL,
  observed_encrypted TEXT DEFAULT '' NOT NULL,
  observed_revision BIGINT DEFAULT 0 NOT NULL,
  draft_needs_review BIGINT DEFAULT 0 NOT NULL,
  reason TEXT DEFAULT 'restore' NOT NULL,
  CONSTRAINT subscription_restore_engines_draft_needs_review_check CHECK ((draft_needs_review IN ((0)::bigint, (1)::bigint))),
  CONSTRAINT subscription_restore_engines_observed_revision_check CHECK ((observed_revision >= 0)),
  CONSTRAINT subscription_restore_engines_reason_check CHECK ((reason IN ('restore', 'reenrollment', 'restore_reenrollment'))),
  CONSTRAINT subscription_restore_engines_state_check CHECK ((state IN ('pending', 'matched', 'mismatch'))),
  CONSTRAINT subscription_restore_engines_pkey PRIMARY KEY (engine_id),
  CONSTRAINT subscription_restore_engines_engine_id_fkey FOREIGN KEY (engine_id) REFERENCES engines(id) ON DELETE CASCADE
);

CREATE TABLE subscription_restore_endpoints (
  engine_id TEXT NOT NULL,
  service_id TEXT NOT NULL,
  public_host TEXT NOT NULL,
  public_port BIGINT NOT NULL,
  confirmed_at TEXT NOT NULL,
  CONSTRAINT subscription_restore_endpoints_public_port_check CHECK (((public_port >= 1) AND (public_port <= 65535))),
  CONSTRAINT subscription_restore_endpoints_pkey PRIMARY KEY (engine_id, service_id),
  CONSTRAINT subscription_restore_endpoints_engine_id_fkey FOREIGN KEY (engine_id) REFERENCES subscription_restore_engines(engine_id) ON DELETE CASCADE
);
