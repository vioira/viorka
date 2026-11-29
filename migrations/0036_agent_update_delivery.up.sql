ALTER TABLE nodes ADD COLUMN agent_update_proxy TEXT NOT NULL DEFAULT '' CHECK(length(agent_update_proxy) <= 512);
ALTER TABLE nodes ADD COLUMN agent_update_delivery INTEGER NOT NULL DEFAULT 0 CHECK(agent_update_delivery IN (0,1));
CREATE INDEX idx_agent_update_history ON tasks(node_id,created_at DESC,id DESC) WHERE task_type='agent.update';
