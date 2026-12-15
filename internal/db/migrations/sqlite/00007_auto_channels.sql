-- +goose Up
-- M5: automatic channels. Managed sources hand provider groups to Riskwatch,
-- which sorts their streams into empty slots, event feeds, alternate feeds
-- and regular channels; links event feeds to scheduled events; and keeps
-- event channels (around game time) and regular channels (merged across
-- providers, named and guided from XMLTV) up to date. Same conventions as
-- 00001: INTEGER PRIMARY KEY ids, TIMESTAMP columns written as UTC from Go,
-- no SQLite-only functions.

-- A set of provider streams that Riskwatch manages automatically.
--   group_mode: none | fixed (target_group_id) | league (one group per
--   series or league, e.g. "F1") | source (one group per provider group).
CREATE TABLE auto_sources (
    id               INTEGER PRIMARY KEY,
    name             TEXT NOT NULL,
    enabled          BOOLEAN NOT NULL DEFAULT TRUE,
    sort_order       INTEGER NOT NULL DEFAULT 0,
    provider_id      INTEGER REFERENCES providers (id) ON DELETE CASCADE,
    group_include    TEXT NOT NULL DEFAULT '',
    group_exclude    TEXT NOT NULL DEFAULT '',
    name_exclude     TEXT NOT NULL DEFAULT '',
    -- Zone of times embedded in stream names without one.
    time_zone        TEXT NOT NULL DEFAULT 'America/New_York',
    regular_channels BOOLEAN NOT NULL DEFAULT TRUE,
    event_channels   BOOLEAN NOT NULL DEFAULT TRUE,
    -- Driver cams, onboards, other broadcasters: own event channels or not.
    alternate_feeds  BOOLEAN NOT NULL DEFAULT FALSE,
    group_mode       TEXT NOT NULL DEFAULT 'league' CHECK (group_mode IN ('none', 'fixed', 'league', 'source')),
    target_group_id  INTEGER REFERENCES channel_groups (id) ON DELETE SET NULL,
    -- First number for regular channels (NULL: after 1).
    number_start     INTEGER,
    created_at       TIMESTAMP NOT NULL,
    updated_at       TIMESTAMP NOT NULL
);

-- Channels Riskwatch manages. auto_key says what the channel stands for:
--   g:<guide channel id>  a regular channel matched to the guide
--   n:<name key>          a regular channel without a guide match
--   e:<event id>[:<feed>] an event (or one alternate feed of it)
--   p:<derived key>       an event read only from stream names
-- Event channels are listed in outputs only between active_from and
-- active_until. locked lists the fields the user edited (name, number,
-- group, logo, streams), which automatic management no longer changes.
CREATE TABLE channel_auto (
    channel_id   INTEGER PRIMARY KEY REFERENCES channels (id) ON DELETE CASCADE,
    kind         TEXT NOT NULL CHECK (kind IN ('regular', 'event')),
    source_id    INTEGER REFERENCES auto_sources (id) ON DELETE SET NULL,
    auto_key     TEXT NOT NULL UNIQUE,
    event_id     INTEGER REFERENCES sports_events (id) ON DELETE SET NULL,
    feed         TEXT NOT NULL DEFAULT '',
    -- The event as the guide shows it (also for name-only events).
    title        TEXT NOT NULL DEFAULT '',
    description  TEXT NOT NULL DEFAULT '',
    category     TEXT NOT NULL DEFAULT '',
    starts_at    TIMESTAMP,
    ends_at      TIMESTAMP,
    active_from  TIMESTAMP,
    active_until TIMESTAMP,
    locked       TEXT NOT NULL DEFAULT '',
    updated_at   TIMESTAMP NOT NULL
);
CREATE INDEX channel_auto_event ON channel_auto (event_id);

-- Automatic channels the user deleted; they are not created again.
CREATE TABLE auto_ignores (
    auto_key   TEXT PRIMARY KEY,
    name       TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMP NOT NULL
);

-- Which scheduled event a provider stream carries.
--   auto:    the matcher's pick, rewritten on every run
--   manual:  the user's pick (event_id), never changed by the matcher
--   ignored: the user said the stream is not an event (event_id NULL)
CREATE TABLE event_stream_links (
    stream_id  INTEGER PRIMARY KEY REFERENCES streams (id) ON DELETE CASCADE,
    event_id   INTEGER REFERENCES sports_events (id) ON DELETE CASCADE,
    mode       TEXT NOT NULL CHECK (mode IN ('auto', 'manual', 'ignored')),
    feed       TEXT NOT NULL DEFAULT '',
    alternate  BOOLEAN NOT NULL DEFAULT FALSE,
    confidence REAL NOT NULL DEFAULT 0,
    reason     TEXT NOT NULL DEFAULT '',
    updated_at TIMESTAMP NOT NULL
);
CREATE INDEX event_stream_links_event ON event_stream_links (event_id);

-- Problems automatic management could not solve, for the Fix screen. A row
-- exists while the problem does; alerted_at is set when the alert went out.
--   unmatched_event: an event feed with no scheduled event
--   low_confidence:  an event feed linked with a weak match
--   no_guide:        a regular channel without guide data
CREATE TABLE auto_issues (
    id            INTEGER PRIMARY KEY,
    issue_key     TEXT NOT NULL UNIQUE,
    kind          TEXT NOT NULL CHECK (kind IN ('unmatched_event', 'low_confidence', 'no_guide')),
    stream_id     INTEGER REFERENCES streams (id) ON DELETE CASCADE,
    channel_id    INTEGER REFERENCES channels (id) ON DELETE CASCADE,
    message       TEXT NOT NULL,
    dismissed     BOOLEAN NOT NULL DEFAULT FALSE,
    first_seen_at TIMESTAMP NOT NULL,
    last_seen_at  TIMESTAMP NOT NULL,
    alerted_at    TIMESTAMP
);

-- +goose Down
DROP TABLE auto_issues;
DROP TABLE event_stream_links;
DROP TABLE auto_ignores;
DROP TABLE channel_auto;
DROP TABLE auto_sources;
