ALTER TABLE protocol_presets DROP CONSTRAINT protocol_presets_protocol_check,
 ADD CONSTRAINT protocol_presets_protocol_check CHECK(protocol IN ('vless','shadowsocks'));

ALTER TABLE nodes ADD COLUMN ss_inbound_capable INTEGER NOT NULL DEFAULT 0 CHECK(ss_inbound_capable IN (0,1));
ALTER TABLE engine_targets ADD COLUMN requires_ss_inbound INTEGER NOT NULL DEFAULT 0 CHECK(requires_ss_inbound IN (0,1));
ALTER TABLE engine_operations ADD COLUMN requires_ss_inbound INTEGER NOT NULL DEFAULT 0 CHECK(requires_ss_inbound IN (0,1));
