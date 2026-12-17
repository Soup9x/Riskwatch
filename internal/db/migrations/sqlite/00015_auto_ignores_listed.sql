-- +goose Up
-- Whether a source still produces a deleted automatic channel (set by each
-- auto run). Entries nothing lists any more can be cleared at once.
ALTER TABLE auto_ignores ADD COLUMN listed BOOLEAN NOT NULL DEFAULT TRUE;

-- +goose Down
ALTER TABLE auto_ignores DROP COLUMN listed;
