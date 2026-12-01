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

ALTER TABLE nodes DROP COLUMN socks5_capable;
ALTER TABLE engine_targets DROP COLUMN requires_socks5;
ALTER TABLE engine_operations DROP COLUMN requires_socks5;
ALTER TABLE nodes DROP COLUMN http_capable;
ALTER TABLE engine_targets DROP COLUMN requires_http;
ALTER TABLE engine_operations DROP COLUMN requires_http;
