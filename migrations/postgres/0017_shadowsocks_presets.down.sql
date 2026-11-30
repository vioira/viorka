ALTER TABLE protocol_presets DROP CONSTRAINT protocol_presets_protocol_check,
 ADD CONSTRAINT protocol_presets_protocol_check CHECK(protocol = 'vless');

ALTER TABLE nodes DROP COLUMN ss_inbound_capable;
ALTER TABLE engine_targets DROP COLUMN requires_ss_inbound;
ALTER TABLE engine_operations DROP COLUMN requires_ss_inbound;
