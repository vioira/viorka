CREATE TABLE users (
  id TEXT NOT NULL PRIMARY KEY,
  username TEXT NOT NULL UNIQUE,
  password_hash TEXT,
  role TEXT NOT NULL DEFAULT 'admin' CHECK(role IN ('admin','operator','viewer','member')),
  created_at TEXT NOT NULL,
  email TEXT NOT NULL DEFAULT '',
  disabled INTEGER NOT NULL DEFAULT 0 CHECK(disabled IN (0,1)),
  allocation_version BIGINT NOT NULL DEFAULT 0 CHECK(allocation_version>=0),
  CONSTRAINT users_password_role_check CHECK ((role = 'member') = (password_hash IS NULL))
);

CREATE INDEX users_member_created ON users(created_at DESC, id DESC) WHERE role = 'member';

CREATE TABLE member_tags (
  id TEXT NOT NULL PRIMARY KEY,
  name TEXT NOT NULL CHECK(length(name)>=1 AND length(name)<=32),
  tone TEXT NOT NULL DEFAULT 'neutral' CHECK(tone IN ('neutral','success','info','warning','danger')),
  created_at TEXT NOT NULL
) STRICT;

CREATE UNIQUE INDEX idx_member_tags_name_lower ON member_tags(lower(name));

CREATE TABLE member_tag_bindings (
  user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  tag_id TEXT NOT NULL REFERENCES member_tags(id) ON DELETE CASCADE,
  created_at TEXT NOT NULL,
  PRIMARY KEY(user_id,tag_id)
) STRICT;

CREATE INDEX idx_member_tag_bindings_tag ON member_tag_bindings(tag_id,user_id);

CREATE TABLE user_invitations (
  id TEXT NOT NULL PRIMARY KEY,
  token_hash TEXT NOT NULL UNIQUE,
  username TEXT NOT NULL UNIQUE,
  email TEXT NOT NULL,
  role TEXT NOT NULL CHECK(role IN ('admin','operator','viewer')),
  expires_at TEXT NOT NULL,
  created_by TEXT NOT NULL REFERENCES users(id)
);

CREATE TABLE web_sessions (
  token_hash TEXT NOT NULL PRIMARY KEY,
  user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  csrf_token TEXT NOT NULL,
  expires_at TEXT NOT NULL
);

CREATE INDEX idx_web_sessions_expiry ON web_sessions(expires_at);

CREATE TABLE login_history (
  id TEXT NOT NULL PRIMARY KEY,
  token_hash TEXT NOT NULL UNIQUE,
  user_id TEXT NOT NULL REFERENCES users(id),
  method TEXT NOT NULL,
  source TEXT NOT NULL,
  user_agent TEXT NOT NULL,
  first_ip TEXT NOT NULL,
  latest_ip TEXT NOT NULL,
  created_at TEXT NOT NULL,
  last_active_at TEXT NOT NULL,
  expires_at TEXT NOT NULL,
  ended_at TEXT NOT NULL DEFAULT '',
  end_reason TEXT NOT NULL DEFAULT ''
);

CREATE INDEX login_history_user ON login_history(user_id,created_at DESC,id DESC);

CREATE TRIGGER web_session_ended AFTER DELETE ON web_sessions BEGIN
 UPDATE login_history SET ended_at=CASE WHEN expires_at<=strftime('%Y-%m-%dT%H:%M:%f000000Z','now') THEN expires_at ELSE strftime('%Y-%m-%dT%H:%M:%f000000Z','now') END,
 end_reason=CASE WHEN expires_at<=strftime('%Y-%m-%dT%H:%M:%f000000Z','now') THEN 'expired' ELSE 'revoked' END WHERE token_hash=OLD.token_hash AND ended_at='';
END;

CREATE TABLE login_ips (
  session_id TEXT NOT NULL REFERENCES login_history(id) ON DELETE CASCADE,
  ip TEXT NOT NULL,
  first_used_at TEXT NOT NULL,
  last_used_at TEXT NOT NULL,
  PRIMARY KEY(session_id,ip)
);

CREATE TABLE passkeys (
  id TEXT NOT NULL PRIMARY KEY,
  user_id TEXT NOT NULL REFERENCES users(id),
  name TEXT NOT NULL,
  credential TEXT NOT NULL,
  created_at TEXT NOT NULL,
  last_used_at TEXT NOT NULL DEFAULT ''
);

CREATE INDEX passkeys_user ON passkeys(user_id);

CREATE TABLE webauthn_challenges (
  token_hash TEXT NOT NULL PRIMARY KEY,
  user_id TEXT NOT NULL REFERENCES users(id),
  kind TEXT NOT NULL,
  binding TEXT NOT NULL,
  data TEXT NOT NULL,
  expires_at TEXT NOT NULL
);

CREATE TABLE audit_logs (
  id TEXT NOT NULL PRIMARY KEY,
  actor_id TEXT REFERENCES users(id),
  action TEXT NOT NULL,
  resource_type TEXT NOT NULL,
  resource_id TEXT,
  source_ip TEXT,
  summary_json TEXT NOT NULL DEFAULT '{}',
  created_at TEXT NOT NULL
);

CREATE INDEX idx_audit_logs_created ON audit_logs(created_at);
