-- +goose Up
-- M3: local users, browser sessions, API keys and per-user output tokens.
-- Same conventions as 00001: INTEGER PRIMARY KEY ids, TIMESTAMP columns
-- written as UTC from Go, no SQLite-only functions.

-- Usernames are stored lowercase (validated in Go), so equality lookups are
-- case-insensitive on every backend.
CREATE TABLE users (
    id            INTEGER PRIMARY KEY,
    username      TEXT NOT NULL UNIQUE,
    -- pbkdf2-sha256$<iterations>$<salt b64>$<hash b64>
    password_hash TEXT NOT NULL,
    role          TEXT NOT NULL CHECK (role IN ('admin', 'viewer')),
    enabled       BOOLEAN NOT NULL DEFAULT TRUE,
    -- Concurrent streams this user may watch; 0 means unlimited.
    max_streams   INTEGER NOT NULL DEFAULT 0,
    -- Secret in this user's output URLs (M3U, XMLTV, HDHomeRun) and their
    -- Xtream Codes password. Rotating it revokes every URL handed out.
    output_token  TEXT NOT NULL UNIQUE,
    last_login_at TIMESTAMP,
    created_at    TIMESTAMP NOT NULL,
    updated_at    TIMESTAMP NOT NULL
);

-- Browser sessions. Only a SHA-256 of the cookie value is stored.
CREATE TABLE sessions (
    id           INTEGER PRIMARY KEY,
    token_hash   TEXT NOT NULL UNIQUE,
    user_id      INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    user_agent   TEXT NOT NULL DEFAULT '',
    client_ip    TEXT NOT NULL DEFAULT '',
    created_at   TIMESTAMP NOT NULL,
    last_seen_at TIMESTAMP NOT NULL,
    expires_at   TIMESTAMP NOT NULL
);
CREATE INDEX sessions_user ON sessions (user_id);
CREATE INDEX sessions_expires ON sessions (expires_at);

-- API keys act as their user. Only a SHA-256 of the key is stored; prefix is
-- its first characters, shown so users can tell keys apart.
CREATE TABLE api_keys (
    id           INTEGER PRIMARY KEY,
    user_id      INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    name         TEXT NOT NULL,
    prefix       TEXT NOT NULL,
    key_hash     TEXT NOT NULL UNIQUE,
    last_used_at TIMESTAMP,
    created_at   TIMESTAMP NOT NULL
);
CREATE INDEX api_keys_user ON api_keys (user_id);

-- +goose Down
DROP TABLE api_keys;
DROP TABLE sessions;
DROP TABLE users;
