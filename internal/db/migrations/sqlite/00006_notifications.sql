-- +goose Up
-- M7: admin notification destinations (Discord, ntfy, Gotify, generic
-- webhooks). Same conventions as earlier migrations: INTEGER PRIMARY KEY ids,
-- TIMESTAMP columns written as UTC from Go, no SQLite-only functions.
CREATE TABLE notification_destinations (
    id              INTEGER PRIMARY KEY,
    name            TEXT NOT NULL,
    kind            TEXT NOT NULL CHECK (kind IN ('discord', 'ntfy', 'gotify', 'webhook')),
    enabled         BOOLEAN NOT NULL DEFAULT TRUE,
    -- Sealed JSON {url, server, topic, token, secret}: webhook URLs and
    -- tokens are credentials, so nothing here is readable without the key.
    config_enc      TEXT NOT NULL,
    -- Host the destination posts to, safe to show in the UI.
    target          TEXT NOT NULL DEFAULT '',
    -- Comma-separated notification topic keys (see internal/notify).
    topics          TEXT NOT NULL DEFAULT '',
    -- Identical notifications within this window are sent once.
    dedup_minutes   INTEGER NOT NULL DEFAULT 10,
    -- At most this many notifications a minute; the rest are summarised.
    rate_per_minute INTEGER NOT NULL DEFAULT 10,
    last_sent_at    TIMESTAMP,
    last_error      TEXT NOT NULL DEFAULT '',
    last_error_at   TIMESTAMP,
    created_at      TIMESTAMP NOT NULL,
    updated_at      TIMESTAMP NOT NULL
);

-- +goose Down
DROP TABLE notification_destinations;
