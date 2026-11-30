-- Stage paid rows while replacing the column CHECK inside the migration transaction.
CREATE TEMP TABLE annual_billing_fees AS
SELECT id, price_minor, currency, period_months FROM nodes WHERE price_minor IS NOT NULL;
UPDATE nodes SET price_minor = NULL, currency = NULL, period_months = NULL WHERE price_minor IS NOT NULL;
ALTER TABLE nodes DROP COLUMN period_months;
ALTER TABLE nodes ADD COLUMN period_months INTEGER CHECK (period_months IN (1,3,6,12,24,36,48,60) AND (price_minor IS NULL) = (period_months IS NULL));
UPDATE nodes SET price_minor = fee.price_minor, currency = fee.currency, period_months = fee.period_months
FROM annual_billing_fees AS fee WHERE nodes.id = fee.id;
DROP TABLE annual_billing_fees;
