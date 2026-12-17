-- +goose Up
-- Providers' waiting screens ("waiting for the live signal"), learned by
-- package slate: a coded keyframe (kind picture, key = its hash) or the
-- shape of a still picture (kind signature, key = codec size fps audio
-- kbps). Ignored rows were dismissed as "not a waiting screen".
CREATE TABLE slate_pictures (
    id           INTEGER PRIMARY KEY,
    kind         TEXT NOT NULL CHECK (kind IN ('picture', 'signature')),
    key          TEXT NOT NULL UNIQUE,
    label        TEXT NOT NULL DEFAULT '',
    origin       TEXT NOT NULL CHECK (origin IN ('auto', 'manual')),
    -- How many streams showed it when it was learned.
    streams      INTEGER NOT NULL DEFAULT 0,
    -- A stream it was seen on (name only).
    example      TEXT NOT NULL DEFAULT '',
    ignored      BOOLEAN NOT NULL DEFAULT FALSE,
    learned_at   TIMESTAMP NOT NULL,
    last_seen_at TIMESTAMP
);

-- Whether each stream showed a waiting screen when last seen. A waiting
-- stream counts as waiting until waiting_until (renewed while seen).
CREATE TABLE stream_slate (
    stream_id     INTEGER PRIMARY KEY REFERENCES streams (id) ON DELETE CASCADE,
    waiting       BOOLEAN NOT NULL,
    reason        TEXT NOT NULL DEFAULT '',
    since         TIMESTAMP NOT NULL,
    checked_at    TIMESTAMP NOT NULL,
    waiting_until TIMESTAMP
);
CREATE INDEX stream_slate_waiting ON stream_slate (waiting_until);

-- +goose Down
DROP TABLE stream_slate;
DROP TABLE slate_pictures;
