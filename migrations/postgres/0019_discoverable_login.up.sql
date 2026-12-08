ALTER TABLE webauthn_challenges ALTER COLUMN user_id DROP NOT NULL;
ALTER TABLE webauthn_challenges ADD CHECK (kind='login' OR user_id IS NOT NULL);
