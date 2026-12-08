CREATE TABLE webauthn_challenges_new (
  token_hash TEXT NOT NULL PRIMARY KEY,
  user_id TEXT REFERENCES users(id),
  kind TEXT NOT NULL,
  binding TEXT NOT NULL,
  data TEXT NOT NULL,
  expires_at TEXT NOT NULL,
  CHECK (kind='login' OR user_id IS NOT NULL)
);
INSERT INTO webauthn_challenges_new SELECT * FROM webauthn_challenges;
DROP TABLE webauthn_challenges;
ALTER TABLE webauthn_challenges_new RENAME TO webauthn_challenges;
