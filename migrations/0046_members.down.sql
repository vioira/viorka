-- A downgrade must not turn an ordinary member into a console viewer.
DELETE FROM web_sessions WHERE user_id IN (SELECT id FROM users WHERE is_member=1);
UPDATE users SET disabled=1 WHERE is_member=1;
DROP TABLE member_subscriptions;
ALTER TABLE users DROP COLUMN allocation_version;
ALTER TABLE users DROP COLUMN is_member;
