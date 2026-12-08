ALTER TABLE status_publication ADD COLUMN show_billing BIGINT NOT NULL DEFAULT 0 CHECK (show_billing IN (0,1));
