ALTER TABLE subscription_templates DROP CONSTRAINT subscription_templates_format_check,
 ADD CONSTRAINT subscription_templates_format_check CHECK(format IN ('mihomo','sing-box','loon','shadowrocket','quantumult-x','surge','stash','generic'));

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
