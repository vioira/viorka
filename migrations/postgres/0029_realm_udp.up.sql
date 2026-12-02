ALTER TABLE nodes ADD COLUMN realm_udp_capable INTEGER NOT NULL DEFAULT 0 CHECK(realm_udp_capable IN (0,1));
ALTER TABLE engine_targets ADD COLUMN requires_realm_udp INTEGER NOT NULL DEFAULT 0 CHECK(requires_realm_udp IN (0,1));
ALTER TABLE engine_operations ADD COLUMN requires_realm_udp INTEGER NOT NULL DEFAULT 0 CHECK(requires_realm_udp IN (0,1));

ALTER TABLE relay_public_bindings ADD COLUMN transport TEXT NOT NULL DEFAULT 'tcp' CHECK(transport IN ('tcp','udp')),
 DROP CONSTRAINT relay_public_bindings_pkey, ADD PRIMARY KEY(host,port,transport);
