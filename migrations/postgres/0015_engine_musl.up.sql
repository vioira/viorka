ALTER TABLE nodes ADD COLUMN engine_musl INTEGER NOT NULL DEFAULT 0 CHECK(engine_musl IN (0,1));
ALTER TABLE engine_operations ADD COLUMN requires_engine_musl INTEGER NOT NULL DEFAULT 0 CHECK(requires_engine_musl IN (0,1));
