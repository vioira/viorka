ALTER TABLE protocol_presets DROP CONSTRAINT protocol_presets_protocol_check,
 ADD CONSTRAINT protocol_presets_protocol_check CHECK(protocol IN ('vless','shadowsocks','hysteria2','tuic'));

ALTER TABLE nodes DROP COLUMN socks5_capable;
ALTER TABLE engine_targets DROP COLUMN requires_socks5;
ALTER TABLE engine_operations DROP COLUMN requires_socks5;
ALTER TABLE nodes DROP COLUMN http_capable;
ALTER TABLE engine_targets DROP COLUMN requires_http;
ALTER TABLE engine_operations DROP COLUMN requires_http;
