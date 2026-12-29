-- +goose Up
-- Garden watch: soil sensors, a rolling daily weather series, automatic photo
-- checks and the garden brief. Everything here is advisory evidence: no row
-- ever records that a plant was watered or completes scheduled care.

CREATE TABLE sensor_sources (
    id uuid PRIMARY KEY,
    workspace_id uuid NOT NULL REFERENCES workspace(id) ON DELETE CASCADE,
    kind text NOT NULL CHECK (kind IN ('HOME_ASSISTANT','ECOWITT')),
    -- Home Assistant only: origin plus an encrypted long-lived token.
    base_url text NOT NULL DEFAULT '' CHECK (char_length(base_url) <= 500),
    credential_ciphertext bytea NOT NULL DEFAULT ''::bytea,
    -- SHA-256 of the bearer token this source presents to Canopy.
    ingest_token_hash text UNIQUE CHECK (ingest_token_hash ~ '^[0-9a-f]{64}$'),
    enabled boolean NOT NULL DEFAULT true,
    last_attempt_at timestamptz,
    last_success_at timestamptz,
    last_error text CHECK (char_length(last_error) <= 300),
    revision integer NOT NULL DEFAULT 1 CHECK (revision > 0),
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (workspace_id, kind)
);

CREATE TABLE soil_sensors (
    id uuid PRIMARY KEY,
    workspace_id uuid NOT NULL REFERENCES workspace(id) ON DELETE CASCADE,
    source_id uuid NOT NULL REFERENCES sensor_sources(id) ON DELETE CASCADE,
    external_id text NOT NULL CHECK (char_length(external_id) BETWEEN 1 AND 255),
    name text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 160),
    -- A probe watches one plant or one bed; NULL/NULL is "not placed yet".
    plant_id uuid REFERENCES plants(id) ON DELETE SET NULL,
    location_id uuid REFERENCES locations(id) ON DELETE SET NULL,
    dry_below smallint NOT NULL DEFAULT 30 CHECK (dry_below BETWEEN 0 AND 99),
    wet_above smallint NOT NULL DEFAULT 65 CHECK (wet_above BETWEEN 1 AND 100),
    battery_volts numeric(5,2) CHECK (battery_volts BETWEEN 0 AND 100),
    revision integer NOT NULL DEFAULT 1 CHECK (revision > 0),
    created_at timestamptz NOT NULL DEFAULT now(),
    CHECK (dry_below < wet_above),
    CHECK (num_nonnulls(plant_id, location_id) <= 1),
    UNIQUE (source_id, external_id)
);
CREATE INDEX soil_sensors_workspace_idx ON soil_sensors(workspace_id, name, id);

-- One row per sensor per ten-minute bucket keeps a year of history small.
CREATE TABLE soil_readings (
    sensor_id uuid NOT NULL REFERENCES soil_sensors(id) ON DELETE CASCADE,
    bucket timestamptz NOT NULL,
    observed_at timestamptz NOT NULL,
    moisture_pct numeric(5,2) NOT NULL CHECK (moisture_pct BETWEEN 0 AND 100),
    PRIMARY KEY (sensor_id, bucket)
);

CREATE TABLE garden_weather_days (
    workspace_id uuid NOT NULL REFERENCES workspace(id) ON DELETE CASCADE,
    day date NOT NULL,
    latitude numeric(9,6) NOT NULL,
    longitude numeric(9,6) NOT NULL,
    high_c numeric(5,2),
    low_c numeric(5,2),
    rain_mm numeric(7,2) CHECK (rain_mm >= 0),
    rain_chance smallint CHECK (rain_chance BETWEEN 0 AND 100),
    et0_mm numeric(6,2) CHECK (et0_mm >= 0),
    wind_kmh numeric(6,2) CHECK (wind_kmh >= 0),
    fetched_at timestamptz NOT NULL,
    PRIMARY KEY (workspace_id, day)
);

-- NULL means "automatic": on when the assigned model runs on the owner's own
-- network, off until chosen when it would send garden data to a hosted service.
CREATE TABLE garden_watch_settings (
    workspace_id uuid PRIMARY KEY REFERENCES workspace(id) ON DELETE CASCADE,
    photo_checks boolean,
    daily_brief boolean,
    alerts boolean NOT NULL DEFAULT true,
    units text NOT NULL DEFAULT 'IMPERIAL' CHECK (units IN ('METRIC','IMPERIAL')),
    revision integer NOT NULL DEFAULT 1 CHECK (revision > 0)
);

CREATE TABLE photo_checks (
    id uuid PRIMARY KEY,
    workspace_id uuid NOT NULL REFERENCES workspace(id) ON DELETE CASCADE,
    plant_id uuid NOT NULL REFERENCES plants(id) ON DELETE CASCADE,
    photo_id uuid NOT NULL UNIQUE REFERENCES plant_photos(id) ON DELETE CASCADE,
    previous_photo_id uuid REFERENCES plant_photos(id) ON DELETE SET NULL,
    state text NOT NULL DEFAULT 'PENDING' CHECK (state IN ('PENDING','RUNNING','READY','FAILED')),
    attempts smallint NOT NULL DEFAULT 0 CHECK (attempts BETWEEN 0 AND 20),
    claimed_at timestamptz,
    verdict text CHECK (verdict IN ('HEALTHY','WATCH','ACT','UNCLEAR')),
    result jsonb CHECK (jsonb_typeof(result) = 'object'),
    model text CHECK (char_length(model) <= 200),
    error text CHECK (char_length(error) <= 300),
    dismissed_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    finished_at timestamptz,
    CHECK ((state = 'READY') = (verdict IS NOT NULL AND result IS NOT NULL))
);
CREATE INDEX photo_checks_workspace_idx ON photo_checks(workspace_id, created_at DESC, id DESC);
CREATE INDEX photo_checks_plant_idx ON photo_checks(plant_id, created_at DESC);

CREATE TABLE garden_briefs (
    id uuid PRIMARY KEY,
    workspace_id uuid NOT NULL REFERENCES workspace(id) ON DELETE CASCADE,
    local_day date NOT NULL,
    requested boolean NOT NULL DEFAULT false,
    state text NOT NULL DEFAULT 'PENDING' CHECK (state IN ('PENDING','RUNNING','READY','FAILED')),
    attempts smallint NOT NULL DEFAULT 0 CHECK (attempts BETWEEN 0 AND 20),
    claimed_at timestamptz,
    result jsonb CHECK (jsonb_typeof(result) = 'object'),
    model text CHECK (char_length(model) <= 200),
    error text CHECK (char_length(error) <= 300),
    created_at timestamptz NOT NULL DEFAULT now(),
    finished_at timestamptz,
    CHECK ((state = 'READY') = (result IS NOT NULL))
);
CREATE INDEX garden_briefs_workspace_idx ON garden_briefs(workspace_id, created_at DESC);
CREATE UNIQUE INDEX garden_briefs_live_uk ON garden_briefs(workspace_id) WHERE state IN ('PENDING','RUNNING');
CREATE UNIQUE INDEX garden_briefs_daily_uk ON garden_briefs(workspace_id, local_day) WHERE NOT requested;

-- One row per background or chat model call. Rechecks and repairs count too, so
-- allowances and the monthly ceiling cannot be sidestepped by retrying.
CREATE TABLE garden_ai_calls (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    workspace_id uuid NOT NULL REFERENCES workspace(id) ON DELETE CASCADE,
    kind text NOT NULL CHECK (kind IN ('PHOTO','BRIEF','CHAT')),
    billable boolean NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX garden_ai_calls_workspace_idx ON garden_ai_calls(workspace_id, created_at DESC);

ALTER TYPE notification_ref_kind ADD VALUE IF NOT EXISTS 'GARDEN_WATCH';

-- +goose Down
DELETE FROM notifications WHERE ref_kind::text='GARDEN_WATCH';
DROP TABLE garden_ai_calls;
DROP TABLE garden_briefs;
DROP TABLE photo_checks;
DROP TABLE garden_watch_settings;
DROP TABLE garden_weather_days;
DROP TABLE soil_readings;
DROP TABLE soil_sensors;
DROP TABLE sensor_sources;
-- PostgreSQL enum labels are retained on rollback, as with the care enums.
