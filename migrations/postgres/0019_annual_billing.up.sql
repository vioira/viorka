ALTER TABLE nodes RENAME COLUMN period_months TO previous_period_months;
ALTER TABLE nodes ADD COLUMN period_months BIGINT;
UPDATE nodes SET period_months = previous_period_months WHERE previous_period_months IS NOT NULL;
ALTER TABLE nodes DROP COLUMN previous_period_months;
ALTER TABLE nodes ADD CONSTRAINT nodes_billing_period_check
    CHECK (period_months IN (1,3,6,12,24,36,48,60) AND (price_minor IS NULL) = (period_months IS NULL));
