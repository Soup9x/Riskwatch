-- +goose Up
-- When a stream got its current name (set on insert, rename or revival).
-- A time-only listing ("A vs B 3:00 PM") refers to the first such time
-- after it was named, so an old name is an old game. NULL: unknown
-- (streams named before this column existed).
ALTER TABLE streams ADD COLUMN name_since TIMESTAMP;

-- +goose Down
ALTER TABLE streams DROP COLUMN name_since;
