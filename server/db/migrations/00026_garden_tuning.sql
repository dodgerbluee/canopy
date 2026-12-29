-- +goose Up
-- AIW01: what a garden and its plants tolerate, hourly temperatures so a
-- passed frost stops warning, every way a probe reports its battery, and a
-- pinned certificate for Home Assistant on a self-signed address.
ALTER TABLE garden_weather_days ADD COLUMN hourly_c jsonb CHECK (jsonb_typeof(hourly_c) = 'array');
ALTER TABLE garden_watch_settings
    ADD COLUMN frost_c numeric(4,1) NOT NULL DEFAULT 2 CHECK (frost_c BETWEEN -15 AND 12),
    ADD COLUMN heat_c numeric(4,1) NOT NULL DEFAULT 35 CHECK (heat_c BETWEEN 20 AND 50),
    ADD COLUMN wind_kmh numeric(5,1) NOT NULL DEFAULT 60 CHECK (wind_kmh BETWEEN 20 AND 150);
ALTER TABLE soil_sensors
    ADD COLUMN battery_pct smallint CHECK (battery_pct BETWEEN 0 AND 100),
    ADD COLUMN battery_low boolean;
ALTER TABLE sensor_sources ADD COLUMN tls_fingerprint text CHECK (tls_fingerprint ~ '^[0-9a-f]{64}$');

-- NULL follows the automatic rule, which works from the plant's name.
CREATE TABLE plant_watch_settings (
    plant_id uuid PRIMARY KEY REFERENCES plants(id) ON DELETE CASCADE,
    workspace_id uuid NOT NULL REFERENCES workspace(id) ON DELETE CASCADE,
    water_need text CHECK (water_need IN ('LOW','MEDIUM','HIGH')),
    tender boolean,
    revision integer NOT NULL DEFAULT 1 CHECK (revision > 0)
);
CREATE INDEX plant_watch_settings_workspace_idx ON plant_watch_settings(workspace_id);

-- +goose Down
DROP TABLE plant_watch_settings;
ALTER TABLE sensor_sources DROP COLUMN tls_fingerprint;
ALTER TABLE soil_sensors DROP COLUMN battery_low, DROP COLUMN battery_pct;
ALTER TABLE garden_watch_settings DROP COLUMN wind_kmh, DROP COLUMN heat_c, DROP COLUMN frost_c;
ALTER TABLE garden_weather_days DROP COLUMN hourly_c;
