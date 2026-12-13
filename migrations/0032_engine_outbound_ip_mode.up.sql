-- Empty mode preserves the original dual-stack command on older Agents.
ALTER TABLE nodes ADD COLUMN outbound_ip_mode_capable INTEGER NOT NULL DEFAULT 0
  CHECK (outbound_ip_mode_capable IN (0,1));
-- A newer unpublished draft or pending target does not change the applied mode.
ALTER TABLE engines ADD COLUMN outbound_ip_mode TEXT NOT NULL DEFAULT ''
  CHECK (outbound_ip_mode IN ('','ipv4_only'));
ALTER TABLE engine_drafts ADD COLUMN outbound_ip_mode TEXT NOT NULL DEFAULT ''
  CHECK (outbound_ip_mode IN ('','ipv4_only'));
ALTER TABLE engine_targets ADD COLUMN requires_outbound_ip_mode INTEGER NOT NULL DEFAULT 0
  CHECK (requires_outbound_ip_mode IN (0,1));
ALTER TABLE engine_operations ADD COLUMN requires_outbound_ip_mode INTEGER NOT NULL DEFAULT 0
  CHECK (requires_outbound_ip_mode IN (0,1));
