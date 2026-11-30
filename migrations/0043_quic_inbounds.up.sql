CREATE TABLE protocol_presets_new (
 id TEXT PRIMARY KEY,
 name TEXT NOT NULL UNIQUE CHECK(length(name) BETWEEN 1 AND 128),
 protocol TEXT NOT NULL CHECK(protocol IN ('vless','shadowsocks','hysteria2','tuic')),
 config_json TEXT NOT NULL CHECK(json_valid(config_json)),
 created_at TEXT NOT NULL
);
INSERT INTO protocol_presets_new(id,name,protocol,config_json,created_at)
 SELECT id,name,protocol,config_json,created_at FROM protocol_presets;
DROP TABLE protocol_presets;
ALTER TABLE protocol_presets_new RENAME TO protocol_presets;

ALTER TABLE nodes ADD COLUMN hysteria2_capable INTEGER NOT NULL DEFAULT 0 CHECK(hysteria2_capable IN (0,1));
ALTER TABLE engine_targets ADD COLUMN requires_hysteria2 INTEGER NOT NULL DEFAULT 0 CHECK(requires_hysteria2 IN (0,1));
ALTER TABLE engine_operations ADD COLUMN requires_hysteria2 INTEGER NOT NULL DEFAULT 0 CHECK(requires_hysteria2 IN (0,1));
ALTER TABLE nodes ADD COLUMN tuic_capable INTEGER NOT NULL DEFAULT 0 CHECK(tuic_capable IN (0,1));
ALTER TABLE engine_targets ADD COLUMN requires_tuic INTEGER NOT NULL DEFAULT 0 CHECK(requires_tuic IN (0,1));
ALTER TABLE engine_operations ADD COLUMN requires_tuic INTEGER NOT NULL DEFAULT 0 CHECK(requires_tuic IN (0,1));
CREATE TABLE engine_port_reservations_new (
 node_id TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
 engine_id TEXT NOT NULL REFERENCES engines(id) ON DELETE CASCADE,
 service_id TEXT NOT NULL,
 listen_host TEXT NOT NULL,
 listen_port INTEGER NOT NULL CHECK(listen_port BETWEEN 1 AND 65535),
 network TEXT NOT NULL DEFAULT 'tcp' CHECK(network IN ('tcp','udp')),
 PRIMARY KEY(engine_id,service_id,listen_host,listen_port,network),
 UNIQUE(node_id,listen_host,listen_port,network)
);
INSERT INTO engine_port_reservations_new(node_id,engine_id,service_id,listen_host,listen_port) SELECT node_id,engine_id,service_id,listen_host,listen_port FROM engine_port_reservations;
DROP TABLE engine_port_reservations;
ALTER TABLE engine_port_reservations_new RENAME TO engine_port_reservations;
