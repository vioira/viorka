CREATE TABLE certificates (
  id TEXT NOT NULL,
  name TEXT NOT NULL,
  source TEXT NOT NULL,
  source_dir_key TEXT,
  latest_version BIGINT DEFAULT 1 NOT NULL,
  target_version BIGINT DEFAULT 1 NOT NULL,
  last_scan_error TEXT DEFAULT '' NOT NULL,
  last_scanned_at TEXT DEFAULT '' NOT NULL,
  created_by TEXT DEFAULT '' NOT NULL,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  CONSTRAINT certificates_check CHECK (((target_version >= 1) AND (target_version <= latest_version))),
  CONSTRAINT certificates_check1 CHECK ((((source = 'manual') AND (source_dir_key IS NULL)) OR ((source = 'directory') AND (source_dir_key IS NOT NULL) AND ((length(source_dir_key) >= 1) AND (length(source_dir_key) <= 64))))),
  CONSTRAINT certificates_latest_version_check CHECK ((latest_version >= 1)),
  CONSTRAINT certificates_name_check CHECK (((length(name) >= 1) AND (length(name) <= 128))),
  CONSTRAINT certificates_source_check CHECK ((source IN ('manual', 'directory'))),
  CONSTRAINT certificates_name_key UNIQUE (name),
  CONSTRAINT certificates_pkey PRIMARY KEY (id),
  CONSTRAINT certificates_source_dir_key_key UNIQUE (source_dir_key)
);

CREATE TABLE certificate_versions (
  certificate_id TEXT NOT NULL,
  version BIGINT NOT NULL,
  leaf_sha256 TEXT NOT NULL,
  content_sha256 TEXT NOT NULL,
  subject_cn TEXT DEFAULT '' NOT NULL,
  san_json TEXT NOT NULL,
  issuer TEXT DEFAULT '' NOT NULL,
  serial_number TEXT DEFAULT '' NOT NULL,
  not_before TEXT NOT NULL,
  not_after TEXT NOT NULL,
  fullchain_pem TEXT NOT NULL,
  privkey_encrypted TEXT NOT NULL,
  revoked_at TEXT DEFAULT '' NOT NULL,
  source_note TEXT DEFAULT '' NOT NULL,
  created_by TEXT DEFAULT '' NOT NULL,
  created_at TEXT NOT NULL,
  CONSTRAINT certificate_versions_content_sha256_check CHECK (((length(content_sha256) = 64) AND (content_sha256 ~ '^[0-9a-f]{64}$'))),
  CONSTRAINT certificate_versions_fullchain_pem_check CHECK ((length(fullchain_pem) > 0)),
  CONSTRAINT certificate_versions_leaf_sha256_check CHECK (((length(leaf_sha256) = 64) AND (leaf_sha256 ~ '^[0-9a-f]{64}$'))),
  CONSTRAINT certificate_versions_privkey_encrypted_check CHECK ((length(privkey_encrypted) > 0)),
  CONSTRAINT certificate_versions_san_json_check CHECK ((json_valid(san_json) AND (json_type(san_json) = 'array'))),
  CONSTRAINT certificate_versions_version_check CHECK ((version >= 1)),
  CONSTRAINT certificate_versions_pkey PRIMARY KEY (certificate_id, version),
  CONSTRAINT certificate_versions_certificate_id_fkey FOREIGN KEY (certificate_id) REFERENCES certificates(id) ON DELETE CASCADE
);

CREATE FUNCTION protect_certificate_version() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF (to_jsonb(OLD) - 'revoked_at') IS DISTINCT FROM (to_jsonb(NEW) - 'revoked_at')
    OR (OLD.revoked_at!='' AND OLD.revoked_at!=NEW.revoked_at) THEN
  RAISE EXCEPTION 'certificate version is immutable' USING ERRCODE='23514';
 END IF;
 RETURN NEW;
END;
$$;
CREATE TRIGGER certificate_version_immutable BEFORE UPDATE ON certificate_versions
FOR EACH ROW EXECUTE FUNCTION protect_certificate_version();

CREATE TABLE certificate_node_grants (
  certificate_id TEXT NOT NULL,
  node_id TEXT NOT NULL,
  granted_by TEXT NOT NULL,
  granted_at TEXT NOT NULL,
  CONSTRAINT certificate_node_grants_pkey PRIMARY KEY (certificate_id, node_id),
  CONSTRAINT certificate_node_grants_certificate_id_fkey FOREIGN KEY (certificate_id) REFERENCES certificates(id) ON DELETE CASCADE,
  CONSTRAINT certificate_node_grants_node_id_fkey FOREIGN KEY (node_id) REFERENCES nodes(id) ON DELETE CASCADE
);

CREATE INDEX idx_cert_node_grants_node ON certificate_node_grants (node_id);

CREATE TABLE certificate_deployments (
  certificate_id TEXT NOT NULL,
  node_id TEXT NOT NULL,
  desired_version BIGINT NOT NULL,
  staged_version BIGINT DEFAULT 0 NOT NULL,
  queued_version BIGINT DEFAULT 0 NOT NULL,
  observed_version BIGINT DEFAULT 0 NOT NULL,
  observed_leaf_sha256 TEXT DEFAULT '' NOT NULL,
  state TEXT NOT NULL,
  service_results_json TEXT DEFAULT '[]' NOT NULL,
  attempts INTEGER DEFAULT 0 NOT NULL,
  active_task_id TEXT DEFAULT '' NOT NULL,
  last_error_code TEXT DEFAULT '' NOT NULL,
  last_error_message TEXT DEFAULT '' NOT NULL,
  next_retry_at TEXT DEFAULT '' NOT NULL,
  updated_at TEXT NOT NULL,
  CONSTRAINT certificate_deployments_attempts_check CHECK (((attempts >= 0) AND (attempts <= 10))),
  CONSTRAINT certificate_deployments_desired_version_check CHECK ((desired_version >= 1)),
  CONSTRAINT certificate_deployments_observed_version_check CHECK ((observed_version >= 0)),
  CONSTRAINT certificate_deployments_queued_version_check CHECK ((queued_version >= 0)),
  CONSTRAINT certificate_deployments_service_results_json_check CHECK ((json_valid(service_results_json) AND (json_type(service_results_json) = 'array'))),
  CONSTRAINT certificate_deployments_staged_version_check CHECK ((staged_version >= 0)),
  CONSTRAINT certificate_deployments_state_check CHECK ((state IN ('pending', 'syncing', 'active', 'stopped_ready', 'failed', 'unknown', 'restore_pending'))),
  CONSTRAINT certificate_deployments_pkey PRIMARY KEY (certificate_id, node_id),
  CONSTRAINT certificate_deployments_certificate_id_desired_version_fkey FOREIGN KEY (certificate_id, desired_version) REFERENCES certificate_versions(certificate_id, version),
  CONSTRAINT certificate_deployments_certificate_id_fkey FOREIGN KEY (certificate_id) REFERENCES certificates(id) ON DELETE CASCADE,
  CONSTRAINT certificate_deployments_node_id_fkey FOREIGN KEY (node_id) REFERENCES nodes(id) ON DELETE CASCADE
);

CREATE INDEX idx_cert_deployments_node_state ON certificate_deployments (node_id, state);

CREATE TABLE certificate_scan_settings (
  id INTEGER NOT NULL,
  enabled INTEGER DEFAULT 1 NOT NULL,
  daily_time TEXT DEFAULT '03:30' NOT NULL,
  timezone TEXT DEFAULT 'UTC' NOT NULL,
  last_scheduled_slot TEXT DEFAULT '' NOT NULL,
  last_scan_at TEXT DEFAULT '' NOT NULL,
  next_scan_at TEXT DEFAULT '' NOT NULL,
  revision BIGINT DEFAULT 1 NOT NULL,
  updated_by TEXT DEFAULT '' NOT NULL,
  updated_at TEXT NOT NULL,
  CONSTRAINT certificate_scan_settings_enabled_check CHECK ((enabled IN (0, 1))),
  CONSTRAINT certificate_scan_settings_id_check CHECK ((id = 1)),
  CONSTRAINT certificate_scan_settings_revision_check CHECK ((revision >= 1)),
  CONSTRAINT certificate_scan_settings_timezone_check CHECK ((timezone NOT IN ('', 'Local'))),
  CONSTRAINT certificate_scan_settings_pkey PRIMARY KEY (id)
);

INSERT INTO certificate_scan_settings (id, enabled, daily_time, timezone, last_scheduled_slot, last_scan_at, next_scan_at, revision, updated_by, updated_at) VALUES
  (1, 1, '03:30', 'UTC', '', '', '', 1, '', to_char(CURRENT_TIMESTAMP AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.US"Z"'));

CREATE TABLE certificate_scan_runs (
  id TEXT NOT NULL,
  trigger TEXT NOT NULL,
  status TEXT NOT NULL,
  total_dirs INTEGER NOT NULL,
  updated_count INTEGER NOT NULL,
  unchanged_count INTEGER NOT NULL,
  failed_count INTEGER NOT NULL,
  started_at TEXT NOT NULL,
  finished_at TEXT NOT NULL,
  triggered_by TEXT NOT NULL,
  CONSTRAINT certificate_scan_runs_failed_count_check CHECK ((failed_count >= 0)),
  CONSTRAINT certificate_scan_runs_status_check CHECK ((status IN ('succeeded', 'partial_failed', 'failed'))),
  CONSTRAINT certificate_scan_runs_total_dirs_check CHECK ((total_dirs >= 0)),
  CONSTRAINT certificate_scan_runs_trigger_check CHECK ((trigger IN ('scheduled', 'manual', 'catchup', 'restore_recovery'))),
  CONSTRAINT certificate_scan_runs_unchanged_count_check CHECK ((unchanged_count >= 0)),
  CONSTRAINT certificate_scan_runs_updated_count_check CHECK ((updated_count >= 0)),
  CONSTRAINT certificate_scan_runs_pkey PRIMARY KEY (id)
);

CREATE TABLE certificate_scan_items (
  run_id TEXT NOT NULL,
  source_dir_key TEXT NOT NULL,
  certificate_id TEXT,
  outcome TEXT NOT NULL,
  version BIGINT DEFAULT 0 NOT NULL,
  leaf_sha256 TEXT DEFAULT '' NOT NULL,
  error_code TEXT DEFAULT '' NOT NULL,
  error_message TEXT DEFAULT '' NOT NULL,
  CONSTRAINT certificate_scan_items_outcome_check CHECK ((outcome IN ('created', 'updated', 'unchanged', 'failed'))),
  CONSTRAINT certificate_scan_items_version_check CHECK ((version >= 0)),
  CONSTRAINT certificate_scan_items_pkey PRIMARY KEY (run_id, source_dir_key),
  CONSTRAINT certificate_scan_items_certificate_id_fkey FOREIGN KEY (certificate_id) REFERENCES certificates(id) ON DELETE SET NULL,
  CONSTRAINT certificate_scan_items_run_id_fkey FOREIGN KEY (run_id) REFERENCES certificate_scan_runs(id) ON DELETE CASCADE
);

CREATE TABLE certificate_alerts (
  id TEXT NOT NULL,
  kind TEXT NOT NULL,
  subject TEXT NOT NULL,
  node_id TEXT,
  state TEXT NOT NULL,
  title TEXT NOT NULL,
  message TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  CONSTRAINT certificate_alerts_kind_check CHECK ((kind IN ('certificate_import_failed', 'certificate_deploy_failed', 'certificate_expiring'))),
  CONSTRAINT certificate_alerts_state_check CHECK ((state IN ('trigger', 'recovery'))),
  CONSTRAINT certificate_alerts_kind_subject_key UNIQUE (kind, subject),
  CONSTRAINT certificate_alerts_pkey PRIMARY KEY (id),
  CONSTRAINT certificate_alerts_node_id_fkey FOREIGN KEY (node_id) REFERENCES nodes(id) ON DELETE CASCADE
);

CREATE INDEX certificate_alerts_recent ON certificate_alerts (updated_at DESC, id);
