CREATE TABLE task_attempt_events (
  task_id TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
  attempt INTEGER NOT NULL CHECK(attempt > 0),
  state TEXT NOT NULL CHECK(state IN ('dispatched','accepted','running')),
  recorded_at TEXT NOT NULL,
  PRIMARY KEY(task_id,attempt,state)
);

-- Keep the first transition, including across receipt checks for the same attempt.
CREATE TRIGGER task_attempt_transition AFTER UPDATE OF state,attempt ON tasks
WHEN NEW.attempt > 0 AND NEW.state IN ('dispatched','accepted','running')
     AND (NEW.attempt <> OLD.attempt OR NEW.state <> OLD.state)
BEGIN
  INSERT INTO task_attempt_events(task_id,attempt,state,recorded_at)
  VALUES (NEW.id,NEW.attempt,NEW.state,NEW.updated_at)
  ON CONFLICT(task_id,attempt,state) DO NOTHING;
END;
