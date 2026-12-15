-- +goose Up
-- M1: providers, their streams (the last-known-good snapshot), refresh
-- history, and the channel manager (groups, channels, multi-stream links and
-- auto-sync rules). Same conventions as 00001: INTEGER PRIMARY KEY ids,
-- TIMESTAMP columns written as UTC from Go, no SQLite-only functions.

-- A source of streams: an M3U URL, an uploaded M3U, or an Xtream Codes account.
-- Credentials (M3U URL, Xtream server/username/password) live only in
-- credentials_enc, sealed with RISKWATCH_SECRET_KEY.
CREATE TABLE providers (
    id                       INTEGER PRIMARY KEY,
    name                     TEXT NOT NULL,
    kind                     TEXT NOT NULL CHECK (kind IN ('m3u_url', 'm3u_upload', 'xtream')),
    enabled                  BOOLEAN NOT NULL DEFAULT TRUE,
    credentials_enc          TEXT NOT NULL DEFAULT '',
    user_agent               TEXT NOT NULL DEFAULT '',
    max_connections          INTEGER NOT NULL DEFAULT 1,
    refresh_interval_minutes INTEGER NOT NULL DEFAULT 720,
    -- Account details reported by an Xtream panel (empty for M3U).
    account_status           TEXT NOT NULL DEFAULT '',
    account_expires_at       TIMESTAMP,
    account_max_connections  INTEGER,
    last_refresh_at          TIMESTAMP,
    last_success_at          TIMESTAMP,
    last_error               TEXT NOT NULL DEFAULT '',
    created_at               TIMESTAMP NOT NULL,
    updated_at               TIMESTAMP NOT NULL
);

-- One row per stream a provider offers. Rows are never wiped by a failed or
-- empty refresh; a stream that disappears gets removed_at set and is revived
-- if it comes back, so manual links to it survive provider hiccups.
CREATE TABLE streams (
    id            INTEGER PRIMARY KEY,
    provider_id   INTEGER NOT NULL REFERENCES providers (id) ON DELETE CASCADE,
    -- Stable identity within the provider: "x:<stream id>" when known,
    -- otherwise "u:<keyed hash of the URL>".
    stream_key    TEXT NOT NULL,
    remote_id     TEXT NOT NULL DEFAULT '',
    name          TEXT NOT NULL,
    group_title   TEXT NOT NULL DEFAULT '',
    tvg_id        TEXT NOT NULL DEFAULT '',
    tvg_name      TEXT NOT NULL DEFAULT '',
    tvg_logo      TEXT NOT NULL DEFAULT '',
    tvg_chno      TEXT NOT NULL DEFAULT '',
    -- Sealed URL for M3U streams; empty for Xtream (built from credentials).
    url_enc       TEXT NOT NULL DEFAULT '',
    -- Keyed hash of every field above, used to detect changes cheaply.
    fingerprint   TEXT NOT NULL,
    first_seen_at TIMESTAMP NOT NULL,
    last_seen_at  TIMESTAMP NOT NULL,
    removed_at    TIMESTAMP,
    UNIQUE (provider_id, stream_key)
);
CREATE INDEX streams_provider_group ON streams (provider_id, group_title);

-- History of refreshes with a diff summary.
CREATE TABLE provider_refreshes (
    id          INTEGER PRIMARY KEY,
    provider_id INTEGER NOT NULL REFERENCES providers (id) ON DELETE CASCADE,
    started_at  TIMESTAMP NOT NULL,
    finished_at TIMESTAMP NOT NULL,
    -- ok: applied; kept: response rejected, last known good kept; failed: fetch error.
    status      TEXT NOT NULL CHECK (status IN ('ok', 'kept', 'failed')),
    total       INTEGER NOT NULL DEFAULT 0,
    added       INTEGER NOT NULL DEFAULT 0,
    removed     INTEGER NOT NULL DEFAULT 0,
    changed     INTEGER NOT NULL DEFAULT 0,
    message     TEXT NOT NULL DEFAULT '',
    -- JSON: {"added":[names],"removed":[names],"changed":[names]}, capped.
    sample      TEXT NOT NULL DEFAULT '{}'
);
CREATE INDEX provider_refreshes_provider ON provider_refreshes (provider_id, started_at);

CREATE TABLE channel_groups (
    id         INTEGER PRIMARY KEY,
    name       TEXT NOT NULL UNIQUE,
    sort_order INTEGER NOT NULL DEFAULT 0,
    created_at TIMESTAMP NOT NULL
);

-- Auto-sync rules turn matching provider streams into channels on every
-- refresh. They only create channels and link streams; they never overwrite
-- a channel's name, number, group or logo once it exists.
CREATE TABLE sync_rules (
    id               INTEGER PRIMARY KEY,
    name             TEXT NOT NULL,
    enabled          BOOLEAN NOT NULL DEFAULT TRUE,
    sort_order       INTEGER NOT NULL DEFAULT 0,
    provider_id      INTEGER REFERENCES providers (id) ON DELETE CASCADE,
    group_include    TEXT NOT NULL DEFAULT '',
    group_exclude    TEXT NOT NULL DEFAULT '',
    name_include     TEXT NOT NULL DEFAULT '',
    name_exclude     TEXT NOT NULL DEFAULT '',
    -- Regex whose matches are removed from stream names to form channel names.
    name_strip       TEXT NOT NULL DEFAULT '',
    -- none | fixed (target_group_id) | source (one group per provider group).
    group_mode       TEXT NOT NULL DEFAULT 'none' CHECK (group_mode IN ('none', 'fixed', 'source')),
    target_group_id  INTEGER REFERENCES channel_groups (id) ON DELETE SET NULL,
    number_start     INTEGER,
    -- Opt-in: merge streams whose cleaned names match into one channel.
    -- Off by default so provider names stay as they are.
    merge_by_name    BOOLEAN NOT NULL DEFAULT FALSE,
    created_at       TIMESTAMP NOT NULL,
    updated_at       TIMESTAMP NOT NULL
);

CREATE TABLE channels (
    id         INTEGER PRIMARY KEY,
    name       TEXT NOT NULL,
    number     INTEGER,
    group_id   INTEGER REFERENCES channel_groups (id) ON DELETE SET NULL,
    logo_url   TEXT NOT NULL DEFAULT '',
    tvg_id     TEXT NOT NULL DEFAULT '',
    enabled    BOOLEAN NOT NULL DEFAULT TRUE,
    -- Set when an auto-sync rule created the channel; rule_key identifies
    -- it within the rule so re-applying finds it again.
    rule_id    INTEGER REFERENCES sync_rules (id) ON DELETE SET NULL,
    rule_key   TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMP NOT NULL,
    updated_at TIMESTAMP NOT NULL
);
CREATE UNIQUE INDEX channels_number ON channels (number) WHERE number IS NOT NULL;
CREATE INDEX channels_group ON channels (group_id);
CREATE INDEX channels_rule ON channels (rule_id, rule_key);

-- Ordered streams of a channel; priority 0 is tried first.
CREATE TABLE channel_streams (
    channel_id INTEGER NOT NULL REFERENCES channels (id) ON DELETE CASCADE,
    stream_id  INTEGER NOT NULL REFERENCES streams (id) ON DELETE CASCADE,
    priority   INTEGER NOT NULL,
    PRIMARY KEY (channel_id, stream_id)
);
CREATE INDEX channel_streams_stream ON channel_streams (stream_id);

-- Streams a user removed from a rule-created channel; rules won't re-link them.
CREATE TABLE channel_stream_exclusions (
    channel_id INTEGER NOT NULL REFERENCES channels (id) ON DELETE CASCADE,
    stream_id  INTEGER NOT NULL REFERENCES streams (id) ON DELETE CASCADE,
    PRIMARY KEY (channel_id, stream_id)
);

-- Rule-created channels a user deleted; the rule won't recreate them.
CREATE TABLE sync_rule_ignores (
    rule_id  INTEGER NOT NULL REFERENCES sync_rules (id) ON DELETE CASCADE,
    rule_key TEXT NOT NULL,
    PRIMARY KEY (rule_id, rule_key)
);

-- +goose Down
DROP TABLE sync_rule_ignores;
DROP TABLE channel_stream_exclusions;
DROP TABLE channel_streams;
DROP TABLE channels;
DROP TABLE sync_rules;
DROP TABLE channel_groups;
DROP TABLE provider_refreshes;
DROP TABLE streams;
DROP TABLE providers;
