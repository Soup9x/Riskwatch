-- +goose Up
-- Sound offsets for provider streams whose commentary runs ahead of (or
-- behind) the picture although their timestamps agree (package avsync).
-- offset_ms > 0 delays the sound, < 0 delays the picture. A separate table,
-- like channel_stream_pins, so provider refreshes never touch it.
CREATE TABLE stream_av_sync (
    stream_id  INTEGER PRIMARY KEY REFERENCES streams (id) ON DELETE CASCADE,
    offset_ms  INTEGER NOT NULL,
    updated_at TIMESTAMP NOT NULL
);

-- +goose Down
DROP TABLE stream_av_sync;
