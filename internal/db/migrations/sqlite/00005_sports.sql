-- +goose Up
-- M4: sports data. Leagues to follow (from ESPN, TheSportsDB, or derived from
-- provider stream names), their teams, and scheduled events with times.
-- Motorsport sessions (practice, qualifying, sprint, race) are one event each,
-- grouped by meeting. Same conventions as 00001: INTEGER PRIMARY KEY ids,
-- TIMESTAMP columns written as UTC from Go, no SQLite-only functions.

-- A league or series whose schedule Riskwatch keeps.
--   espn:        source_key is "<sport>/<league>", e.g. basketball/nba
--   thesportsdb: source_key is the numeric league id, e.g. 4370
--   provider:    events parsed from provider stream names; provider_id (NULL
--                means every provider), group_filter and name_filter pick
--                the streams, time_zone is the zone of their embedded times.
CREATE TABLE sports_leagues (
    id                       INTEGER PRIMARY KEY,
    source                   TEXT NOT NULL CHECK (source IN ('espn', 'thesportsdb', 'provider')),
    source_key               TEXT NOT NULL DEFAULT '',
    name                     TEXT NOT NULL,
    abbreviation             TEXT NOT NULL DEFAULT '',
    sport                    TEXT NOT NULL DEFAULT '',
    kind                     TEXT NOT NULL CHECK (kind IN ('team', 'motorsport', 'other')),
    enabled                  BOOLEAN NOT NULL DEFAULT TRUE,
    provider_id              INTEGER REFERENCES providers (id) ON DELETE CASCADE,
    group_filter             TEXT NOT NULL DEFAULT '',
    name_filter              TEXT NOT NULL DEFAULT '',
    time_zone                TEXT NOT NULL DEFAULT '',
    days_back                INTEGER NOT NULL DEFAULT 1,
    days_ahead               INTEGER NOT NULL DEFAULT 7,
    refresh_interval_minutes INTEGER NOT NULL DEFAULT 60,
    logo_url                 TEXT NOT NULL DEFAULT '',
    team_count               INTEGER NOT NULL DEFAULT 0,
    event_count              INTEGER NOT NULL DEFAULT 0,
    last_refresh_at          TIMESTAMP,
    last_success_at          TIMESTAMP,
    last_error               TEXT NOT NULL DEFAULT '',
    created_at               TIMESTAMP NOT NULL,
    updated_at               TIMESTAMP NOT NULL
);

CREATE TABLE sports_refreshes (
    id          INTEGER PRIMARY KEY,
    league_id   INTEGER NOT NULL REFERENCES sports_leagues (id) ON DELETE CASCADE,
    started_at  TIMESTAMP NOT NULL,
    finished_at TIMESTAMP NOT NULL,
    -- ok: applied; kept: suspicious (empty) result, last good kept; failed.
    status      TEXT NOT NULL CHECK (status IN ('ok', 'kept', 'failed')),
    teams       INTEGER NOT NULL DEFAULT 0,
    events      INTEGER NOT NULL DEFAULT 0,
    added       INTEGER NOT NULL DEFAULT 0,
    changed     INTEGER NOT NULL DEFAULT 0,
    removed     INTEGER NOT NULL DEFAULT 0,
    message     TEXT NOT NULL DEFAULT ''
);
CREATE INDEX sports_refreshes_league ON sports_refreshes (league_id, started_at);

-- Teams, keyed by the source's id (or a normalized name for provider leagues).
CREATE TABLE sports_teams (
    id            INTEGER PRIMARY KEY,
    league_id     INTEGER NOT NULL REFERENCES sports_leagues (id) ON DELETE CASCADE,
    ext_id        TEXT NOT NULL,
    name          TEXT NOT NULL,
    short_name    TEXT NOT NULL DEFAULT '',
    abbreviation  TEXT NOT NULL DEFAULT '',
    location      TEXT NOT NULL DEFAULT '',
    logo_url      TEXT NOT NULL DEFAULT '',
    color         TEXT NOT NULL DEFAULT '',
    first_seen_at TIMESTAMP NOT NULL,
    updated_at    TIMESTAMP NOT NULL,
    UNIQUE (league_id, ext_id)
);

-- Scheduled events. A motorsport session is one event; meeting groups the
-- sessions of one race weekend. Events missing from a later successful
-- refresh that covered their time are soft-removed and revived if they return.
CREATE TABLE sports_events (
    id             INTEGER PRIMARY KEY,
    league_id      INTEGER NOT NULL REFERENCES sports_leagues (id) ON DELETE CASCADE,
    ext_id         TEXT NOT NULL,
    name           TEXT NOT NULL,
    short_name     TEXT NOT NULL DEFAULT '',
    start_at       TIMESTAMP NOT NULL,
    end_at         TIMESTAMP,
    -- The source only knows the day (time not announced yet).
    time_tbd       BOOLEAN NOT NULL DEFAULT FALSE,
    status         TEXT NOT NULL CHECK (status IN ('scheduled', 'live', 'final', 'postponed', 'canceled')),
    status_detail  TEXT NOT NULL DEFAULT '',
    home_team_id   INTEGER REFERENCES sports_teams (id) ON DELETE SET NULL,
    away_team_id   INTEGER REFERENCES sports_teams (id) ON DELETE SET NULL,
    meeting        TEXT NOT NULL DEFAULT '',
    meeting_ext_id TEXT NOT NULL DEFAULT '',
    session        TEXT NOT NULL DEFAULT '',
    venue          TEXT NOT NULL DEFAULT '',
    city           TEXT NOT NULL DEFAULT '',
    country        TEXT NOT NULL DEFAULT '',
    season         TEXT NOT NULL DEFAULT '',
    round          TEXT NOT NULL DEFAULT '',
    first_seen_at  TIMESTAMP NOT NULL,
    updated_at     TIMESTAMP NOT NULL,
    removed_at     TIMESTAMP,
    UNIQUE (league_id, ext_id)
);
CREATE INDEX sports_events_start ON sports_events (start_at);
CREATE INDEX sports_events_home ON sports_events (home_team_id);
CREATE INDEX sports_events_away ON sports_events (away_team_id);

-- Provider streams an event was parsed from (provider leagues only), with
-- the feed label from the stream name, e.g. "Main Broadcast".
CREATE TABLE sports_event_streams (
    event_id  INTEGER NOT NULL REFERENCES sports_events (id) ON DELETE CASCADE,
    stream_id INTEGER NOT NULL REFERENCES streams (id) ON DELETE CASCADE,
    feed      TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (event_id, stream_id)
);
CREATE INDEX sports_event_streams_stream ON sports_event_streams (stream_id);

-- +goose Down
DROP TABLE sports_event_streams;
DROP TABLE sports_events;
DROP TABLE sports_teams;
DROP TABLE sports_refreshes;
DROP TABLE sports_leagues;
