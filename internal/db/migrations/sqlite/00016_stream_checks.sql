-- +goose Up
-- Wrong-game detection: the latest caption check of each event-channel
-- stream. A check compares the names heard in the stream's closed captions
-- with the game it is labelled with (event_id) and with every other game on
-- around then; detected_event_id is the game it seems to show instead.
CREATE TABLE stream_checks (
    stream_id         INTEGER PRIMARY KEY REFERENCES streams (id) ON DELETE CASCADE,
    channel_id        INTEGER REFERENCES channels (id) ON DELETE SET NULL,
    event_id          INTEGER REFERENCES sports_events (id) ON DELETE SET NULL,
    checked_at        TIMESTAMP NOT NULL,
    -- match, wrong or unknown (reason: no_video, no_captions, few_names,
    -- mixed, or why sampling failed).
    verdict           TEXT NOT NULL CHECK (verdict IN ('match', 'wrong', 'unknown')),
    reason            TEXT NOT NULL DEFAULT '',
    detected_event_id INTEGER REFERENCES sports_events (id) ON DELETE SET NULL,
    expected_score    REAL NOT NULL DEFAULT 0,
    detected_score    REAL NOT NULL DEFAULT 0,
    -- The names that counted (never the caption text itself).
    heard             TEXT NOT NULL DEFAULT '',
    seconds           INTEGER NOT NULL DEFAULT 0,
    -- The sample came from someone's stream rather than its own connection.
    shared            BOOLEAN NOT NULL DEFAULT FALSE,
    -- The user dismissed a wrong verdict for this event: no demotion, no
    -- Fix entry, until the stream is labelled with another event.
    ignored           BOOLEAN NOT NULL DEFAULT FALSE
);
CREATE INDEX stream_checks_verdict ON stream_checks (verdict, checked_at);

-- Players of a team (ESPN rosters), names only, for caption matching.
CREATE TABLE sports_players (
    id      INTEGER PRIMARY KEY,
    team_id INTEGER NOT NULL REFERENCES sports_teams (id) ON DELETE CASCADE,
    name    TEXT NOT NULL,
    UNIQUE (team_id, name)
);
ALTER TABLE sports_teams ADD COLUMN roster_at TIMESTAMP;

-- +goose Down
ALTER TABLE sports_teams DROP COLUMN roster_at;
DROP TABLE sports_players;
DROP TABLE stream_checks;
