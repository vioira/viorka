ALTER TABLE nodes ADD COLUMN hysteria2_options_capable INTEGER NOT NULL DEFAULT 0 CHECK (hysteria2_options_capable IN (0,1));
ALTER TABLE engine_targets ADD COLUMN requires_hysteria2_options INTEGER NOT NULL DEFAULT 0 CHECK (requires_hysteria2_options IN (0,1));
ALTER TABLE engine_operations ADD COLUMN requires_hysteria2_options INTEGER NOT NULL DEFAULT 0 CHECK (requires_hysteria2_options IN (0,1));
