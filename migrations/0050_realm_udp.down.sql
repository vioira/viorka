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

CREATE TABLE relay_public_bindings_new (
 host TEXT NOT NULL,
 port INTEGER NOT NULL CHECK(port BETWEEN 1 AND 65535),
 route_id TEXT NOT NULL REFERENCES relay_routes(id) ON DELETE CASCADE,
 PRIMARY KEY(host,port)
);
INSERT INTO relay_public_bindings_new(host,port,route_id)
 SELECT host,port,route_id FROM relay_public_bindings;
DROP TABLE relay_public_bindings;
ALTER TABLE relay_public_bindings_new RENAME TO relay_public_bindings;
