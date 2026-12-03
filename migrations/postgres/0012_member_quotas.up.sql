CREATE TABLE user_quotas (
  user_id TEXT NOT NULL,
  kind TEXT NOT NULL,
  limit_bytes BIGINT DEFAULT 0 NOT NULL,
  used_bytes BIGINT DEFAULT 0 NOT NULL,
  reset_day INTEGER DEFAULT 1 NOT NULL,
  expires_at TEXT DEFAULT '' NOT NULL,
  period_start TEXT DEFAULT '' NOT NULL,
  CONSTRAINT user_quotas_kind_check CHECK ((kind IN ('relay', 'subscription'))),
  CONSTRAINT user_quotas_limit_bytes_check CHECK ((limit_bytes >= 0)),
  CONSTRAINT user_quotas_reset_day_check CHECK (((reset_day >= 1) AND (reset_day <= 31))),
  CONSTRAINT user_quotas_used_bytes_check CHECK ((used_bytes >= 0)),
  CONSTRAINT user_quotas_pkey PRIMARY KEY (user_id, kind),
  CONSTRAINT user_quotas_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
);

CREATE TABLE service_quota_cursors (
  engine_id TEXT NOT NULL,
  service_id TEXT NOT NULL,
  user_id TEXT NOT NULL,
  kind TEXT NOT NULL,
  counter_epoch TEXT NOT NULL,
  total_bytes BIGINT NOT NULL,
  sampled_at TEXT NOT NULL,
  assigned_at TEXT NOT NULL,
  CONSTRAINT service_quota_cursors_kind_check CHECK ((kind IN ('relay', 'subscription'))),
  CONSTRAINT service_quota_cursors_total_bytes_check CHECK ((total_bytes >= 0)),
  CONSTRAINT service_quota_cursors_pkey PRIMARY KEY (engine_id, service_id),
  CONSTRAINT service_quota_cursors_engine_id_fkey FOREIGN KEY (engine_id) REFERENCES engines(id) ON DELETE CASCADE,
  CONSTRAINT service_quota_cursors_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
);

CREATE TABLE quota_service_masks (
  engine_id TEXT NOT NULL,
  service_id TEXT NOT NULL,
  CONSTRAINT quota_service_masks_pkey PRIMARY KEY (engine_id, service_id),
  CONSTRAINT quota_service_masks_engine_id_fkey FOREIGN KEY (engine_id) REFERENCES engines(id) ON DELETE CASCADE
);

CREATE TABLE shared_user_services (
  engine_id TEXT NOT NULL,
  service_id TEXT NOT NULL,
  CONSTRAINT shared_user_services_pkey PRIMARY KEY (engine_id, service_id),
  CONSTRAINT shared_user_services_engine_id_fkey FOREIGN KEY (engine_id) REFERENCES engines(id) ON DELETE CASCADE
);

CREATE TABLE shared_user_grants (
  id TEXT NOT NULL,
  user_id TEXT NOT NULL,
  engine_id TEXT NOT NULL,
  service_id TEXT NOT NULL,
  version BIGINT NOT NULL,
  credential_encrypted TEXT NOT NULL,
  linked INTEGER NOT NULL,
  desired_present INTEGER NOT NULL,
  observed_version BIGINT DEFAULT 0 NOT NULL,
  observed_revision BIGINT DEFAULT 0 NOT NULL,
  observed_present INTEGER DEFAULT 0 NOT NULL,
  restore_pending INTEGER DEFAULT 0 NOT NULL,
  last_error TEXT DEFAULT '' NOT NULL,
  next_check TEXT DEFAULT '' NOT NULL,
  credential_version BIGINT DEFAULT 1 NOT NULL,
  CONSTRAINT shared_user_grants_check CHECK (((credential_version > 0) AND (credential_version <= version))),
  CONSTRAINT shared_user_grants_desired_present_check CHECK ((desired_present IN (0, 1))),
  CONSTRAINT shared_user_grants_linked_check CHECK ((linked IN (0, 1))),
  CONSTRAINT shared_user_grants_observed_present_check CHECK ((observed_present IN (0, 1))),
  CONSTRAINT shared_user_grants_restore_pending_check CHECK ((restore_pending IN (0, 1))),
  CONSTRAINT shared_user_grants_version_check CHECK ((version > 0)),
  CONSTRAINT shared_user_grants_pkey PRIMARY KEY (id),
  CONSTRAINT shared_user_grants_user_id_engine_id_service_id_key UNIQUE (user_id, engine_id, service_id),
  CONSTRAINT shared_user_grants_engine_id_service_id_fkey FOREIGN KEY (engine_id, service_id) REFERENCES shared_user_services(engine_id, service_id) ON DELETE CASCADE,
  CONSTRAINT shared_user_grants_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id)
);

CREATE INDEX shared_grants_engine ON shared_user_grants (engine_id, next_check);

CREATE TABLE shared_user_jobs (
  task_id TEXT NOT NULL,
  grant_id TEXT NOT NULL,
  version BIGINT NOT NULL,
  operation TEXT NOT NULL,
  base_revision BIGINT DEFAULT 0 NOT NULL,
  CONSTRAINT shared_user_jobs_operation_check CHECK ((operation IN ('ensure', 'revoke', 'inspect'))),
  CONSTRAINT shared_user_jobs_pkey PRIMARY KEY (task_id),
  CONSTRAINT shared_user_jobs_grant_id_fkey FOREIGN KEY (grant_id) REFERENCES shared_user_grants(id) ON DELETE CASCADE,
  CONSTRAINT shared_user_jobs_task_id_fkey FOREIGN KEY (task_id) REFERENCES tasks(id) ON DELETE CASCADE
);

CREATE INDEX shared_jobs_grant ON shared_user_jobs (grant_id, version);

CREATE TABLE shared_grant_quota_cursors (
  grant_id TEXT NOT NULL,
  user_id TEXT NOT NULL,
  version BIGINT NOT NULL,
  generation TEXT NOT NULL,
  uplink BIGINT NOT NULL,
  downlink BIGINT NOT NULL,
  sampled_at TEXT NOT NULL,
  CONSTRAINT shared_grant_quota_cursors_downlink_check CHECK ((downlink >= 0)),
  CONSTRAINT shared_grant_quota_cursors_generation_check CHECK ((length(generation) = 32)),
  CONSTRAINT shared_grant_quota_cursors_uplink_check CHECK ((uplink >= 0)),
  CONSTRAINT shared_grant_quota_cursors_version_check CHECK ((version > 0)),
  CONSTRAINT shared_grant_quota_cursors_pkey PRIMARY KEY (grant_id, version, generation),
  CONSTRAINT shared_grant_quota_cursors_grant_id_fkey FOREIGN KEY (grant_id) REFERENCES shared_user_grants(id) ON DELETE CASCADE,
  CONSTRAINT shared_grant_quota_cursors_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id)
);

CREATE INDEX shared_grant_quota_time ON shared_grant_quota_cursors (grant_id, version, sampled_at);

CREATE TABLE shared_recovery_scans (
  engine_id TEXT NOT NULL,
  scan_id TEXT NOT NULL,
  state TEXT NOT NULL,
  after_id TEXT DEFAULT '' NOT NULL,
  generation TEXT DEFAULT '' NOT NULL,
  active_id TEXT DEFAULT '' NOT NULL,
  base_revision BIGINT DEFAULT 0 NOT NULL,
  page_count INTEGER DEFAULT 0 NOT NULL,
  next_check TEXT DEFAULT '' NOT NULL,
  CONSTRAINT shared_recovery_scans_page_count_check CHECK (((page_count >= 0) AND (page_count <= 64))),
  CONSTRAINT shared_recovery_scans_state_check CHECK ((state IN ('scanning', 'ready'))),
  CONSTRAINT shared_recovery_scans_pkey PRIMARY KEY (engine_id),
  CONSTRAINT shared_recovery_scans_engine_id_fkey FOREIGN KEY (engine_id) REFERENCES engines(id) ON DELETE CASCADE
);

CREATE TABLE shared_recovery_orphans (
  engine_id TEXT NOT NULL,
  grant_id TEXT NOT NULL,
  service_id TEXT NOT NULL,
  version BIGINT NOT NULL,
  scan_id TEXT NOT NULL,
  revoking INTEGER DEFAULT 0 NOT NULL,
  CONSTRAINT shared_recovery_orphans_revoking_check CHECK ((revoking IN (0, 1))),
  CONSTRAINT shared_recovery_orphans_version_check CHECK ((version >= 0)),
  CONSTRAINT shared_recovery_orphans_pkey PRIMARY KEY (engine_id, grant_id),
  CONSTRAINT shared_recovery_orphans_engine_id_fkey FOREIGN KEY (engine_id) REFERENCES shared_recovery_scans(engine_id) ON DELETE CASCADE
);

CREATE TABLE shared_recovery_jobs (
  task_id TEXT NOT NULL,
  engine_id TEXT NOT NULL,
  scan_id TEXT NOT NULL,
  operation TEXT NOT NULL,
  base_revision BIGINT NOT NULL,
  after_id TEXT DEFAULT '' NOT NULL,
  generation TEXT DEFAULT '' NOT NULL,
  grant_id TEXT DEFAULT '' NOT NULL,
  service_id TEXT DEFAULT '' NOT NULL,
  version BIGINT DEFAULT 0 NOT NULL,
  CONSTRAINT shared_recovery_jobs_operation_check CHECK ((operation IN ('list', 'revoke'))),
  CONSTRAINT shared_recovery_jobs_pkey PRIMARY KEY (task_id),
  CONSTRAINT shared_recovery_jobs_engine_id_fkey FOREIGN KEY (engine_id) REFERENCES shared_recovery_scans(engine_id) ON DELETE CASCADE,
  CONSTRAINT shared_recovery_jobs_task_id_fkey FOREIGN KEY (task_id) REFERENCES tasks(id) ON DELETE CASCADE
);

CREATE INDEX shared_recovery_engine_jobs ON shared_recovery_jobs (engine_id, scan_id, task_id);

CREATE TABLE singbox_user_jobs (
  task_id TEXT NOT NULL,
  engine_id TEXT NOT NULL,
  batch_id TEXT NOT NULL,
  action TEXT NOT NULL,
  base_revision BIGINT NOT NULL,
  command_encrypted TEXT NOT NULL,
  reconciled INTEGER NOT NULL,
  next_check TEXT DEFAULT '' NOT NULL,
  CONSTRAINT singbox_user_jobs_action_check CHECK ((action IN ('sync', 'inspect', 'collect', 'settle'))),
  CONSTRAINT singbox_user_jobs_base_revision_check CHECK ((base_revision > 0)),
  CONSTRAINT singbox_user_jobs_batch_id_check CHECK ((length(batch_id) = 32)),
  CONSTRAINT singbox_user_jobs_reconciled_check CHECK ((reconciled IN (0, 1))),
  CONSTRAINT singbox_user_jobs_pkey PRIMARY KEY (task_id),
  CONSTRAINT singbox_user_jobs_engine_id_fkey FOREIGN KEY (engine_id) REFERENCES engines(id) ON DELETE CASCADE,
  CONSTRAINT singbox_user_jobs_task_id_fkey FOREIGN KEY (task_id) REFERENCES tasks(id) ON DELETE CASCADE
);

CREATE UNIQUE INDEX singbox_pending_user_batch ON singbox_user_jobs (engine_id) WHERE ((action = 'sync') AND (reconciled = 0));

CREATE UNIQUE INDEX singbox_user_job_batch ON singbox_user_jobs (engine_id, batch_id) WHERE (action = 'sync');

CREATE TABLE singbox_grant_meters (
  engine_id TEXT NOT NULL,
  service_id TEXT NOT NULL,
  grant_id TEXT NOT NULL,
  user_id TEXT NOT NULL,
  credential_version BIGINT NOT NULL,
  intent_version BIGINT NOT NULL,
  base_revision BIGINT NOT NULL,
  generation TEXT NOT NULL,
  uplink BIGINT NOT NULL,
  downlink BIGINT NOT NULL,
  accounted BIGINT DEFAULT 0 NOT NULL,
  sampled_at TEXT NOT NULL,
  active INTEGER DEFAULT 1 NOT NULL,
  retired INTEGER DEFAULT 0 NOT NULL,
  final INTEGER DEFAULT 0 NOT NULL,
  settled INTEGER DEFAULT 0 NOT NULL,
  gap INTEGER DEFAULT 0 NOT NULL,
  missing INTEGER DEFAULT 0 NOT NULL,
  CONSTRAINT singbox_grant_meters_accounted_check CHECK ((accounted >= 0)),
  CONSTRAINT singbox_grant_meters_active_check CHECK ((active IN (0, 1))),
  CONSTRAINT singbox_grant_meters_base_revision_check CHECK ((base_revision > 0)),
  CONSTRAINT singbox_grant_meters_check CHECK ((intent_version >= credential_version)),
  CONSTRAINT singbox_grant_meters_check1 CHECK (((active = 0) OR (retired = 0))),
  CONSTRAINT singbox_grant_meters_check2 CHECK (((final = 0) OR (retired = 1))),
  CONSTRAINT singbox_grant_meters_check3 CHECK (((settled = 0) OR (final = 1))),
  CONSTRAINT singbox_grant_meters_check4 CHECK (((missing = 0) OR (final = 1))),
  CONSTRAINT singbox_grant_meters_credential_version_check CHECK ((credential_version > 0)),
  CONSTRAINT singbox_grant_meters_downlink_check CHECK ((downlink >= 0)),
  CONSTRAINT singbox_grant_meters_final_check CHECK ((final IN (0, 1))),
  CONSTRAINT singbox_grant_meters_gap_check CHECK ((gap IN (0, 1))),
  CONSTRAINT singbox_grant_meters_generation_check CHECK ((length(generation) = 32)),
  CONSTRAINT singbox_grant_meters_missing_check CHECK ((missing IN (0, 1))),
  CONSTRAINT singbox_grant_meters_retired_check CHECK ((retired IN (0, 1))),
  CONSTRAINT singbox_grant_meters_settled_check CHECK ((settled IN (0, 1))),
  CONSTRAINT singbox_grant_meters_uplink_check CHECK ((uplink >= 0)),
  CONSTRAINT singbox_grant_meters_pkey PRIMARY KEY (grant_id, credential_version, generation),
  CONSTRAINT singbox_grant_meters_engine_id_fkey FOREIGN KEY (engine_id) REFERENCES engines(id) ON DELETE CASCADE,
  CONSTRAINT singbox_grant_meters_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id)
);

CREATE UNIQUE INDEX singbox_active_grant_meter ON singbox_grant_meters (grant_id) WHERE (active = 1);

CREATE INDEX singbox_grant_meter_engine ON singbox_grant_meters (engine_id, final, settled, retired);

CREATE TABLE singbox_meter_collection (
  engine_id TEXT NOT NULL,
  next_check TEXT NOT NULL,
  CONSTRAINT singbox_meter_collection_pkey PRIMARY KEY (engine_id),
  CONSTRAINT singbox_meter_collection_engine_id_fkey FOREIGN KEY (engine_id) REFERENCES engines(id) ON DELETE CASCADE
);

CREATE VIEW quota_subscription_services AS
SELECT s.user_id, l.engine_id, l.service_id, l.assigned_at
FROM subscriptions s
JOIN subscription_service_links l ON l.subscription_id = s.id
JOIN engines e ON e.id = l.engine_id AND e.node_id = l.node_id
WHERE l.invalidated = 0 AND e.name IN ('xray', 'sing-box')
  AND NOT EXISTS (
    SELECT 1 FROM shared_user_services sh
    WHERE sh.engine_id = l.engine_id AND sh.service_id = l.service_id
  );
