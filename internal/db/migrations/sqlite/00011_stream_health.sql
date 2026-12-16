-- +goose Up
-- Rolling reliability of each upstream stream, recorded by the proxy.
-- Counters decay with a half-life (see package health): every write first
-- scales the stored values by the time since updated_at, so old problems
-- fade and a stream that was fixed climbs back.
CREATE TABLE stream_health (
    stream_id        INTEGER PRIMARY KEY REFERENCES streams (id) ON DELETE CASCADE,
    -- Connection attempts, and those that never delivered data.
    attempts         REAL NOT NULL DEFAULT 0,
    failures         REAL NOT NULL DEFAULT 0,
    -- Interruptions after data: stalls (nothing for the stall timeout) and
    -- drops (the upstream closed or errored), and reconnects to the same
    -- stream after a drop.
    stalls           REAL NOT NULL DEFAULT 0,
    drops            REAL NOT NULL DEFAULT 0,
    reconnects       REAL NOT NULL DEFAULT 0,
    play_seconds     REAL NOT NULL DEFAULT 0,
    -- Sum and count of times to the first byte, for the average.
    startup_seconds  REAL NOT NULL DEFAULT 0,
    startups         REAL NOT NULL DEFAULT 0,
    -- What last went wrong: failed, stall or drop ('' if nothing).
    last_problem     TEXT NOT NULL DEFAULT '',
    last_problem_at  TIMESTAMP,
    last_played_at   TIMESTAMP,
    updated_at       TIMESTAMP NOT NULL
);

-- How a channel orders its streams for failover: health (most reliable
-- first, pinned streams before the rest) or manual (as listed).
ALTER TABLE channels ADD COLUMN stream_order TEXT NOT NULL DEFAULT 'health';

-- Streams a user pinned to the top of a channel's failover order. Kept apart
-- from channel_streams so automatic channels and sync rules, which rewrite
-- the links, leave pins alone.
CREATE TABLE channel_stream_pins (
    channel_id INTEGER NOT NULL REFERENCES channels (id) ON DELETE CASCADE,
    stream_id  INTEGER NOT NULL REFERENCES streams (id) ON DELETE CASCADE,
    PRIMARY KEY (channel_id, stream_id)
);
CREATE INDEX channel_stream_pins_stream ON channel_stream_pins (stream_id);

-- +goose Down
DROP TABLE channel_stream_pins;
ALTER TABLE channels DROP COLUMN stream_order;
DROP TABLE stream_health;
