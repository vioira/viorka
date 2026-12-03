CREATE TABLE user_quotas (
  user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  kind TEXT NOT NULL CHECK(kind IN ('relay','subscription')),
  limit_bytes BIGINT NOT NULL DEFAULT 0 CHECK(limit_bytes>=0),
  used_bytes BIGINT NOT NULL DEFAULT 0 CHECK(used_bytes>=0),
  reset_day INTEGER NOT NULL DEFAULT 1 CHECK(reset_day BETWEEN 1 AND 31),
  expires_at TEXT NOT NULL DEFAULT '',
  period_start TEXT NOT NULL DEFAULT '',
  PRIMARY KEY(user_id,kind)
);

CREATE TABLE service_quota_cursors (
  engine_id TEXT NOT NULL REFERENCES engines(id) ON DELETE CASCADE,
  service_id TEXT NOT NULL,
  user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  kind TEXT NOT NULL CHECK(kind IN ('relay','subscription')),
  counter_epoch TEXT NOT NULL,
  total_bytes BIGINT NOT NULL CHECK(total_bytes>=0),
  sampled_at TEXT NOT NULL,
  assigned_at TEXT NOT NULL,
  PRIMARY KEY(engine_id,service_id)
);

CREATE TABLE quota_service_masks (
  engine_id TEXT NOT NULL REFERENCES engines(id) ON DELETE CASCADE,
  service_id TEXT NOT NULL,
  PRIMARY KEY(engine_id,service_id)
);

CREATE TABLE shared_user_services (
  engine_id TEXT NOT NULL REFERENCES engines(id) ON DELETE CASCADE,
  service_id TEXT NOT NULL,
  PRIMARY KEY(engine_id,service_id)
);

CREATE TABLE shared_user_grants (
  id TEXT NOT NULL PRIMARY KEY,
  user_id TEXT NOT NULL REFERENCES users(id),
  engine_id TEXT NOT NULL,
  service_id TEXT NOT NULL,
  version BIGINT NOT NULL CHECK(version>0),
  credential_encrypted TEXT NOT NULL,
  linked INTEGER NOT NULL CHECK(linked IN (0,1)),
  desired_present INTEGER NOT NULL CHECK(desired_present IN (0,1)),
  observed_version BIGINT NOT NULL DEFAULT 0,
  observed_revision BIGINT NOT NULL DEFAULT 0,
  observed_present INTEGER NOT NULL DEFAULT 0 CHECK(observed_present IN (0,1)),
  restore_pending INTEGER NOT NULL DEFAULT 0 CHECK(restore_pending IN (0,1)),
  last_error TEXT NOT NULL DEFAULT '',
  next_check TEXT NOT NULL DEFAULT '',
  credential_version BIGINT NOT NULL DEFAULT 1 CHECK(credential_version>0 AND credential_version<=version),
  UNIQUE(user_id,engine_id,service_id),
  FOREIGN KEY(engine_id,service_id) REFERENCES shared_user_services(engine_id,service_id) ON DELETE CASCADE
);

CREATE INDEX shared_grants_engine ON shared_user_grants(engine_id,next_check);

CREATE TABLE shared_user_jobs (
  task_id TEXT NOT NULL PRIMARY KEY REFERENCES tasks(id) ON DELETE CASCADE,
  grant_id TEXT NOT NULL REFERENCES shared_user_grants(id) ON DELETE CASCADE,
  version BIGINT NOT NULL,
  operation TEXT NOT NULL CHECK(operation IN ('ensure','revoke','inspect')),
  base_revision BIGINT NOT NULL DEFAULT 0
);

CREATE INDEX shared_jobs_grant ON shared_user_jobs(grant_id,version);

CREATE TABLE shared_grant_quota_cursors (
  grant_id TEXT NOT NULL REFERENCES shared_user_grants(id) ON DELETE CASCADE,
  user_id TEXT NOT NULL REFERENCES users(id),
  version BIGINT NOT NULL CHECK(version>0),
  generation TEXT NOT NULL CHECK(length(generation)=32),
  uplink BIGINT NOT NULL CHECK(uplink>=0),
  downlink BIGINT NOT NULL CHECK(downlink>=0),
  sampled_at TEXT NOT NULL,
  PRIMARY KEY(grant_id,version,generation)
);

CREATE INDEX shared_grant_quota_time ON shared_grant_quota_cursors(grant_id,version,sampled_at);

CREATE TABLE shared_recovery_scans (
  engine_id TEXT NOT NULL PRIMARY KEY REFERENCES engines(id) ON DELETE CASCADE,
  scan_id TEXT NOT NULL,
  state TEXT NOT NULL CHECK(state IN ('scanning','ready')),
  after_id TEXT NOT NULL DEFAULT '',
  generation TEXT NOT NULL DEFAULT '',
  active_id TEXT NOT NULL DEFAULT '',
  base_revision BIGINT NOT NULL DEFAULT 0,
  page_count INTEGER NOT NULL DEFAULT 0 CHECK(page_count BETWEEN 0 AND 64),
  next_check TEXT NOT NULL DEFAULT ''
);

CREATE TABLE shared_recovery_orphans (
  engine_id TEXT NOT NULL REFERENCES shared_recovery_scans(engine_id) ON DELETE CASCADE,
  grant_id TEXT NOT NULL,
  service_id TEXT NOT NULL,
  version BIGINT NOT NULL CHECK(version>=0),
  scan_id TEXT NOT NULL,
  revoking INTEGER NOT NULL DEFAULT 0 CHECK(revoking IN (0,1)),
  PRIMARY KEY(engine_id,grant_id)
);

CREATE TABLE shared_recovery_jobs (
  task_id TEXT NOT NULL PRIMARY KEY REFERENCES tasks(id) ON DELETE CASCADE,
  engine_id TEXT NOT NULL REFERENCES shared_recovery_scans(engine_id) ON DELETE CASCADE,
  scan_id TEXT NOT NULL,
  operation TEXT NOT NULL CHECK(operation IN ('list','revoke')),
  base_revision BIGINT NOT NULL,
  after_id TEXT NOT NULL DEFAULT '',
  generation TEXT NOT NULL DEFAULT '',
  grant_id TEXT NOT NULL DEFAULT '',
  service_id TEXT NOT NULL DEFAULT '',
  version BIGINT NOT NULL DEFAULT 0
);

CREATE INDEX shared_recovery_engine_jobs ON shared_recovery_jobs(engine_id,scan_id,task_id);

CREATE TABLE singbox_user_jobs (
  task_id TEXT NOT NULL PRIMARY KEY REFERENCES tasks(id) ON DELETE CASCADE,
  engine_id TEXT NOT NULL REFERENCES engines(id) ON DELETE CASCADE,
  batch_id TEXT NOT NULL CHECK(length(batch_id)=32),
  action TEXT NOT NULL CHECK(action IN ('sync','inspect','collect','settle')),
  base_revision BIGINT NOT NULL CHECK(base_revision>0),
  command_encrypted TEXT NOT NULL,
  reconciled INTEGER NOT NULL CHECK(reconciled IN (0,1)),
  next_check TEXT NOT NULL DEFAULT ''
);

CREATE UNIQUE INDEX singbox_pending_user_batch ON singbox_user_jobs(engine_id) WHERE action='sync' AND reconciled=0;

CREATE UNIQUE INDEX singbox_user_job_batch ON singbox_user_jobs(engine_id,batch_id) WHERE action='sync';

CREATE TABLE singbox_grant_meters (
  engine_id TEXT NOT NULL REFERENCES engines(id) ON DELETE CASCADE,
  service_id TEXT NOT NULL,
  grant_id TEXT NOT NULL,
  user_id TEXT NOT NULL REFERENCES users(id),
  credential_version BIGINT NOT NULL CHECK(credential_version>0),
  intent_version BIGINT NOT NULL CHECK(intent_version>=credential_version),
  base_revision BIGINT NOT NULL CHECK(base_revision>0),
  generation TEXT NOT NULL CHECK(length(generation)=32),
  uplink BIGINT NOT NULL CHECK(uplink>=0),
  downlink BIGINT NOT NULL CHECK(downlink>=0),
  accounted BIGINT NOT NULL DEFAULT 0 CHECK(accounted>=0),
  sampled_at TEXT NOT NULL,
  active INTEGER NOT NULL DEFAULT 1 CHECK(active IN (0,1)),
  retired INTEGER NOT NULL DEFAULT 0 CHECK(retired IN (0,1)),
  final INTEGER NOT NULL DEFAULT 0 CHECK(final IN (0,1)),
  settled INTEGER NOT NULL DEFAULT 0 CHECK(settled IN (0,1)),
  gap INTEGER NOT NULL DEFAULT 0 CHECK(gap IN (0,1)),
  missing INTEGER NOT NULL DEFAULT 0 CHECK(missing IN (0,1)),
  PRIMARY KEY(grant_id,credential_version,generation),
  CHECK(active=0 OR retired=0),
  CHECK(final=0 OR retired=1),
  CHECK(settled=0 OR final=1),
  CHECK(missing=0 OR final=1)
);

CREATE UNIQUE INDEX singbox_active_grant_meter ON singbox_grant_meters(grant_id) WHERE active=1;

CREATE INDEX singbox_grant_meter_engine ON singbox_grant_meters(engine_id,final,settled,retired);

CREATE TABLE singbox_meter_collection (
  engine_id TEXT NOT NULL PRIMARY KEY REFERENCES engines(id) ON DELETE CASCADE,
  next_check TEXT NOT NULL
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
