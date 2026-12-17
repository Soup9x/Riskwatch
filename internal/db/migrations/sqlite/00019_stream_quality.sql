-- +goose Up
-- The picture of each upstream stream, measured by the proxy from the
-- stream's own headers (package quality) whenever it plays, and by
-- background checks on free provider connections for streams nobody played.
CREATE TABLE stream_quality (
    stream_id    INTEGER PRIMARY KEY REFERENCES streams (id) ON DELETE CASCADE,
    codec        TEXT NOT NULL DEFAULT '',
    width        INTEGER NOT NULL DEFAULT 0,
    height       INTEGER NOT NULL DEFAULT 0,
    fps          REAL NOT NULL DEFAULT 0,
    interlaced   BOOLEAN NOT NULL DEFAULT FALSE,
    -- Whole stream (video and audio), 0 when unknown.
    bitrate_kbps INTEGER NOT NULL DEFAULT 0,
    -- Audio codecs, comma-separated (AAC, AC-3, ...).
    audio        TEXT NOT NULL DEFAULT '',
    measured_at  TIMESTAMP,
    -- A background check that learned nothing (no video, busy, failed);
    -- retried later.
    failed_at    TIMESTAMP
);

-- +goose Down
DROP TABLE stream_quality;
