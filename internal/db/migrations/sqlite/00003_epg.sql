-- +goose Up
-- M2: EPG. XMLTV sources, their channels and programmes, and how each
-- Riskwatch channel gets its guide (auto-matched, manual, dummy or none).
-- Same conventions as 00001: INTEGER PRIMARY KEY ids, TIMESTAMP columns
-- written as UTC from Go, no SQLite-only functions.

-- A guide source: an XMLTV URL, an uploaded XMLTV file, or the xmltv.php of
-- an Xtream provider (credentials stay in the provider row). URLs often embed
-- credentials, so they are sealed in url_enc.
CREATE TABLE epg_sources (
    id                       INTEGER PRIMARY KEY,
    name                     TEXT NOT NULL,
    kind                     TEXT NOT NULL CHECK (kind IN ('xmltv_url', 'xmltv_upload', 'provider')),
    enabled                  BOOLEAN NOT NULL DEFAULT TRUE,
    url_enc                  TEXT NOT NULL DEFAULT '',
    provider_id              INTEGER REFERENCES providers (id) ON DELETE CASCADE,
    -- Lower wins when several sources carry the same channel.
    priority                 INTEGER NOT NULL DEFAULT 0,
    -- Shifts every programme of the source, for feeds with a wrong offset.
    time_offset_minutes      INTEGER NOT NULL DEFAULT 0,
    refresh_interval_minutes INTEGER NOT NULL DEFAULT 360,
    -- Programmes of the current (last known good) import. A refresh writes a
    -- new generation in batches and switches to it only when it succeeds.
    generation               INTEGER NOT NULL DEFAULT 0,
    channel_count            INTEGER NOT NULL DEFAULT 0,
    programme_count          INTEGER NOT NULL DEFAULT 0,
    guide_start              TIMESTAMP,
    guide_end                TIMESTAMP,
    last_refresh_at          TIMESTAMP,
    last_success_at          TIMESTAMP,
    last_error               TEXT NOT NULL DEFAULT '',
    created_at               TIMESTAMP NOT NULL,
    updated_at               TIMESTAMP NOT NULL
);

CREATE TABLE epg_refreshes (
    id          INTEGER PRIMARY KEY,
    source_id   INTEGER NOT NULL REFERENCES epg_sources (id) ON DELETE CASCADE,
    started_at  TIMESTAMP NOT NULL,
    finished_at TIMESTAMP NOT NULL,
    status      TEXT NOT NULL CHECK (status IN ('ok', 'kept', 'failed')),
    channels    INTEGER NOT NULL DEFAULT 0,
    programmes  INTEGER NOT NULL DEFAULT 0,
    skipped     INTEGER NOT NULL DEFAULT 0,
    message     TEXT NOT NULL DEFAULT ''
);
CREATE INDEX epg_refreshes_source ON epg_refreshes (source_id, started_at);

-- Channels listed by a source, keyed by their XMLTV id so mappings survive
-- refreshes. Channels that disappear are soft-removed.
CREATE TABLE epg_channels (
    id              INTEGER PRIMARY KEY,
    source_id       INTEGER NOT NULL REFERENCES epg_sources (id) ON DELETE CASCADE,
    xmltv_id        TEXT NOT NULL,
    name            TEXT NOT NULL,
    -- Further display names, one per line.
    alt_names       TEXT NOT NULL DEFAULT '',
    icon_url        TEXT NOT NULL DEFAULT '',
    programme_count INTEGER NOT NULL DEFAULT 0,
    seen_generation INTEGER NOT NULL DEFAULT 0,
    first_seen_at   TIMESTAMP NOT NULL,
    removed_at      TIMESTAMP,
    UNIQUE (source_id, xmltv_id)
);

CREATE TABLE epg_programmes (
    id             INTEGER PRIMARY KEY,
    source_id      INTEGER NOT NULL REFERENCES epg_sources (id) ON DELETE CASCADE,
    generation     INTEGER NOT NULL,
    epg_channel_id INTEGER NOT NULL REFERENCES epg_channels (id) ON DELETE CASCADE,
    start_at       TIMESTAMP NOT NULL,
    stop_at        TIMESTAMP NOT NULL,
    title          TEXT NOT NULL,
    sub_title      TEXT NOT NULL DEFAULT '',
    description    TEXT NOT NULL DEFAULT '',
    -- Categories, one per line.
    categories     TEXT NOT NULL DEFAULT '',
    episode        TEXT NOT NULL DEFAULT '',
    icon_url       TEXT NOT NULL DEFAULT '',
    is_new         BOOLEAN NOT NULL DEFAULT FALSE,
    is_live        BOOLEAN NOT NULL DEFAULT FALSE
);
CREATE INDEX epg_programmes_channel_start ON epg_programmes (epg_channel_id, start_at);
CREATE INDEX epg_programmes_source_gen ON epg_programmes (source_id, generation);

-- How a channel gets its guide. No row means "auto, not matched yet".
--   auto:   the matcher's pick (epg_channel_id may be NULL: no match)
--   manual: the user's pick; the matcher never touches it
--   dummy:  always use generated placeholder blocks
--   none:   no guide data at all
CREATE TABLE channel_epg (
    channel_id     INTEGER PRIMARY KEY REFERENCES channels (id) ON DELETE CASCADE,
    mode           TEXT NOT NULL CHECK (mode IN ('auto', 'manual', 'dummy', 'none')),
    epg_channel_id INTEGER REFERENCES epg_channels (id) ON DELETE SET NULL,
    confidence     REAL NOT NULL DEFAULT 0,
    reason         TEXT NOT NULL DEFAULT '',
    -- Shifts this channel's programmes (e.g. a +1 channel sharing a feed).
    shift_minutes  INTEGER NOT NULL DEFAULT 0,
    updated_at     TIMESTAMP NOT NULL
);
CREATE INDEX channel_epg_epg_channel ON channel_epg (epg_channel_id);

-- +goose Down
DROP TABLE channel_epg;
DROP TABLE epg_programmes;
DROP TABLE epg_channels;
DROP TABLE epg_refreshes;
DROP TABLE epg_sources;
