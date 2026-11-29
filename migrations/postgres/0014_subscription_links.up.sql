ALTER TABLE subscriptions ADD COLUMN token_encrypted TEXT NOT NULL DEFAULT '' CHECK (token_hash IS NOT NULL OR token_encrypted='');
