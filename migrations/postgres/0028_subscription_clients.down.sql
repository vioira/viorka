-- Fail on linked rules or customized templates to preserve administrator data.
DELETE FROM subscription_rules WHERE id IN ('shadowrocket','quantumult-x','surge','stash','generic') AND version=1;
DELETE FROM subscription_templates WHERE id IN ('shadowrocket','quantumult-x','surge','stash','generic') AND builtin=1 AND version=1;

ALTER TABLE subscription_templates DROP CONSTRAINT subscription_templates_format_check,
 ADD CONSTRAINT subscription_templates_format_check CHECK(format IN ('mihomo','sing-box','loon'));
