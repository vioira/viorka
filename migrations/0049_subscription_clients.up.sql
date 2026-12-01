-- Keep foreign keys active while replacing the format CHECK constraint.
ALTER TABLE subscription_templates RENAME TO subscription_templates_old;
ALTER TABLE subscription_template_history RENAME TO subscription_template_history_old;
ALTER TABLE subscription_rules RENAME TO subscription_rules_old;
ALTER TABLE subscription_rule_links RENAME TO subscription_rule_links_old;

CREATE TABLE subscription_templates (
 id TEXT PRIMARY KEY,
 name TEXT NOT NULL UNIQUE CHECK(length(name) BETWEEN 1 AND 128),
 format TEXT NOT NULL CHECK(format IN ('mihomo','sing-box','loon','shadowrocket','quantumult-x','surge','stash','generic')),
 body TEXT NOT NULL CHECK(length(body) BETWEEN 1 AND 131072),
 replacements_json TEXT NOT NULL CHECK(json_valid(replacements_json) AND json_type(replacements_json)='array' AND json_array_length(replacements_json)<=32),
 script TEXT NOT NULL DEFAULT '' CHECK(length(script)<=16384),
 version INTEGER NOT NULL DEFAULT 1 CHECK(version>0),
 builtin INTEGER NOT NULL DEFAULT 0 CHECK(builtin IN (0,1))
);
INSERT INTO subscription_templates SELECT * FROM subscription_templates_old;

CREATE TABLE subscription_template_history (
 template_id TEXT NOT NULL REFERENCES subscription_templates(id) ON DELETE CASCADE,
 version INTEGER NOT NULL CHECK(version > 0),
 name TEXT NOT NULL CHECK(length(name) BETWEEN 1 AND 128),
 body TEXT NOT NULL CHECK(length(body) BETWEEN 1 AND 131072),
 replacements_json TEXT NOT NULL CHECK(json_valid(replacements_json) AND json_type(replacements_json)='array' AND json_array_length(replacements_json)<=32),
 script TEXT NOT NULL CHECK(length(script)<=16384),
 archived_at TEXT NOT NULL,
 PRIMARY KEY(template_id, version)
);
INSERT INTO subscription_template_history SELECT * FROM subscription_template_history_old;

CREATE TABLE subscription_rules (
 id TEXT PRIMARY KEY,
 name TEXT NOT NULL UNIQUE CHECK(length(name) BETWEEN 1 AND 128),
 template_id TEXT NOT NULL REFERENCES subscription_templates(id) ON DELETE RESTRICT,
 conditions_json TEXT NOT NULL CHECK(json_valid(conditions_json) AND json_type(conditions_json)='array' AND json_array_length(conditions_json)<=32),
 position INTEGER NOT NULL CHECK(position BETWEEN 0 AND 10000),
 version INTEGER NOT NULL DEFAULT 1 CHECK(version>0),
 enabled INTEGER NOT NULL CHECK(enabled IN (0,1))
);
INSERT INTO subscription_rules SELECT * FROM subscription_rules_old;

CREATE TABLE subscription_rule_links (
 subscription_id TEXT NOT NULL REFERENCES subscriptions(id) ON DELETE CASCADE,
 rule_id TEXT NOT NULL REFERENCES subscription_rules(id) ON DELETE RESTRICT,
 PRIMARY KEY(subscription_id,rule_id)
);
INSERT INTO subscription_rule_links SELECT * FROM subscription_rule_links_old;

DROP TABLE subscription_rule_links_old;
DROP TABLE subscription_rules_old;
DROP TABLE subscription_template_history_old;
DROP TABLE subscription_templates_old;
CREATE INDEX subscription_rule_links_rule ON subscription_rule_links(rule_id,subscription_id);

-- Seed rules independently of existing subscription selections.
CREATE TEMP TABLE new_subscription_clients (
 id TEXT PRIMARY KEY, label TEXT NOT NULL, conditions TEXT NOT NULL, position INTEGER NOT NULL, body TEXT NOT NULL
);
INSERT INTO new_subscription_clients VALUES
 ('shadowrocket','Shadowrocket','[{"kind":"contains","pattern":"Shadowrocket"}]',400,'{{proxies}}'),
 ('quantumult-x','Quantumult X','[{"kind":"contains","pattern":"Quantumult X"},{"kind":"contains","pattern":"Quantumult%20X"},{"kind":"contains","pattern":"QuantumultX"}]',500,'{{proxies}}'),
 ('surge','Surge','[{"kind":"contains","pattern":"Surge"}]',600,'{{proxies}}'),
 ('stash','Stash','[{"kind":"contains","pattern":"Stash"}]',700,'mode: rule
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
'),
 ('generic','通用','[{"kind":"regex","pattern":".*"}]',10000,'{{proxies}}');

-- Administrators may already have used these display names. Pick the first
-- available suffix without renaming existing templates or rules.
WITH RECURSIVE names(id,base,name,n) AS (
 SELECT id,label || ' 默认模板',label || ' 默认模板',1 FROM new_subscription_clients
 UNION ALL
 SELECT id,base,base || ' (' || (n+1) || ')',n+1 FROM names
 WHERE EXISTS(SELECT 1 FROM subscription_templates t WHERE t.name=names.name)
)
INSERT INTO subscription_templates(id,name,format,body,replacements_json,builtin)
 SELECT c.id,names.name,c.id,c.body,'[]',1 FROM new_subscription_clients c JOIN names ON names.id=c.id
 WHERE NOT EXISTS(SELECT 1 FROM subscription_templates t WHERE t.name=names.name);

WITH RECURSIVE names(id,base,name,n) AS (
 SELECT id,label,label,1 FROM new_subscription_clients
 UNION ALL
 SELECT id,base,base || ' (' || (n+1) || ')',n+1 FROM names
 WHERE EXISTS(SELECT 1 FROM subscription_rules r WHERE r.name=names.name)
)
INSERT INTO subscription_rules(id,name,template_id,conditions_json,position,enabled)
 SELECT c.id,names.name,c.id,c.conditions,c.position,1 FROM new_subscription_clients c JOIN names ON names.id=c.id
 WHERE NOT EXISTS(SELECT 1 FROM subscription_rules r WHERE r.name=names.name);
DROP TABLE new_subscription_clients;
