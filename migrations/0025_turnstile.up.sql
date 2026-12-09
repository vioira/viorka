CREATE TABLE turnstile_settings (
  id INTEGER PRIMARY KEY CHECK(id=1),
  revision INTEGER NOT NULL CHECK(revision>=1),
  enabled INTEGER NOT NULL CHECK(enabled IN (0,1)),
  login_enabled INTEGER NOT NULL CHECK(login_enabled IN (0,1)),
  site_key TEXT NOT NULL CHECK(length(site_key)<=256),
  secret_encrypted TEXT NOT NULL,
  CHECK(enabled=0 OR (site_key!='' AND secret_encrypted!=''))
);

INSERT INTO turnstile_settings(id,revision,enabled,login_enabled,site_key,secret_encrypted)
VALUES(1,1,0,0,'','');
