CREATE TABLE users (
  id TEXT NOT NULL,
  username TEXT NOT NULL,
  password_hash TEXT,
  role TEXT DEFAULT 'admin' NOT NULL,
  created_at TEXT NOT NULL,
  email TEXT DEFAULT '' NOT NULL,
  disabled BIGINT DEFAULT 0 NOT NULL,
  allocation_version BIGINT DEFAULT 0 NOT NULL,
  CONSTRAINT users_allocation_version_check CHECK ((allocation_version >= 0)),
  CONSTRAINT users_disabled_check CHECK ((disabled IN ((0)::bigint, (1)::bigint))),
  CONSTRAINT users_password_role_check CHECK ((role = 'member') = (password_hash IS NULL)),
  CONSTRAINT users_role_check CHECK ((role IN ('admin', 'operator', 'viewer', 'member'))),
  CONSTRAINT users_pkey PRIMARY KEY (id),
  CONSTRAINT users_username_key UNIQUE (username)
);

CREATE INDEX users_member_created ON users(created_at DESC, id DESC) WHERE role = 'member';

CREATE TABLE member_tags (
  id TEXT NOT NULL,
  name TEXT NOT NULL,
  tone TEXT DEFAULT 'neutral' NOT NULL,
  created_at TEXT NOT NULL,
  CONSTRAINT member_tags_name_check CHECK (((length(name) >= 1) AND (length(name) <= 32))),
  CONSTRAINT member_tags_tone_check CHECK ((tone IN ('neutral', 'success', 'info', 'warning', 'danger'))),
  CONSTRAINT member_tags_pkey PRIMARY KEY (id)
);

CREATE UNIQUE INDEX idx_member_tags_name_lower ON member_tags (lower(name));

CREATE TABLE member_tag_bindings (
  user_id TEXT NOT NULL,
  tag_id TEXT NOT NULL,
  created_at TEXT NOT NULL,
  CONSTRAINT member_tag_bindings_pkey PRIMARY KEY (user_id, tag_id),
  CONSTRAINT member_tag_bindings_tag_id_fkey FOREIGN KEY (tag_id) REFERENCES member_tags(id) ON DELETE CASCADE,
  CONSTRAINT member_tag_bindings_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
);

CREATE INDEX idx_member_tag_bindings_tag ON member_tag_bindings (tag_id, user_id);

CREATE TABLE user_invitations (
  id TEXT NOT NULL,
  token_hash TEXT NOT NULL,
  username TEXT NOT NULL,
  email TEXT NOT NULL,
  role TEXT NOT NULL,
  expires_at TEXT NOT NULL,
  created_by TEXT NOT NULL,
  CONSTRAINT user_invitations_role_check CHECK ((role IN ('admin', 'operator', 'viewer'))),
  CONSTRAINT user_invitations_pkey PRIMARY KEY (id),
  CONSTRAINT user_invitations_token_hash_key UNIQUE (token_hash),
  CONSTRAINT user_invitations_username_key UNIQUE (username),
  CONSTRAINT user_invitations_created_by_fkey FOREIGN KEY (created_by) REFERENCES users(id)
);

CREATE TABLE web_sessions (
  token_hash TEXT NOT NULL,
  user_id TEXT NOT NULL,
  csrf_token TEXT NOT NULL,
  expires_at TEXT NOT NULL,
  CONSTRAINT web_sessions_pkey PRIMARY KEY (token_hash),
  CONSTRAINT web_sessions_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
);

CREATE INDEX idx_web_sessions_expiry ON web_sessions (expires_at);

CREATE TABLE login_history (
  id TEXT NOT NULL,
  token_hash TEXT NOT NULL,
  user_id TEXT NOT NULL,
  method TEXT NOT NULL,
  source TEXT NOT NULL,
  user_agent TEXT NOT NULL,
  first_ip TEXT NOT NULL,
  latest_ip TEXT NOT NULL,
  created_at TEXT NOT NULL,
  last_active_at TEXT NOT NULL,
  expires_at TEXT NOT NULL,
  ended_at TEXT DEFAULT '' NOT NULL,
  end_reason TEXT DEFAULT '' NOT NULL,
  CONSTRAINT login_history_pkey PRIMARY KEY (id),
  CONSTRAINT login_history_token_hash_key UNIQUE (token_hash),
  CONSTRAINT login_history_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id)
);

CREATE INDEX login_history_user ON login_history (user_id, created_at DESC, id DESC);

CREATE FUNCTION end_web_session() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE ended text := to_char(clock_timestamp() AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS.US"000Z"');
BEGIN
 UPDATE login_history SET ended_at=CASE WHEN expires_at<=ended THEN expires_at ELSE ended END,
 end_reason=CASE WHEN expires_at<=ended THEN 'expired' ELSE 'revoked' END WHERE token_hash=OLD.token_hash AND ended_at='';
 RETURN OLD;
END;
$$;
CREATE TRIGGER web_session_ended AFTER DELETE ON web_sessions FOR EACH ROW EXECUTE FUNCTION end_web_session();

CREATE TABLE login_ips (
  session_id TEXT NOT NULL,
  ip TEXT NOT NULL,
  first_used_at TEXT NOT NULL,
  last_used_at TEXT NOT NULL,
  CONSTRAINT login_ips_pkey PRIMARY KEY (session_id, ip),
  CONSTRAINT login_ips_session_id_fkey FOREIGN KEY (session_id) REFERENCES login_history(id) ON DELETE CASCADE
);

CREATE TABLE passkeys (
  id TEXT NOT NULL,
  user_id TEXT NOT NULL,
  name TEXT NOT NULL,
  credential TEXT NOT NULL,
  created_at TEXT NOT NULL,
  last_used_at TEXT DEFAULT '' NOT NULL,
  CONSTRAINT passkeys_pkey PRIMARY KEY (id),
  CONSTRAINT passkeys_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id)
);

CREATE INDEX passkeys_user ON passkeys (user_id);

CREATE TABLE webauthn_challenges (
  token_hash TEXT NOT NULL,
  user_id TEXT NOT NULL,
  kind TEXT NOT NULL,
  binding TEXT NOT NULL,
  data TEXT NOT NULL,
  expires_at TEXT NOT NULL,
  CONSTRAINT webauthn_challenges_pkey PRIMARY KEY (token_hash),
  CONSTRAINT webauthn_challenges_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id)
);

CREATE TABLE audit_logs (
  id TEXT NOT NULL,
  actor_id TEXT,
  action TEXT NOT NULL,
  resource_type TEXT NOT NULL,
  resource_id TEXT,
  source_ip TEXT,
  summary_json TEXT DEFAULT '{}' NOT NULL,
  created_at TEXT NOT NULL,
  CONSTRAINT audit_logs_pkey PRIMARY KEY (id),
  CONSTRAINT audit_logs_actor_id_fkey FOREIGN KEY (actor_id) REFERENCES users(id)
);

CREATE INDEX idx_audit_logs_created ON audit_logs (created_at);
