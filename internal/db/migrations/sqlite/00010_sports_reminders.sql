-- +goose Up
-- Game reminders: each user can be reminded a few minutes before games of
-- the teams and leagues they follow, on their own notification destinations
-- or on shared ones an admin offers. Same conventions as 00001:
-- INTEGER PRIMARY KEY ids, TIMESTAMP columns written as UTC from Go, no
-- SQLite-only functions.

-- Reminder settings. Defaults: off, 15 minutes before, teams and leagues,
-- no quiet hours.
ALTER TABLE user_sports_prefs ADD COLUMN reminders_enabled BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE user_sports_prefs ADD COLUMN reminder_lead_minutes INTEGER NOT NULL DEFAULT 15;
ALTER TABLE user_sports_prefs ADD COLUMN remind_teams BOOLEAN NOT NULL DEFAULT TRUE;
ALTER TABLE user_sports_prefs ADD COLUMN remind_leagues BOOLEAN NOT NULL DEFAULT TRUE;
-- "HH:MM" in time_zone; both empty means no quiet hours.
ALTER TABLE user_sports_prefs ADD COLUMN quiet_start TEXT NOT NULL DEFAULT '';
ALTER TABLE user_sports_prefs ADD COLUMN quiet_end TEXT NOT NULL DEFAULT '';
-- IANA zone of the user's browser, for quiet hours and times in messages.
ALTER TABLE user_sports_prefs ADD COLUMN time_zone TEXT NOT NULL DEFAULT '';
-- Comma-separated ids of shared destinations the user chose.
ALTER TABLE user_sports_prefs ADD COLUMN reminder_destinations TEXT NOT NULL DEFAULT '';
-- Origin the user opens Riskwatch at, for watch links when no base URL is set.
ALTER TABLE user_sports_prefs ADD COLUMN link_base TEXT NOT NULL DEFAULT '';

-- A destination with a user is that user's own: it only receives their
-- reminders and is not listed to admins. NULL is a shared (admin) one.
ALTER TABLE notification_destinations ADD COLUMN user_id INTEGER REFERENCES users (id) ON DELETE CASCADE;
CREATE INDEX notification_destinations_user ON notification_destinations (user_id);

-- Reminders already sent, so restarts and schedule changes never repeat
-- one. league_label and teams find the same game listed by two sources.
CREATE TABLE sports_reminders_sent (
    user_id      INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    event_id     INTEGER NOT NULL,
    league_label TEXT NOT NULL DEFAULT '',
    teams        TEXT NOT NULL DEFAULT '',
    title        TEXT NOT NULL DEFAULT '',
    start_at     TIMESTAMP NOT NULL,
    sent_at      TIMESTAMP NOT NULL,
    PRIMARY KEY (user_id, event_id)
);
CREATE INDEX sports_reminders_sent_time ON sports_reminders_sent (sent_at);

-- +goose Down
DROP TABLE sports_reminders_sent;
DROP INDEX notification_destinations_user;
ALTER TABLE notification_destinations DROP COLUMN user_id;
ALTER TABLE user_sports_prefs DROP COLUMN link_base;
ALTER TABLE user_sports_prefs DROP COLUMN reminder_destinations;
ALTER TABLE user_sports_prefs DROP COLUMN time_zone;
ALTER TABLE user_sports_prefs DROP COLUMN quiet_end;
ALTER TABLE user_sports_prefs DROP COLUMN quiet_start;
ALTER TABLE user_sports_prefs DROP COLUMN remind_leagues;
ALTER TABLE user_sports_prefs DROP COLUMN remind_teams;
ALTER TABLE user_sports_prefs DROP COLUMN reminder_lead_minutes;
ALTER TABLE user_sports_prefs DROP COLUMN reminders_enabled;
