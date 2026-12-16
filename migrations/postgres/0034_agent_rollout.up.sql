-- Retain the current plan. Completed task records and audit outlive it.
CREATE TABLE agent_rollout (
  slot INTEGER PRIMARY KEY CHECK (slot=1),
  id TEXT NOT NULL UNIQUE,
  actor TEXT NOT NULL,
  starts_at TEXT NOT NULL,
  ends_at TEXT NOT NULL CHECK (ends_at > starts_at),
  concurrency INTEGER NOT NULL CHECK (concurrency BETWEEN 1 AND 10),
  state TEXT NOT NULL CHECK (state IN ('running','paused','completed','stopped')),
  reason TEXT NOT NULL DEFAULT ''
);

-- A deleted node/task must halt a rollout, never silently reduce the canary set.
CREATE TABLE agent_rollout_members (
  plan_id TEXT NOT NULL REFERENCES agent_rollout(id) ON DELETE CASCADE,
  node_id TEXT NOT NULL PRIMARY KEY,
  enrolled_at TEXT NOT NULL,
  arch TEXT NOT NULL CHECK (arch IN ('amd64','arm64')),
  version TEXT NOT NULL,
  sha256 TEXT NOT NULL CHECK (length(sha256)=64),
  canary INTEGER NOT NULL CHECK (canary IN (0,1)),
  task_id TEXT UNIQUE,
  heartbeat_at TEXT NOT NULL DEFAULT '',
  telemetry_at TEXT NOT NULL DEFAULT '',
  recovered INTEGER NOT NULL DEFAULT 0 CHECK (recovered IN (0,1)),
  CHECK (recovered=0 OR (task_id IS NOT NULL AND heartbeat_at!='' AND telemetry_at!=''))
);
