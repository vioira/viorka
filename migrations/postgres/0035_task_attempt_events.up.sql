CREATE TABLE task_attempt_events (
  task_id TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
  attempt BIGINT NOT NULL CHECK(attempt > 0),
  state TEXT NOT NULL CHECK(state IN ('dispatched','accepted','running')),
  recorded_at TEXT NOT NULL,
  PRIMARY KEY(task_id,attempt,state)
);

CREATE FUNCTION record_task_attempt_transition() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  INSERT INTO task_attempt_events(task_id,attempt,state,recorded_at)
  VALUES (NEW.id,NEW.attempt,NEW.state,NEW.updated_at)
  ON CONFLICT(task_id,attempt,state) DO NOTHING;
  RETURN NEW;
END;
$$;

CREATE TRIGGER task_attempt_transition AFTER UPDATE OF state,attempt ON tasks
FOR EACH ROW WHEN (NEW.attempt > 0 AND NEW.state IN ('dispatched','accepted','running')
                  AND (NEW.attempt <> OLD.attempt OR NEW.state <> OLD.state))
EXECUTE FUNCTION record_task_attempt_transition();
