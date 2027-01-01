ALTER TABLE metrics_history ADD COLUMN ram_percent_sum DOUBLE PRECISION;
ALTER TABLE metrics_history ADD COLUMN ram_percent_count BIGINT NOT NULL DEFAULT 0 CHECK ((ram_percent_count=0 AND ram_percent_sum IS NULL) OR (ram_percent_count>0 AND ram_percent_sum IS NOT NULL AND ram_percent_sum BETWEEN 0 AND 100.0*ram_percent_count));
ALTER TABLE metrics_history ADD COLUMN swap_percent_sum DOUBLE PRECISION;
ALTER TABLE metrics_history ADD COLUMN swap_percent_count BIGINT NOT NULL DEFAULT 0 CHECK ((swap_percent_count=0 AND swap_percent_sum IS NULL) OR (swap_percent_count>0 AND swap_percent_sum IS NOT NULL AND swap_percent_sum BETWEEN 0 AND 100.0*swap_percent_count));
ALTER TABLE metrics_history_old ADD COLUMN ram_percent_sum DOUBLE PRECISION;
ALTER TABLE metrics_history_old ADD COLUMN ram_percent_count BIGINT NOT NULL DEFAULT 0 CHECK ((ram_percent_count=0 AND ram_percent_sum IS NULL) OR (ram_percent_count>0 AND ram_percent_sum IS NOT NULL AND ram_percent_sum BETWEEN 0 AND 100.0*ram_percent_count));
ALTER TABLE metrics_history_old ADD COLUMN swap_percent_sum DOUBLE PRECISION;
ALTER TABLE metrics_history_old ADD COLUMN swap_percent_count BIGINT NOT NULL DEFAULT 0 CHECK ((swap_percent_count=0 AND swap_percent_sum IS NULL) OR (swap_percent_count>0 AND swap_percent_sum IS NOT NULL AND swap_percent_sum BETWEEN 0 AND 100.0*swap_percent_count));
