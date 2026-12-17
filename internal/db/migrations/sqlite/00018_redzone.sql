-- +goose Up
-- Auto-RedZone: virtual channels that cut to whichever game is most
-- exciting right now. The channel itself is an ordinary channels row (name,
-- number, group, logo, enabled, outputs); this table holds what it picks
-- from. Ids are comma-separated; empty means any.
CREATE TABLE redzone_channels (
    channel_id        INTEGER PRIMARY KEY REFERENCES channels (id) ON DELETE CASCADE,
    -- Leagues whose games it shows (same-named leagues of the other data
    -- source count too).
    league_ids        TEXT NOT NULL DEFAULT '',
    -- Automatic channel sources whose event channels it may play.
    source_ids        TEXT NOT NULL DEFAULT '',
    -- Only games of teams or leagues someone follows.
    followed_only     BOOLEAN NOT NULL DEFAULT FALSE,
    -- How long a game stays on before a calmer game may replace it.
    min_dwell_seconds INTEGER NOT NULL DEFAULT 120,
    created_at        TIMESTAMP NOT NULL,
    updated_at        TIMESTAMP NOT NULL
);

-- +goose Down
DROP TABLE redzone_channels;
