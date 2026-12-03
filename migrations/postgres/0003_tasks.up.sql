CREATE TABLE tasks (
  id TEXT NOT NULL,
  node_id TEXT NOT NULL,
  task_type TEXT NOT NULL,
  idempotency_key TEXT NOT NULL,
  revision BIGINT,
  state TEXT NOT NULL,
  payload_json TEXT DEFAULT '{}' NOT NULL,
  result_json TEXT,
  attempt BIGINT DEFAULT 0 NOT NULL,
  max_attempts BIGINT DEFAULT 3 NOT NULL,
  last_error TEXT,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  deadline_at TEXT,
  lease_until TEXT,
  CONSTRAINT tasks_attempt_check CHECK ((attempt >= 0)),
  CONSTRAINT tasks_max_attempts_check CHECK ((max_attempts >= 1)),
  CONSTRAINT tasks_state_check CHECK ((state IN ('queued', 'dispatched', 'accepted', 'running', 'succeeded', 'failed', 'rolled_back', 'cancelled'))),
  CONSTRAINT tasks_node_id_idempotency_key_key UNIQUE (node_id, idempotency_key),
  CONSTRAINT tasks_pkey PRIMARY KEY (id),
  CONSTRAINT tasks_node_id_fkey FOREIGN KEY (node_id) REFERENCES nodes(id) ON DELETE CASCADE
);

CREATE UNIQUE INDEX idx_agent_update_active ON tasks (node_id) WHERE ((task_type = 'agent.update') AND (state IN ('queued', 'dispatched', 'accepted', 'running')));

CREATE INDEX idx_agent_update_history ON tasks (node_id, created_at DESC, id DESC) WHERE (task_type = 'agent.update');

CREATE INDEX idx_tasks_node_state ON tasks (node_id, state, created_at);

CREATE TABLE agent_release_assets (
  arch TEXT NOT NULL,
  version TEXT NOT NULL,
  sha256 TEXT NOT NULL,
  checked_at TEXT NOT NULL,
  CONSTRAINT agent_release_assets_pkey PRIMARY KEY (arch)
);
