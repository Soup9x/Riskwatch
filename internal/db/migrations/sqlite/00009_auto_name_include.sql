-- +goose Up
-- Automatic channel sources can keep only streams whose names match a
-- pattern ("UFC" in a mixed PPV group). Empty means every name.
ALTER TABLE auto_sources ADD COLUMN name_include TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE auto_sources DROP COLUMN name_include;
