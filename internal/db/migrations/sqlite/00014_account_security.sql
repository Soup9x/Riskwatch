-- +goose Up
-- Account security: two-factor sign-in, saved sign-in blocks, a sign-in log
-- and a streaming log (who watched what, from where).

-- TOTP secret sealed with RISKWATCH_SECRET_KEY ('' = no 2FA). last_step is
-- the last accepted 30-second step, so a code can't be used twice.
ALTER TABLE users ADD COLUMN totp_secret_enc TEXT NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN totp_enabled_at TIMESTAMP;
ALTER TABLE users ADD COLUMN totp_last_step INTEGER NOT NULL DEFAULT 0;

-- One-time recovery codes, stored as SHA-256.
CREATE TABLE user_recovery_codes (
    id         INTEGER PRIMARY KEY,
    user_id    INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    code_hash  TEXT NOT NULL,
    used_at    TIMESTAMP,
    created_at TIMESTAMP NOT NULL
);
CREATE INDEX user_recovery_codes_user ON user_recovery_codes (user_id);

-- Sign-in blocks per client IP. strikes counts how often the IP tripped the
-- failure limit; each strike blocks it longer. Kept across restarts.
CREATE TABLE auth_blocks (
    client_ip      TEXT PRIMARY KEY,
    strikes        INTEGER NOT NULL,
    blocked_until  TIMESTAMP NOT NULL,
    last_strike_at TIMESTAMP NOT NULL,
    last_username  TEXT NOT NULL DEFAULT ''
);

-- Sign-in and account security log. user_id is cleared when a user is
-- deleted; username keeps what was typed or who it was.
CREATE TABLE auth_log (
    id         INTEGER PRIMARY KEY,
    at         TIMESTAMP NOT NULL,
    user_id    INTEGER REFERENCES users (id) ON DELETE SET NULL,
    username   TEXT NOT NULL DEFAULT '',
    action     TEXT NOT NULL,
    ok         BOOLEAN NOT NULL,
    client_ip  TEXT NOT NULL DEFAULT '',
    user_agent TEXT NOT NULL DEFAULT '',
    detail     TEXT NOT NULL DEFAULT ''
);
CREATE INDEX auth_log_at ON auth_log (at);
CREATE INDEX auth_log_user ON auth_log (user_id, at);
CREATE INDEX auth_log_ip ON auth_log (client_ip, at);

-- Streaming log: one row per viewer connection. channel_id is negative for
-- single-feed relays (as in the proxy); ended_at is NULL while playing.
CREATE TABLE stream_sessions (
    id         INTEGER PRIMARY KEY,
    user_id    INTEGER REFERENCES users (id) ON DELETE SET NULL,
    username   TEXT NOT NULL,
    channel_id INTEGER NOT NULL,
    channel    TEXT NOT NULL DEFAULT '',
    output     TEXT NOT NULL DEFAULT '',
    preset     TEXT NOT NULL DEFAULT '',
    client_ip  TEXT NOT NULL DEFAULT '',
    user_agent TEXT NOT NULL DEFAULT '',
    started_at TIMESTAMP NOT NULL,
    ended_at   TIMESTAMP,
    bytes      INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX stream_sessions_user ON stream_sessions (user_id, started_at);
CREATE INDEX stream_sessions_started ON stream_sessions (started_at);

-- +goose Down
DROP TABLE stream_sessions;
DROP TABLE auth_log;
DROP TABLE auth_blocks;
DROP TABLE user_recovery_codes;
ALTER TABLE users DROP COLUMN totp_last_step;
ALTER TABLE users DROP COLUMN totp_enabled_at;
ALTER TABLE users DROP COLUMN totp_secret_enc;
