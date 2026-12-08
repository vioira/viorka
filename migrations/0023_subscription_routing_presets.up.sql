-- Offer additional configurations without changing any active subscription rule.
WITH RECURSIVE
clash_rules(body) AS (VALUES ('mode: rule
proxies: {{proxies}}
proxy-groups:
  - name: 节点选择
    type: url-test
    proxies: {{proxy_names}}
    url: https://www.gstatic.com/generate_204
    interval: 300
    tolerance: 50
rules:
  - DOMAIN,localhost,DIRECT
  - DOMAIN-SUFFIX,local,DIRECT
  - DOMAIN-SUFFIX,lan,DIRECT
  - DOMAIN-SUFFIX,home.arpa,DIRECT
  - IP-CIDR,127.0.0.0/8,DIRECT,no-resolve
  - IP-CIDR,10.0.0.0/8,DIRECT,no-resolve
  - IP-CIDR,172.16.0.0/12,DIRECT,no-resolve
  - IP-CIDR,192.168.0.0/16,DIRECT,no-resolve
  - IP-CIDR,169.254.0.0/16,DIRECT,no-resolve
  - IP-CIDR6,::1/128,DIRECT,no-resolve
  - IP-CIDR6,fc00::/7,DIRECT,no-resolve
  - IP-CIDR6,fe80::/10,DIRECT,no-resolve
  - MATCH,节点选择
')),
presets(format, label, body) AS (
  SELECT 'mihomo', 'Mihomo 自动测速分流', 'mixed-port: {{port}}
allow-lan: false
bind-address: 127.0.0.1
' || body FROM clash_rules
  UNION ALL SELECT 'stash', 'Stash 自动测速分流', body FROM clash_rules
  UNION ALL SELECT 'sing-box', 'sing-box 自动测速分流', '{
  "log": {"level": "warn"},
  "dns": {"servers": [{"type": "local", "tag": "system-dns"}], "final": "system-dns"},
  "inbounds": [{"type": "tun", "tag": "tun-in", "address": ["172.19.0.1/30", "fdfe:dcba:9876::1/126"], "auto_route": true}],
  "outbounds": [
    {"type": "urltest", "tag": "节点选择", "outbounds": {{proxy_names}}, "url": "https://www.gstatic.com/generate_204", "interval": "5m", "tolerance": 50},
    {"type": "direct", "tag": "direct"},
    {{proxies}}
  ],
  "route": {
    "auto_detect_interface": true,
    "default_domain_resolver": "system-dns",
    "rules": [
      {"domain": ["localhost"], "action": "route", "outbound": "direct"},
      {"domain_suffix": ["local", "lan", "home.arpa"], "action": "route", "outbound": "direct"},
      {"ip_is_private": true, "action": "route", "outbound": "direct"}
    ],
    "final": "节点选择"
  }
}
'
),
-- A user may already own the display name. Preserve their template and links.
names(format, label, name, suffix) AS (
  SELECT format, label, label, 1 FROM presets
  UNION ALL
  SELECT format, label, label || ' (' || (suffix + 1) || ')', suffix + 1
  FROM names WHERE EXISTS (SELECT 1 FROM subscription_templates t WHERE t.name=names.name)
)
INSERT INTO subscription_templates (id, name, format, body, replacements_json, builtin)
SELECT p.format || '-url-test', n.name, p.format, p.body, '[]', 1
FROM presets p JOIN names n ON n.format=p.format
WHERE NOT EXISTS (SELECT 1 FROM subscription_templates t WHERE t.name=n.name);
