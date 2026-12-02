ALTER TABLE nodes ADD COLUMN realm_udp_capable INTEGER NOT NULL DEFAULT 0 CHECK(realm_udp_capable IN (0,1));
ALTER TABLE engine_targets ADD COLUMN requires_realm_udp INTEGER NOT NULL DEFAULT 0 CHECK(requires_realm_udp IN (0,1));
ALTER TABLE engine_operations ADD COLUMN requires_realm_udp INTEGER NOT NULL DEFAULT 0 CHECK(requires_realm_udp IN (0,1));

CREATE TABLE relay_public_bindings_new (
 host TEXT NOT NULL,
 port INTEGER NOT NULL CHECK(port BETWEEN 1 AND 65535),
 transport TEXT NOT NULL DEFAULT 'tcp' CHECK(transport IN ('tcp','udp')),
 route_id TEXT NOT NULL REFERENCES relay_routes(id) ON DELETE CASCADE,
 PRIMARY KEY(host,port,transport)
);
INSERT INTO relay_public_bindings_new(host,port,route_id)
 SELECT host,port,route_id FROM relay_public_bindings;
DROP TABLE relay_public_bindings;
ALTER TABLE relay_public_bindings_new RENAME TO relay_public_bindings;
