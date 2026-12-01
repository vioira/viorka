ALTER TABLE protocol_presets DROP CONSTRAINT protocol_presets_protocol_check,
 ADD CONSTRAINT protocol_presets_protocol_check CHECK(protocol IN ('vless','shadowsocks','hysteria2','tuic','socks5','http'));

ALTER TABLE nodes ADD COLUMN socks5_capable INTEGER NOT NULL DEFAULT 0 CHECK(socks5_capable IN (0,1));
ALTER TABLE engine_targets ADD COLUMN requires_socks5 INTEGER NOT NULL DEFAULT 0 CHECK(requires_socks5 IN (0,1));
ALTER TABLE engine_operations ADD COLUMN requires_socks5 INTEGER NOT NULL DEFAULT 0 CHECK(requires_socks5 IN (0,1));
ALTER TABLE nodes ADD COLUMN http_capable INTEGER NOT NULL DEFAULT 0 CHECK(http_capable IN (0,1));
ALTER TABLE engine_targets ADD COLUMN requires_http INTEGER NOT NULL DEFAULT 0 CHECK(requires_http IN (0,1));
ALTER TABLE engine_operations ADD COLUMN requires_http INTEGER NOT NULL DEFAULT 0 CHECK(requires_http IN (0,1));
