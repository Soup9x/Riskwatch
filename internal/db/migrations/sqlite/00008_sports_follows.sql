-- +goose Up
-- M6: the sports home page. Scores (hidden in spoiler-free mode), the teams
-- and leagues each user follows, and per-user sports preferences. Same
-- conventions as 00001: INTEGER PRIMARY KEY ids, TIMESTAMP columns written as
-- UTC from Go, no SQLite-only functions.

-- Scores as the source reports them ("24", "3"), empty until a game starts.
ALTER TABLE sports_events ADD COLUMN home_score TEXT NOT NULL DEFAULT '';
ALTER TABLE sports_events ADD COLUMN away_score TEXT NOT NULL DEFAULT '';

-- Teams a user follows ("My teams").
CREATE TABLE user_followed_teams (
    user_id    INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    team_id    INTEGER NOT NULL REFERENCES sports_teams (id) ON DELETE CASCADE,
    created_at TIMESTAMP NOT NULL,
    PRIMARY KEY (user_id, team_id)
);
CREATE INDEX user_followed_teams_team ON user_followed_teams (team_id);

-- Whole leagues or series a user follows (F1, a golf tour).
CREATE TABLE user_followed_leagues (
    user_id    INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    league_id  INTEGER NOT NULL REFERENCES sports_leagues (id) ON DELETE CASCADE,
    created_at TIMESTAMP NOT NULL,
    PRIMARY KEY (user_id, league_id)
);
CREATE INDEX user_followed_leagues_league ON user_followed_leagues (league_id);

-- Sports preferences. No row means the defaults (spoiler-free on).
CREATE TABLE user_sports_prefs (
    user_id      INTEGER PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    spoiler_free BOOLEAN NOT NULL DEFAULT TRUE,
    updated_at   TIMESTAMP NOT NULL
);

-- +goose Down
DROP TABLE user_sports_prefs;
DROP TABLE user_followed_leagues;
DROP TABLE user_followed_teams;
ALTER TABLE sports_events DROP COLUMN away_score;
ALTER TABLE sports_events DROP COLUMN home_score;
