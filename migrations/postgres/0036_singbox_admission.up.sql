-- A reversible traffic hold has its own sequence. The base engine revision
-- and the credential version do not advance when a limit changes.
ALTER TABLE nodes ADD COLUMN singbox_admission_capable INTEGER NOT NULL DEFAULT 0
  CHECK (singbox_admission_capable IN (0,1));

-- A final counter can arrive after unlink and removal of the gate.
ALTER TABLE singbox_grant_meters ADD COLUMN held_at_retirement INTEGER NOT NULL DEFAULT 0
  CHECK (held_at_retirement IN (0,1));

CREATE TABLE singbox_admission (
  engine_id TEXT PRIMARY KEY NOT NULL REFERENCES engines(id) ON DELETE CASCADE,
  sequence BIGINT NOT NULL CHECK (sequence BETWEEN 1 AND 9007199254740991),
  observed_sequence BIGINT NOT NULL DEFAULT 0 CHECK (observed_sequence BETWEEN 0 AND 9007199254740991),
  unprotected_checks INTEGER NOT NULL DEFAULT 0 CHECK (unprotected_checks BETWEEN 0 AND 2),
  confirmed_sequence BIGINT NOT NULL DEFAULT 0 CHECK (confirmed_sequence BETWEEN 0 AND sequence),
  base_revision BIGINT NOT NULL CHECK (base_revision>0),
  policy_encrypted TEXT NOT NULL CHECK (policy_encrypted!=''),
  policy_sha256 TEXT NOT NULL CHECK (length(policy_sha256)=64),
  phase TEXT NOT NULL CHECK (phase IN ('apply','inspect','retry','confirmed')),
  task_id TEXT NOT NULL DEFAULT '',
  last_error TEXT NOT NULL DEFAULT '',
  next_check TEXT NOT NULL DEFAULT ''
);
CREATE UNIQUE INDEX singbox_admission_task ON singbox_admission(task_id) WHERE task_id!='';

-- Keep the union of requested and last confirmed holds until a matching
-- receipt. Distribution is fenced immediately, billing ends on confirmation.
CREATE TABLE singbox_admission_blocks (
  engine_id TEXT NOT NULL REFERENCES singbox_admission(engine_id) ON DELETE CASCADE,
  service_id TEXT NOT NULL DEFAULT '',
  grant_id TEXT NOT NULL DEFAULT '',
  reason TEXT NOT NULL,
  assignment TEXT NOT NULL DEFAULT '',
  intent_version BIGINT NOT NULL DEFAULT 0,
  credential_version BIGINT NOT NULL DEFAULT 0,
  requested INTEGER NOT NULL CHECK (requested IN (0,1)),
  confirmed INTEGER NOT NULL DEFAULT 0 CHECK (confirmed IN (0,1)),
  CHECK ((service_id!='' AND grant_id='') OR (service_id='' AND grant_id!='')),
  PRIMARY KEY(engine_id,service_id,grant_id)
);
CREATE INDEX singbox_admission_grant ON singbox_admission_blocks(grant_id) WHERE grant_id!='';
