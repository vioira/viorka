CREATE TABLE protocol_presets_new (
 id TEXT PRIMARY KEY,
 name TEXT NOT NULL UNIQUE CHECK(length(name) BETWEEN 1 AND 128),
 protocol TEXT NOT NULL CHECK(protocol IN ('vless','shadowsocks','hysteria2','tuic','socks5','http')),
 config_json TEXT NOT NULL CHECK(json_valid(config_json)),
 created_at TEXT NOT NULL
);
INSERT INTO protocol_presets_new(id,name,protocol,config_json,created_at)
 SELECT id,name,protocol,config_json,created_at FROM protocol_presets;
DROP TABLE protocol_presets;
ALTER TABLE protocol_presets_new RENAME TO protocol_presets;

ALTER TABLE nodes ADD COLUMN socks5_capable INTEGER NOT NULL DEFAULT 0 CHECK(socks5_capable IN (0,1));
ALTER TABLE engine_targets ADD COLUMN requires_socks5 INTEGER NOT NULL DEFAULT 0 CHECK(requires_socks5 IN (0,1));
ALTER TABLE engine_operations ADD COLUMN requires_socks5 INTEGER NOT NULL DEFAULT 0 CHECK(requires_socks5 IN (0,1));
ALTER TABLE nodes ADD COLUMN http_capable INTEGER NOT NULL DEFAULT 0 CHECK(http_capable IN (0,1));
ALTER TABLE engine_targets ADD COLUMN requires_http INTEGER NOT NULL DEFAULT 0 CHECK(requires_http IN (0,1));
ALTER TABLE engine_operations ADD COLUMN requires_http INTEGER NOT NULL DEFAULT 0 CHECK(requires_http IN (0,1));
