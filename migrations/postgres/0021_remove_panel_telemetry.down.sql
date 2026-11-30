ALTER TABLE system_settings ADD COLUMN telemetry BIGINT NOT NULL DEFAULT 0 CHECK(telemetry IN (0,1));
