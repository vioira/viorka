DROP INDEX idx_agent_update_history;
ALTER TABLE nodes DROP COLUMN agent_update_delivery;
ALTER TABLE nodes DROP COLUMN agent_update_proxy;
