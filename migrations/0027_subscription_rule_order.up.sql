-- Existing rules keep their ID as the tie-breaker until their first move.
ALTER TABLE subscription_rules ADD COLUMN order_key TEXT CHECK (order_key IS NULL OR length(order_key) BETWEEN 1 AND 128);
