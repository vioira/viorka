ALTER TABLE protocol_presets DROP CONSTRAINT protocol_presets_protocol_check,
 ADD CONSTRAINT protocol_presets_protocol_check CHECK(protocol IN ('vless','shadowsocks'));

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
 listen_port BIGINT NOT NULL CHECK(listen_port BETWEEN 1 AND 65535),
 PRIMARY KEY(engine_id,service_id,listen_host,listen_port),
 UNIQUE(node_id,listen_host,listen_port)
);
INSERT INTO engine_port_reservations_new(node_id,engine_id,service_id,listen_host,listen_port) SELECT node_id,engine_id,service_id,listen_host,listen_port FROM engine_port_reservations;
DROP TABLE engine_port_reservations;
ALTER TABLE engine_port_reservations_new RENAME TO engine_port_reservations;
