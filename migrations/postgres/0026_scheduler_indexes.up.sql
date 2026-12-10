CREATE INDEX tasks_created_id ON tasks(created_at DESC, id DESC);
CREATE INDEX tasks_state_created_id ON tasks(state, created_at DESC, id DESC);
CREATE INDEX nodes_online_seen ON nodes(last_seen_at NULLS FIRST, id) WHERE state='online';
DROP INDEX idx_audit_logs_created;
CREATE INDEX audit_logs_created_id ON audit_logs(created_at DESC, id DESC);
