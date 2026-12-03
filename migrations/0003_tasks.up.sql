CREATE TABLE tasks (
  id TEXT NOT NULL PRIMARY KEY,
  node_id TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
  task_type TEXT NOT NULL,
  idempotency_key TEXT NOT NULL,
  revision INTEGER,
  state TEXT NOT NULL CHECK(state IN ('queued','dispatched','accepted','running','succeeded','failed','rolled_back','cancelled')),
  payload_json TEXT NOT NULL DEFAULT '{}',
  result_json TEXT,
  attempt INTEGER NOT NULL DEFAULT 0 CHECK(attempt >= 0),
  max_attempts INTEGER NOT NULL DEFAULT 3 CHECK(max_attempts >= 1),
  last_error TEXT,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  deadline_at TEXT,
  lease_until TEXT,
  UNIQUE(node_id,idempotency_key)
);

CREATE UNIQUE INDEX idx_agent_update_active ON tasks(node_id) WHERE task_type='agent.update' AND state IN ('queued','dispatched','accepted','running');

CREATE INDEX idx_agent_update_history ON tasks(node_id,created_at DESC,id DESC) WHERE task_type='agent.update';

CREATE INDEX idx_tasks_node_state ON tasks(node_id,state,created_at);

CREATE TABLE agent_release_assets (
  arch TEXT NOT NULL PRIMARY KEY,
  version TEXT NOT NULL,
  sha256 TEXT NOT NULL,
  checked_at TEXT NOT NULL
);
