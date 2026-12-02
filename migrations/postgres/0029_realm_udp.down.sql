-- Older Panels can only interpret Realm listeners and public bindings as TCP.
CREATE TEMP TABLE realm_tcp_downgrade_guard (remaining INTEGER CHECK(remaining=0));
INSERT INTO realm_tcp_downgrade_guard
 SELECT 1 WHERE EXISTS(SELECT 1 FROM relay_public_bindings WHERE transport='udp')
 OR EXISTS(SELECT 1 FROM engine_targets WHERE requires_realm_udp=1)
 OR EXISTS(SELECT 1 FROM engine_operations WHERE requires_realm_udp=1 AND active=1)
 OR EXISTS(SELECT 1 FROM engine_drafts d CROSS JOIN json_each(d.services_json) s WHERE json_extract(s.value,'$.protocol')='udp')
 OR EXISTS(SELECT 1 FROM relay_routes WHERE deleted=0 AND json_extract(draft_json,'$.landing_protocol') IN ('hysteria2','tuic'));
DROP TABLE realm_tcp_downgrade_guard;

ALTER TABLE engine_operations DROP COLUMN requires_realm_udp;
ALTER TABLE engine_targets DROP COLUMN requires_realm_udp;
ALTER TABLE nodes DROP COLUMN realm_udp_capable;

ALTER TABLE relay_public_bindings DROP CONSTRAINT relay_public_bindings_pkey,
 ADD PRIMARY KEY(host,port), DROP COLUMN transport;
