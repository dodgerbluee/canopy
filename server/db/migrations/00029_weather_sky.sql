-- +goose Up
-- AIW01: what the sky does, for the weather pictures. Existing rows are made
-- due again so the next check fills them in, without waiting three hours.
ALTER TABLE garden_weather_days
    ADD COLUMN cloud_pct smallint CHECK (cloud_pct BETWEEN 0 AND 100),
    ADD COLUMN wmo_code smallint CHECK (wmo_code BETWEEN 0 AND 99);
UPDATE garden_weather_days SET fetched_at = fetched_at - interval '3 hours';

-- +goose Down
ALTER TABLE garden_weather_days DROP COLUMN cloud_pct, DROP COLUMN wmo_code;
