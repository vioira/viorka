ALTER TABLE nodes ADD COLUMN certificate_capable INTEGER NOT NULL DEFAULT 0 CHECK(certificate_capable IN (0,1));
ALTER TABLE engine_targets ADD COLUMN requires_certificate INTEGER NOT NULL DEFAULT 0 CHECK(requires_certificate IN (0,1));
ALTER TABLE engine_operations ADD COLUMN requires_certificate INTEGER NOT NULL DEFAULT 0 CHECK(requires_certificate IN (0,1));

CREATE TABLE certificates (
 id TEXT PRIMARY KEY NOT NULL,
 name TEXT NOT NULL UNIQUE CHECK(length(name) BETWEEN 1 AND 128),
 source TEXT NOT NULL CHECK(source IN ('manual','directory')),
 source_dir_key TEXT UNIQUE,
 latest_version INTEGER NOT NULL DEFAULT 1 CHECK(latest_version >= 1),
 target_version INTEGER NOT NULL DEFAULT 1 CHECK(target_version BETWEEN 1 AND latest_version),
 last_scan_error TEXT NOT NULL DEFAULT '',
 last_scanned_at TEXT NOT NULL DEFAULT '',
 created_by TEXT NOT NULL DEFAULT '',
 created_at TEXT NOT NULL,
 updated_at TEXT NOT NULL,
 CHECK((source='manual' AND source_dir_key IS NULL) OR
       (source='directory' AND source_dir_key IS NOT NULL AND length(source_dir_key) BETWEEN 1 AND 64))
);

CREATE TABLE certificate_versions (
 certificate_id TEXT NOT NULL REFERENCES certificates(id) ON DELETE CASCADE,
 version INTEGER NOT NULL CHECK(version >= 1),
 leaf_sha256 TEXT NOT NULL CHECK(length(leaf_sha256)=64 AND leaf_sha256 NOT GLOB '*[^0-9a-f]*'),
 content_sha256 TEXT NOT NULL CHECK(length(content_sha256)=64 AND content_sha256 NOT GLOB '*[^0-9a-f]*'),
 subject_cn TEXT NOT NULL DEFAULT '',
 san_json TEXT NOT NULL CHECK(json_valid(san_json) AND json_type(san_json)='array'),
 issuer TEXT NOT NULL DEFAULT '',
 serial_number TEXT NOT NULL DEFAULT '',
 not_before TEXT NOT NULL,
 not_after TEXT NOT NULL,
 fullchain_pem TEXT NOT NULL CHECK(length(fullchain_pem)>0),
 privkey_encrypted TEXT NOT NULL CHECK(length(privkey_encrypted)>0),
 revoked_at TEXT NOT NULL DEFAULT '',
 source_note TEXT NOT NULL DEFAULT '',
 created_by TEXT NOT NULL DEFAULT '',
 created_at TEXT NOT NULL,
 PRIMARY KEY(certificate_id,version)
);

CREATE TRIGGER certificate_version_immutable BEFORE UPDATE ON certificate_versions
WHEN (OLD.certificate_id,OLD.version,OLD.leaf_sha256,OLD.content_sha256,
  OLD.subject_cn,OLD.san_json,OLD.issuer,OLD.serial_number,
  OLD.not_before,OLD.not_after,OLD.fullchain_pem,OLD.privkey_encrypted,
  OLD.source_note,OLD.created_by,OLD.created_at)
 IS NOT (NEW.certificate_id,NEW.version,NEW.leaf_sha256,NEW.content_sha256,
  NEW.subject_cn,NEW.san_json,NEW.issuer,NEW.serial_number,
  NEW.not_before,NEW.not_after,NEW.fullchain_pem,NEW.privkey_encrypted,
  NEW.source_note,NEW.created_by,NEW.created_at)
 OR (OLD.revoked_at!='' AND OLD.revoked_at!=NEW.revoked_at) BEGIN
 SELECT RAISE(ABORT,'certificate version is immutable');
END;

CREATE TABLE certificate_node_grants (
 certificate_id TEXT NOT NULL REFERENCES certificates(id) ON DELETE CASCADE,
 node_id TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
 granted_by TEXT NOT NULL,
 granted_at TEXT NOT NULL,
 PRIMARY KEY(certificate_id,node_id)
);
CREATE INDEX idx_cert_node_grants_node ON certificate_node_grants(node_id);

CREATE TABLE certificate_deployments (
 certificate_id TEXT NOT NULL REFERENCES certificates(id) ON DELETE CASCADE,
 node_id TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
 desired_version INTEGER NOT NULL CHECK(desired_version >= 1),
 staged_version INTEGER NOT NULL DEFAULT 0 CHECK(staged_version >= 0),
 queued_version INTEGER NOT NULL DEFAULT 0 CHECK(queued_version >= 0),
 observed_version INTEGER NOT NULL DEFAULT 0 CHECK(observed_version >= 0),
 observed_leaf_sha256 TEXT NOT NULL DEFAULT '',
 state TEXT NOT NULL CHECK(state IN ('pending','syncing','active','stopped_ready','failed','unknown','restore_pending')),
 service_results_json TEXT NOT NULL DEFAULT '[]' CHECK(json_valid(service_results_json) AND json_type(service_results_json)='array'),
 attempts INTEGER NOT NULL DEFAULT 0 CHECK(attempts BETWEEN 0 AND 10),
 active_task_id TEXT NOT NULL DEFAULT '',
 last_error_code TEXT NOT NULL DEFAULT '',
 last_error_message TEXT NOT NULL DEFAULT '',
 next_retry_at TEXT NOT NULL DEFAULT '',
 updated_at TEXT NOT NULL,
 PRIMARY KEY(certificate_id,node_id),
 FOREIGN KEY(certificate_id,desired_version) REFERENCES certificate_versions(certificate_id,version)
);
CREATE INDEX idx_cert_deployments_node_state ON certificate_deployments(node_id,state);

CREATE TABLE certificate_scan_settings (
 id INTEGER PRIMARY KEY CHECK(id=1),
 enabled INTEGER NOT NULL DEFAULT 1 CHECK(enabled IN (0,1)),
 daily_time TEXT NOT NULL DEFAULT '03:30',
 timezone TEXT NOT NULL DEFAULT 'UTC' CHECK(timezone NOT IN ('','Local')),
 last_scheduled_slot TEXT NOT NULL DEFAULT '',
 last_scan_at TEXT NOT NULL DEFAULT '',
 next_scan_at TEXT NOT NULL DEFAULT '',
 revision INTEGER NOT NULL DEFAULT 1 CHECK(revision >= 1),
 updated_by TEXT NOT NULL DEFAULT '',
 updated_at TEXT NOT NULL
);
INSERT INTO certificate_scan_settings(id,updated_at) VALUES(1,strftime('%Y-%m-%dT%H:%M:%fZ','now'));

CREATE TABLE certificate_scan_runs (
 id TEXT PRIMARY KEY NOT NULL,
 trigger TEXT NOT NULL CHECK(trigger IN ('scheduled','manual','catchup','restore_recovery')),
 status TEXT NOT NULL CHECK(status IN ('succeeded','partial_failed','failed')),
 total_dirs INTEGER NOT NULL CHECK(total_dirs >= 0),
 updated_count INTEGER NOT NULL CHECK(updated_count >= 0),
 unchanged_count INTEGER NOT NULL CHECK(unchanged_count >= 0),
 failed_count INTEGER NOT NULL CHECK(failed_count >= 0),
 started_at TEXT NOT NULL,
 finished_at TEXT NOT NULL,
 triggered_by TEXT NOT NULL
);

CREATE TABLE certificate_scan_items (
 run_id TEXT NOT NULL REFERENCES certificate_scan_runs(id) ON DELETE CASCADE,
 source_dir_key TEXT NOT NULL,
 certificate_id TEXT REFERENCES certificates(id) ON DELETE SET NULL,
 outcome TEXT NOT NULL CHECK(outcome IN ('created','updated','unchanged','failed')),
 version INTEGER NOT NULL DEFAULT 0 CHECK(version >= 0),
 leaf_sha256 TEXT NOT NULL DEFAULT '',
 error_code TEXT NOT NULL DEFAULT '',
 error_message TEXT NOT NULL DEFAULT '',
 PRIMARY KEY(run_id,source_dir_key)
);

CREATE TABLE certificate_alerts (
 id TEXT PRIMARY KEY NOT NULL,
 kind TEXT NOT NULL CHECK(kind IN ('certificate_import_failed','certificate_deploy_failed','certificate_expiring')),
 subject TEXT NOT NULL,
 node_id TEXT REFERENCES nodes(id) ON DELETE CASCADE,
 state TEXT NOT NULL CHECK(state IN ('trigger','recovery')),
 title TEXT NOT NULL,
 message TEXT NOT NULL,
 updated_at TEXT NOT NULL,
 UNIQUE(kind,subject)
);
CREATE INDEX certificate_alerts_recent ON certificate_alerts(updated_at DESC,id);
