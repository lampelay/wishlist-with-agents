-- 0001_users.down.sql
-- Reverse 0001_users.up.sql.

DROP TABLE IF EXISTS jwt_keys;
DROP TABLE IF EXISTS outbox_dlq;
DROP TABLE IF EXISTS outbox;
DROP TABLE IF EXISTS password_reset_tokens;
DROP TABLE IF EXISTS sessions;
DROP TABLE IF EXISTS credentials;
DROP TABLE IF EXISTS users;
