-- +goose Up
-- Key/value application settings (e.g. first-run state, UI defaults).
-- Conventions for all tables:
--   * INTEGER PRIMARY KEY ids (map to BIGINT GENERATED ... AS IDENTITY on Postgres)
--   * timestamps are TIMESTAMP columns written as UTC by Go code, never via
--     SQLite-only functions, so the schema ports cleanly to Postgres.
CREATE TABLE settings (
    key        TEXT PRIMARY KEY,
    value      TEXT NOT NULL,
    updated_at TIMESTAMP NOT NULL
);

-- +goose Down
DROP TABLE settings;
