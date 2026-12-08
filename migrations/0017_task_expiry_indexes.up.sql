CREATE INDEX tasks_active_deadline ON tasks(deadline_at, id)
 WHERE state IN ('queued','dispatched','accepted','running');
CREATE INDEX tasks_terminal_pruning ON tasks(updated_at, id)
 WHERE state IN ('succeeded','failed','cancelled','rolled_back')
 AND task_type IN ('node.inspect','traffic.calibrate','agent.update');
