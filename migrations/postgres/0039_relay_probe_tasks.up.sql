-- Keep the origin with the task, even if the route is removed later.
ALTER TABLE tasks ADD COLUMN relay_probe_source TEXT NOT NULL DEFAULT ''
  CHECK (relay_probe_source='' OR (task_type='engine.inspect' AND relay_probe_source IN ('auto','manual','legacy','legacy_auto')));

-- Before source tracking, the scheduler used auth.Random() and the publisher's
-- grants. Only infer an automatic probe if both cooldowns also match.
WITH probes AS (
  SELECT p.task_id,p.request_key,p.requested_by,c.created_by,c.created_at AS published,t.created_at,
    lag(t.created_at) OVER (PARTITION BY p.route_id ORDER BY t.created_at,t.id) AS previous
  FROM relay_probe_tasks p JOIN tasks t ON t.id=p.task_id
  JOIN relay_routes r ON r.id=p.route_id
  LEFT JOIN config_revisions c ON c.resource_kind='engine' AND c.resource_id=r.engine_id
    AND c.node_id=t.node_id AND c.revision=p.revision
)
UPDATE tasks SET relay_probe_source=CASE
  WHEN p.request_key ~ '^[0-9a-f]{64}$'
    AND p.requested_by=p.created_by AND p.created_at::timestamptz>=p.published::timestamptz + interval '30 minutes'
    AND (p.previous IS NULL OR p.created_at::timestamptz>=p.previous::timestamptz + interval '30 minutes')
  THEN 'legacy_auto' ELSE 'legacy' END
FROM probes p WHERE tasks.id=p.task_id;

-- Match the default task page predicate so counting and paging do not decode
-- every historical report on each refresh.
CREATE INDEX tasks_visible_created_id ON tasks(created_at DESC,id DESC)
WHERE CASE
  WHEN relay_probe_source NOT IN ('auto','legacy_auto') THEN 1
  WHEN state IN ('queued','dispatched','accepted','running') THEN 0
  WHEN state='succeeded' AND json_extract(result_json,'$.engine.relay_probe.listen')='passed'
    AND json_extract(result_json,'$.engine.relay_probe.dial')='passed' THEN 0
  ELSE 1 END=1;
