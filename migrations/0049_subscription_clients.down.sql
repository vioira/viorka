-- Fail on linked rules or customized templates to preserve administrator data.
DELETE FROM subscription_rules WHERE id IN ('shadowrocket','quantumult-x','surge','stash','generic') AND version=1;
DELETE FROM subscription_templates WHERE id IN ('shadowrocket','quantumult-x','surge','stash','generic') AND builtin=1 AND version=1;

-- Keep foreign keys active while replacing the format CHECK constraint.
ALTER TABLE subscription_templates RENAME TO subscription_templates_old;
ALTER TABLE subscription_template_history RENAME TO subscription_template_history_old;
ALTER TABLE subscription_rules RENAME TO subscription_rules_old;
ALTER TABLE subscription_rule_links RENAME TO subscription_rule_links_old;

CREATE TABLE subscription_templates (
 id TEXT PRIMARY KEY,
 name TEXT NOT NULL UNIQUE CHECK(length(name) BETWEEN 1 AND 128),
 format TEXT NOT NULL CHECK(format IN ('mihomo','sing-box','loon')),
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
