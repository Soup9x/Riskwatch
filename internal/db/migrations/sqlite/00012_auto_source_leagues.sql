-- +goose Up
-- Automatic channel sources can keep only games of chosen leagues
-- (comma-separated sports_leagues ids). Empty means any game.
ALTER TABLE auto_sources ADD COLUMN league_ids TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE auto_sources DROP COLUMN league_ids;
