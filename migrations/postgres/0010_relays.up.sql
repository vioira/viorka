CREATE TABLE relay_routes (
  id TEXT NOT NULL,
  engine_id TEXT NOT NULL,
  landing_engine_id TEXT NOT NULL,
  landing_service_id TEXT NOT NULL,
  draft_version BIGINT NOT NULL,
  draft_json TEXT NOT NULL,
  target_revision BIGINT DEFAULT 0 NOT NULL,
  confirmed_revision BIGINT DEFAULT 0 NOT NULL,
  verify_after TEXT DEFAULT '' NOT NULL,
  stopped_at TEXT DEFAULT '' NOT NULL,
  deleted INTEGER DEFAULT 0 NOT NULL,
  quota_user_id TEXT,
  quota_assigned_at TEXT DEFAULT '' NOT NULL,
  quota_apply_revision BIGINT DEFAULT 0 NOT NULL,
  quota_drain_user_id TEXT,
  CONSTRAINT relay_routes_check CHECK (((quota_drain_user_id IS NULL) OR (quota_user_id IS NULL))),
  CONSTRAINT relay_routes_confirmed_revision_check CHECK ((confirmed_revision >= 0)),
  CONSTRAINT relay_routes_deleted_check CHECK ((deleted IN (0, 1))),
  CONSTRAINT relay_routes_draft_version_check CHECK ((draft_version > 0)),
  CONSTRAINT relay_routes_quota_apply_revision_check CHECK ((quota_apply_revision >= 0)),
  CONSTRAINT relay_routes_target_revision_check CHECK ((target_revision >= 0)),
  CONSTRAINT relay_routes_pkey PRIMARY KEY (id),
  CONSTRAINT relay_routes_engine_id_fkey FOREIGN KEY (engine_id) REFERENCES engines(id) ON DELETE CASCADE,
  CONSTRAINT relay_routes_landing_engine_id_fkey FOREIGN KEY (landing_engine_id) REFERENCES engines(id) ON DELETE CASCADE,
  CONSTRAINT relay_routes_quota_drain_user_id_fkey FOREIGN KEY (quota_drain_user_id) REFERENCES users(id),
  CONSTRAINT relay_routes_quota_user_id_fkey FOREIGN KEY (quota_user_id) REFERENCES users(id) ON DELETE SET NULL
);

CREATE INDEX relay_quota_owner ON relay_routes (quota_user_id, engine_id);

CREATE INDEX relay_routes_entry ON relay_routes (engine_id, id);

CREATE INDEX relay_routes_landing ON relay_routes (landing_engine_id, landing_service_id, id);

CREATE TABLE relay_publications (
  route_id TEXT NOT NULL,
  revision BIGINT NOT NULL,
  draft_version BIGINT NOT NULL,
  path_json TEXT NOT NULL,
  admin_reviewed_port INTEGER DEFAULT 0 NOT NULL,
  task_id TEXT NOT NULL,
  operation TEXT NOT NULL,
  request_key TEXT NOT NULL,
  CONSTRAINT relay_publications_admin_reviewed_port_check CHECK ((admin_reviewed_port IN (0, 1))),
  CONSTRAINT relay_publications_draft_version_check CHECK ((draft_version > 0)),
  CONSTRAINT relay_publications_operation_check CHECK ((operation IN ('publish', 'withdraw'))),
  CONSTRAINT relay_publications_revision_check CHECK ((revision > 0)),
  CONSTRAINT relay_publications_pkey PRIMARY KEY (route_id, revision),
  CONSTRAINT relay_publications_route_id_request_key_key UNIQUE (route_id, request_key),
  CONSTRAINT relay_publications_task_id_key UNIQUE (task_id),
  CONSTRAINT relay_publications_route_id_fkey FOREIGN KEY (route_id) REFERENCES relay_routes(id) ON DELETE CASCADE,
  CONSTRAINT relay_publications_task_id_fkey FOREIGN KEY (task_id) REFERENCES tasks(id)
);

CREATE TABLE relay_public_bindings (
  host TEXT NOT NULL,
  port INTEGER NOT NULL,
  route_id TEXT NOT NULL,
  transport TEXT DEFAULT 'tcp' NOT NULL,
  CONSTRAINT relay_public_bindings_port_check CHECK (((port >= 1) AND (port <= 65535))),
  CONSTRAINT relay_public_bindings_transport_check CHECK ((transport IN ('tcp', 'udp'))),
  CONSTRAINT relay_public_bindings_pkey PRIMARY KEY (host, port, transport),
  CONSTRAINT relay_public_bindings_route_id_fkey FOREIGN KEY (route_id) REFERENCES relay_routes(id) ON DELETE CASCADE
);

CREATE TABLE relay_probe_tasks (
  task_id TEXT NOT NULL,
  route_id TEXT NOT NULL,
  revision BIGINT NOT NULL,
  requested_by TEXT NOT NULL,
  request_key TEXT NOT NULL,
  CONSTRAINT relay_probe_tasks_pkey PRIMARY KEY (task_id),
  CONSTRAINT relay_probe_tasks_route_id_request_key_key UNIQUE (route_id, request_key),
  CONSTRAINT relay_probe_tasks_requested_by_fkey FOREIGN KEY (requested_by) REFERENCES users(id),
  CONSTRAINT relay_probe_tasks_route_id_revision_fkey FOREIGN KEY (route_id, revision) REFERENCES relay_publications(route_id, revision) ON DELETE CASCADE,
  CONSTRAINT relay_probe_tasks_task_id_fkey FOREIGN KEY (task_id) REFERENCES tasks(id) ON DELETE CASCADE
);

CREATE INDEX relay_probe_tasks_route ON relay_probe_tasks (route_id, revision);

CREATE TABLE relay_public_probes (
  route_id TEXT NOT NULL,
  revision BIGINT NOT NULL,
  epoch TEXT NOT NULL,
  host TEXT NOT NULL,
  port INTEGER NOT NULL,
  requested_by TEXT NOT NULL,
  check_id TEXT NOT NULL,
  state TEXT NOT NULL,
  due_at TEXT NOT NULL,
  lease_id TEXT DEFAULT '' NOT NULL,
  source TEXT DEFAULT '' NOT NULL,
  address TEXT DEFAULT '' NOT NULL,
  detail TEXT DEFAULT '' NOT NULL,
  checked_at TEXT DEFAULT '' NOT NULL,
  CONSTRAINT relay_public_probes_port_check CHECK (((port >= 1) AND (port <= 65535))),
  CONSTRAINT relay_public_probes_state_check CHECK ((state IN ('queued', 'checking', 'passed', 'failed', 'unavailable'))),
  CONSTRAINT relay_public_probes_pkey PRIMARY KEY (route_id, revision, epoch),
  CONSTRAINT relay_public_probes_requested_by_fkey FOREIGN KEY (requested_by) REFERENCES users(id),
  CONSTRAINT relay_public_probes_route_id_revision_fkey FOREIGN KEY (route_id, revision) REFERENCES relay_publications(route_id, revision) ON DELETE CASCADE
);

CREATE INDEX relay_public_probes_due ON relay_public_probes (due_at, route_id) WHERE (state IN ('queued', 'checking'));
