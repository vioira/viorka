ALTER TABLE system_settings ADD COLUMN telemetry INTEGER NOT NULL DEFAULT 0 CHECK(telemetry IN (0,1));
