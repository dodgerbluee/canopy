-- +goose Up
-- AIW01: a gateway uploads every channel it knows. Channels the owner removed
-- stay removed until brought back.
ALTER TABLE sensor_sources ADD COLUMN ignored_channels text[] NOT NULL DEFAULT '{}';

-- +goose Down
ALTER TABLE sensor_sources DROP COLUMN ignored_channels;
