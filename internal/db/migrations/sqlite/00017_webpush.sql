-- +goose Up
-- Web Push destinations: a browser or home-screen web app (iPhone, iPad,
-- desktop) that turned notifications on. SQLite can't change a CHECK
-- constraint, so the table is rebuilt with 'webpush' allowed; every row and
-- id is kept. Same conventions as 00006.
CREATE TABLE notification_destinations_new (
    id              INTEGER PRIMARY KEY,
    name            TEXT NOT NULL,
    kind            TEXT NOT NULL CHECK (kind IN ('discord', 'ntfy', 'gotify', 'webhook', 'webpush')),
    enabled         BOOLEAN NOT NULL DEFAULT TRUE,
    config_enc      TEXT NOT NULL,
    target          TEXT NOT NULL DEFAULT '',
    topics          TEXT NOT NULL DEFAULT '',
    dedup_minutes   INTEGER NOT NULL DEFAULT 10,
    rate_per_minute INTEGER NOT NULL DEFAULT 10,
    last_sent_at    TIMESTAMP,
    last_error      TEXT NOT NULL DEFAULT '',
    last_error_at   TIMESTAMP,
    created_at      TIMESTAMP NOT NULL,
    updated_at      TIMESTAMP NOT NULL,
    user_id         INTEGER REFERENCES users (id) ON DELETE CASCADE
);
INSERT INTO notification_destinations_new
    (id, name, kind, enabled, config_enc, target, topics, dedup_minutes, rate_per_minute,
     last_sent_at, last_error, last_error_at, created_at, updated_at, user_id)
SELECT id, name, kind, enabled, config_enc, target, topics, dedup_minutes, rate_per_minute,
       last_sent_at, last_error, last_error_at, created_at, updated_at, user_id
FROM notification_destinations;
DROP INDEX notification_destinations_user;
DROP TABLE notification_destinations;
ALTER TABLE notification_destinations_new RENAME TO notification_destinations;
CREATE INDEX notification_destinations_user ON notification_destinations (user_id);

-- +goose Down
DELETE FROM notification_destinations WHERE kind = 'webpush';
CREATE TABLE notification_destinations_old (
    id              INTEGER PRIMARY KEY,
    name            TEXT NOT NULL,
    kind            TEXT NOT NULL CHECK (kind IN ('discord', 'ntfy', 'gotify', 'webhook')),
    enabled         BOOLEAN NOT NULL DEFAULT TRUE,
    config_enc      TEXT NOT NULL,
    target          TEXT NOT NULL DEFAULT '',
    topics          TEXT NOT NULL DEFAULT '',
    dedup_minutes   INTEGER NOT NULL DEFAULT 10,
    rate_per_minute INTEGER NOT NULL DEFAULT 10,
    last_sent_at    TIMESTAMP,
    last_error      TEXT NOT NULL DEFAULT '',
    last_error_at   TIMESTAMP,
    created_at      TIMESTAMP NOT NULL,
    updated_at      TIMESTAMP NOT NULL,
    user_id         INTEGER REFERENCES users (id) ON DELETE CASCADE
);
INSERT INTO notification_destinations_old
    (id, name, kind, enabled, config_enc, target, topics, dedup_minutes, rate_per_minute,
     last_sent_at, last_error, last_error_at, created_at, updated_at, user_id)
SELECT id, name, kind, enabled, config_enc, target, topics, dedup_minutes, rate_per_minute,
       last_sent_at, last_error, last_error_at, created_at, updated_at, user_id
FROM notification_destinations;
DROP INDEX notification_destinations_user;
DROP TABLE notification_destinations;
ALTER TABLE notification_destinations_old RENAME TO notification_destinations;
CREATE INDEX notification_destinations_user ON notification_destinations (user_id);
