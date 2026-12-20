-- +goose Up
-- backup marks a stream that automatic channels add as a stand-in rather
-- than one of the channel's own feeds: a team's channel or a local station
-- linked to that team's game. Such a station may show another game (a CBS
-- station when the game is on FOX), so failover keeps these after the
-- channel's own feeds whatever their picture (package health).
ALTER TABLE channel_streams ADD COLUMN backup INTEGER NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE channel_streams DROP COLUMN backup;
