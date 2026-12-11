CREATE TABLE turnstile_settings_new (
  id INTEGER PRIMARY KEY CHECK(id=1),
  revision INTEGER NOT NULL CHECK(revision>=1),
  enabled INTEGER NOT NULL CHECK(enabled IN (0,1)),
  login_enabled INTEGER NOT NULL CHECK(login_enabled IN (0,1)),
  site_key TEXT NOT NULL CHECK(length(site_key)<=256),
  secret_encrypted TEXT NOT NULL,
  CHECK((enabled=0 AND login_enabled=0) OR (site_key!='' AND secret_encrypted!=''))
);

-- Preserve the effective policy of the old master switch. Retain staged keys.
INSERT INTO turnstile_settings_new(id,revision,enabled,login_enabled,site_key,secret_encrypted)
SELECT id,revision+CASE WHEN enabled=1 OR login_enabled=1 THEN 1 ELSE 0 END,
       0,CASE WHEN enabled=1 AND login_enabled=1 THEN 1 ELSE 0 END,site_key,secret_encrypted
FROM turnstile_settings;
DROP TABLE turnstile_settings;
ALTER TABLE turnstile_settings_new RENAME TO turnstile_settings;
