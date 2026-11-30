CREATE TABLE protocol_presets_new (
 id TEXT PRIMARY KEY,
 name TEXT NOT NULL UNIQUE CHECK(length(name) BETWEEN 1 AND 128),
 protocol TEXT NOT NULL CHECK(protocol IN ('vless','shadowsocks')),
 config_json TEXT NOT NULL CHECK(json_valid(config_json)),
 created_at TEXT NOT NULL
);
INSERT INTO protocol_presets_new(id,name,protocol,config_json,created_at)
 SELECT id,name,protocol,config_json,created_at FROM protocol_presets;
DROP TABLE protocol_presets;
ALTER TABLE protocol_presets_new RENAME TO protocol_presets;

ALTER TABLE nodes DROP COLUMN hysteria2_capable;
ALTER TABLE engine_targets DROP COLUMN requires_hysteria2;
ALTER TABLE engine_operations DROP COLUMN requires_hysteria2;
ALTER TABLE nodes DROP COLUMN tuic_capable;
ALTER TABLE engine_targets DROP COLUMN requires_tuic;
ALTER TABLE engine_operations DROP COLUMN requires_tuic;
CREATE TABLE engine_port_reservations_new (
 node_id TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
 engine_id TEXT NOT NULL REFERENCES engines(id) ON DELETE CASCADE,
 service_id TEXT NOT NULL,
 listen_host TEXT NOT NULL,
 listen_port INTEGER NOT NULL CHECK(listen_port BETWEEN 1 AND 65535),
 PRIMARY KEY(engine_id,service_id,listen_host,listen_port),
 UNIQUE(node_id,listen_host,listen_port)
);
INSERT INTO engine_port_reservations_new(node_id,engine_id,service_id,listen_host,listen_port) SELECT node_id,engine_id,service_id,listen_host,listen_port FROM engine_port_reservations;
DROP TABLE engine_port_reservations;
ALTER TABLE engine_port_reservations_new RENAME TO engine_port_reservations;
