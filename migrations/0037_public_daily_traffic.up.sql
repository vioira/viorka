ALTER TABLE status_publication ADD COLUMN daily_traffic_days INTEGER NOT NULL DEFAULT 0 CHECK (daily_traffic_days IN (0,7,30,90,180,366));
