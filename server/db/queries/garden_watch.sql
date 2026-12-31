-- name: WatchWorkspaces :many
SELECT * FROM workspace ORDER BY id;

-- name: SensorSources :many
SELECT * FROM sensor_sources WHERE workspace_id=$1 ORDER BY kind;

-- name: SensorSource :one
SELECT * FROM sensor_sources WHERE workspace_id=$1 AND kind=$2;

-- name: EnabledHomeAssistantSources :many
SELECT * FROM sensor_sources WHERE kind='HOME_ASSISTANT' AND enabled AND base_url<>'' ORDER BY id;

-- name: SensorSourceByToken :one
SELECT * FROM sensor_sources WHERE ingest_token_hash=$1 AND enabled;

-- name: SaveSensorSource :one
INSERT INTO sensor_sources(id,workspace_id,kind,base_url,credential_ciphertext,enabled,tls_fingerprint)
VALUES($1,$2,$3,$4,$5,$6,$7)
ON CONFLICT(workspace_id,kind) DO UPDATE SET base_url=EXCLUDED.base_url,credential_ciphertext=EXCLUDED.credential_ciphertext,
 enabled=EXCLUDED.enabled,tls_fingerprint=EXCLUDED.tls_fingerprint,last_error=NULL,revision=sensor_sources.revision+1
RETURNING *;

-- name: SetSensorToken :one
INSERT INTO sensor_sources(id,workspace_id,kind,ingest_token_hash) VALUES($1,$2,$3,$4)
ON CONFLICT(workspace_id,kind) DO UPDATE SET ingest_token_hash=EXCLUDED.ingest_token_hash,enabled=sensor_sources.enabled OR EXCLUDED.kind='ECOWITT',revision=sensor_sources.revision+1
RETURNING *;

-- name: DeleteSensorSource :execrows
DELETE FROM sensor_sources WHERE workspace_id=$1 AND kind=$2;

-- name: MarkSensorSource :exec
UPDATE sensor_sources SET last_attempt_at=sqlc.arg(at)::timestamptz,
 last_success_at=CASE WHEN sqlc.narg(error)::text IS NULL THEN sqlc.arg(at)::timestamptz ELSE last_success_at END,
 last_error=sqlc.narg(error)::text
WHERE id=$1;

-- name: SoilSensors :many
SELECT s.*, src.kind AS source_kind, p.name AS plant_name, l.name AS location_name,
 r.moisture_pct AS last_pct, r.observed_at AS last_at
FROM soil_sensors s JOIN sensor_sources src ON src.id=s.source_id
LEFT JOIN plants p ON p.id=s.plant_id LEFT JOIN locations l ON l.id=s.location_id
LEFT JOIN LATERAL (SELECT moisture_pct,observed_at FROM soil_readings WHERE sensor_id=s.id ORDER BY bucket DESC LIMIT 1) r ON true
WHERE s.workspace_id=$1 ORDER BY lower(s.name),s.id;

-- name: SoilSensor :one
SELECT * FROM soil_sensors WHERE workspace_id=$1 AND id=$2;

-- name: SourceSensors :many
SELECT * FROM soil_sensors WHERE source_id=$1 ORDER BY external_id;

-- name: AddSoilSensor :one
INSERT INTO soil_sensors(id,workspace_id,source_id,external_id,name) VALUES($1,$2,$3,$4,$5)
ON CONFLICT(source_id,external_id) DO UPDATE SET external_id=EXCLUDED.external_id
RETURNING *;

-- name: AddGatewaySensor :one
-- No row when the owner removed this channel.
INSERT INTO soil_sensors(id,workspace_id,source_id,external_id,name)
SELECT sqlc.arg(id),s.workspace_id,s.id,sqlc.arg(external_id)::text,sqlc.arg(name) FROM sensor_sources s
WHERE s.id=sqlc.arg(source_id) AND NOT sqlc.arg(external_id)::text=ANY(s.ignored_channels)
ON CONFLICT(source_id,external_id) DO UPDATE SET external_id=EXCLUDED.external_id
RETURNING *;

-- name: IgnoreGatewayChannel :exec
UPDATE sensor_sources src SET ignored_channels=array_append(array_remove(src.ignored_channels,s.external_id),s.external_id)
FROM soil_sensors s WHERE s.workspace_id=$1 AND s.id=$2 AND src.id=s.source_id AND src.kind='ECOWITT';

-- name: RestoreGatewayChannel :execrows
UPDATE sensor_sources SET ignored_channels=array_remove(ignored_channels,sqlc.arg(channel)::text)
WHERE workspace_id=$1 AND kind='ECOWITT' AND sqlc.arg(channel)::text=ANY(ignored_channels);

-- name: UpdateSoilSensor :one
UPDATE soil_sensors SET name=$3,plant_id=$4,location_id=$5,dry_below=$6,wet_above=$7,revision=revision+1
WHERE workspace_id=$1 AND id=$2 AND revision=$8 RETURNING *;

-- name: DeleteSoilSensor :execrows
DELETE FROM soil_sensors WHERE workspace_id=$1 AND id=$2;

-- name: SetSensorBattery :exec
UPDATE soil_sensors SET battery_volts=$2,battery_pct=$3,battery_low=$4 WHERE id=$1;

-- name: AddSoilReading :exec
INSERT INTO soil_readings(sensor_id,bucket,observed_at,moisture_pct)
VALUES($1,date_bin('10 minutes',$2::timestamptz,'2000-01-01T00:00:00Z'),$2,$3)
ON CONFLICT(sensor_id,bucket) DO UPDATE SET observed_at=EXCLUDED.observed_at,moisture_pct=EXCLUDED.moisture_pct
WHERE EXCLUDED.observed_at>=soil_readings.observed_at;

-- name: SoilReadingsSince :many
SELECT r.* FROM soil_readings r JOIN soil_sensors s ON s.id=r.sensor_id
WHERE s.workspace_id=$1 AND r.bucket>=$2 ORDER BY r.sensor_id,r.bucket;

-- name: SoilReadingSeries :many
-- Hourly means keep a 90-day chart bounded.
SELECT date_bin('1 hour',r.bucket,'2000-01-01T00:00:00Z')::timestamptz AS at, round(avg(r.moisture_pct),1)::numeric AS pct
FROM soil_readings r JOIN soil_sensors s ON s.id=r.sensor_id
WHERE s.workspace_id=$1 AND s.id=$2 AND r.bucket>=$3 GROUP BY 1 ORDER BY 1;

-- name: PruneSoilReadings :exec
DELETE FROM soil_readings WHERE bucket<$1;

-- name: SaveWeatherDay :exec
INSERT INTO garden_weather_days(workspace_id,day,latitude,longitude,high_c,low_c,rain_mm,rain_chance,et0_mm,wind_kmh,fetched_at,hourly_c,cloud_pct,wmo_code)
VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)
ON CONFLICT(workspace_id,day) DO UPDATE SET latitude=EXCLUDED.latitude,longitude=EXCLUDED.longitude,high_c=EXCLUDED.high_c,low_c=EXCLUDED.low_c,
 rain_mm=EXCLUDED.rain_mm,rain_chance=EXCLUDED.rain_chance,et0_mm=EXCLUDED.et0_mm,wind_kmh=EXCLUDED.wind_kmh,fetched_at=EXCLUDED.fetched_at,hourly_c=EXCLUDED.hourly_c,cloud_pct=EXCLUDED.cloud_pct,wmo_code=EXCLUDED.wmo_code;

-- name: GardenWeatherDays :many
-- A moved garden never reuses weather recorded for its previous location.
SELECT d.* FROM garden_weather_days d JOIN workspace w ON w.id=d.workspace_id
WHERE d.workspace_id=$1 AND d.latitude=w.latitude AND d.longitude=w.longitude
AND d.day BETWEEN sqlc.arg(from_day)::date AND sqlc.arg(to_day)::date ORDER BY d.day;

-- name: LastWeatherFetch :one
SELECT max(d.fetched_at)::timestamptz AS at FROM garden_weather_days d JOIN workspace w ON w.id=d.workspace_id
WHERE d.workspace_id=$1 AND d.latitude=w.latitude AND d.longitude=w.longitude HAVING max(d.fetched_at) IS NOT NULL;

-- name: FrostAlertSince :one
SELECT EXISTS(SELECT 1 FROM notifications WHERE workspace_id=$1 AND dedup_key LIKE 'garden|FROST|%' AND created_at>=$2);

-- name: PruneWeatherDays :exec
DELETE FROM garden_weather_days WHERE day<$1;

-- name: WatchPlants :many
SELECT p.id,p.name,p.cultivar,p.scientific_name,p.category,coalesce(c.placement::text,'')::text AS placement,c.pot_volume_liters,c.location_id,l.name AS location_name,coalesce(l.situation::text,'')::text AS situation,
 wa.last_water,wa.waterings_30d,w.water_need,w.tender,coalesce(w.revision,0)::int AS watch_revision
FROM plants p LEFT JOIN plant_watch_settings w ON w.plant_id=p.id
LEFT JOIN LATERAL (SELECT * FROM plant_contexts WHERE plant_id=p.id AND effective_from<=now() ORDER BY effective_from DESC,created_at DESC LIMIT 1) c ON true
LEFT JOIN locations l ON l.id=c.location_id
LEFT JOIN LATERAL (SELECT max(occurred_at)::timestamptz AS last_water,count(*) FILTER (WHERE occurred_at>now()-interval '30 days') AS waterings_30d
 FROM activities WHERE plant_id=p.id AND kind='WATER' AND voided_at IS NULL) wa ON true
WHERE p.workspace_id=$1 AND p.status='ACTIVE' ORDER BY lower(p.name),p.id LIMIT 300;

-- name: WatchSettings :one
SELECT * FROM garden_watch_settings WHERE workspace_id=$1;

-- name: SaveWatchSettings :one
INSERT INTO garden_watch_settings(workspace_id,photo_checks,daily_brief,alerts,units,frost_c,heat_c,wind_kmh) VALUES($1,$2,$3,$4,$5,$6,$7,$8)
ON CONFLICT(workspace_id) DO UPDATE SET photo_checks=EXCLUDED.photo_checks,daily_brief=EXCLUDED.daily_brief,alerts=EXCLUDED.alerts,units=EXCLUDED.units,
 frost_c=EXCLUDED.frost_c,heat_c=EXCLUDED.heat_c,wind_kmh=EXCLUDED.wind_kmh,revision=garden_watch_settings.revision+1
RETURNING *;

-- name: PlantWatchSettings :one
SELECT * FROM plant_watch_settings WHERE workspace_id=$1 AND plant_id=$2;

-- name: SavePlantWatchSettings :execrows
INSERT INTO plant_watch_settings AS w(plant_id,workspace_id,water_need,tender)
SELECT p.id,p.workspace_id,sqlc.narg(water_need),sqlc.narg(tender) FROM plants p WHERE p.id=sqlc.arg(plant_id) AND p.workspace_id=sqlc.arg(workspace_id)
ON CONFLICT(plant_id) DO UPDATE SET water_need=EXCLUDED.water_need,tender=EXCLUDED.tender,revision=w.revision+1
WHERE w.revision=sqlc.arg(revision)::int;

-- name: SoilWeeks :many
-- Weekly means, newest week first: week 0 is the last seven days.
SELECT r.sensor_id,floor(extract(epoch FROM sqlc.arg(now)::timestamptz-r.bucket)/604800)::int AS weeks_ago,
 round(avg(r.moisture_pct),1)::float8 AS mean,min(r.moisture_pct)::float8 AS low,max(r.moisture_pct)::float8 AS high,count(DISTINCT date(r.bucket))::int AS days
FROM soil_readings r JOIN soil_sensors s ON s.id=r.sensor_id
WHERE s.workspace_id=$1 AND r.bucket>sqlc.arg(now)::timestamptz-interval '84 days' AND r.bucket<=sqlc.arg(now)::timestamptz
GROUP BY 1,2 ORDER BY 1,2;

-- name: WateringDays :many
-- One row per plant and local day, so two entries on one day are one watering.
SELECT DISTINCT a.plant_id,(a.occurred_at AT TIME ZONE sqlc.arg(zone)::text)::date AS day
FROM activities a JOIN plants p ON p.id=a.plant_id
WHERE a.workspace_id=$1 AND a.kind='WATER' AND a.voided_at IS NULL AND p.status='ACTIVE'
 AND a.occurred_at>sqlc.arg(now)::timestamptz-interval '400 days' AND a.occurred_at<=sqlc.arg(now)::timestamptz ORDER BY 1,2;

-- name: PlantNotes :many
SELECT a.kind,a.occurred_at,left(a.note,240)::text AS note FROM activities a
WHERE a.workspace_id=$1 AND a.plant_id=$2 AND a.voided_at IS NULL AND coalesce(a.note,'')<>'' AND a.occurred_at>now()-interval '60 days'
ORDER BY a.occurred_at DESC LIMIT 6;

-- name: EnqueuePhotoChecks :execrows
-- Fresh uploads only: importing an old album never floods the model.
INSERT INTO photo_checks(id,workspace_id,plant_id,photo_id,previous_photo_id)
SELECT gen_random_uuid(),ph.workspace_id,ph.plant_id,ph.id,prev.id
FROM plant_photos ph JOIN assets a ON a.id=ph.asset_id JOIN plants p ON p.id=ph.plant_id
LEFT JOIN LATERAL (SELECT o.id FROM plant_photos o JOIN assets oa ON oa.id=o.asset_id
 WHERE o.plant_id=ph.plant_id AND o.id<>ph.id AND o.deleted_at IS NULL AND oa.state='READY'
 AND coalesce(o.taken_at,o.created_at)<coalesce(ph.taken_at,ph.created_at)-interval '12 hours'
 ORDER BY (o.viewpoint=ph.viewpoint) DESC,coalesce(o.taken_at,o.created_at) DESC LIMIT 1) prev ON true
WHERE ph.workspace_id=$1 AND ph.deleted_at IS NULL AND a.state='READY' AND p.status='ACTIVE'
 AND ph.created_at>now()-interval '2 days' AND (ph.taken_at IS NULL OR ph.taken_at>now()-interval '30 days')
ON CONFLICT(photo_id) DO NOTHING;

-- name: RequestPhotoCheck :one
INSERT INTO photo_checks(id,workspace_id,plant_id,photo_id,previous_photo_id)
SELECT $1,ph.workspace_id,ph.plant_id,ph.id,prev.id
FROM plant_photos ph JOIN assets a ON a.id=ph.asset_id JOIN plants p ON p.id=ph.plant_id
LEFT JOIN LATERAL (SELECT o.id FROM plant_photos o JOIN assets oa ON oa.id=o.asset_id
 WHERE o.plant_id=ph.plant_id AND o.id<>ph.id AND o.deleted_at IS NULL AND oa.state='READY'
 AND coalesce(o.taken_at,o.created_at)<coalesce(ph.taken_at,ph.created_at)-interval '12 hours'
 ORDER BY (o.viewpoint=ph.viewpoint) DESC,coalesce(o.taken_at,o.created_at) DESC LIMIT 1) prev ON true
WHERE ph.workspace_id=$2 AND ph.id=$3 AND ph.deleted_at IS NULL AND a.state='READY' AND p.status='ACTIVE'
ON CONFLICT(photo_id) DO UPDATE SET state='PENDING',attempts=0,claimed_at=NULL,verdict=NULL,result=NULL,error=NULL,finished_at=NULL,dismissed_at=NULL,
 previous_photo_id=EXCLUDED.previous_photo_id,created_at=now()
WHERE photo_checks.state IN ('READY','FAILED')
RETURNING *;

-- name: ClaimPhotoCheck :one
UPDATE photo_checks SET state='RUNNING',attempts=attempts+1,claimed_at=now()
WHERE id=(SELECT c.id FROM photo_checks c WHERE c.workspace_id=$1 AND c.attempts<3
 AND (c.state='PENDING' AND (c.claimed_at IS NULL OR c.claimed_at<now()-interval '2 minutes') OR c.state='RUNNING' AND c.claimed_at<sqlc.arg(stale_before)::timestamptz)
 ORDER BY c.created_at,c.id LIMIT 1 FOR UPDATE SKIP LOCKED)
RETURNING *;

-- name: FailExhaustedPhotoChecks :exec
UPDATE photo_checks SET state='FAILED',error='The check was interrupted too many times.',finished_at=now()
WHERE state='RUNNING' AND attempts>=3 AND claimed_at<sqlc.arg(stale_before)::timestamptz;

-- name: FinishPhotoCheck :execrows
UPDATE photo_checks SET state=sqlc.arg(state),verdict=sqlc.narg(verdict),result=sqlc.narg(result),model=sqlc.narg(model),error=sqlc.narg(error),
 finished_at=CASE WHEN sqlc.arg(state)='PENDING' THEN NULL ELSE now() END
WHERE id=$1 AND state='RUNNING' AND attempts=$2;

-- name: PhotoChecks :many
SELECT c.*,p.name AS plant_name,ph.asset_id,ph.taken_at,ph.caption FROM photo_checks c JOIN plants p ON p.id=c.plant_id JOIN plant_photos ph ON ph.id=c.photo_id
WHERE c.workspace_id=$1 AND ph.deleted_at IS NULL AND (sqlc.narg(plant_id)::uuid IS NULL OR c.plant_id=sqlc.narg(plant_id)::uuid)
ORDER BY c.created_at DESC,c.id DESC LIMIT $2;

-- name: DismissPhotoCheck :execrows
UPDATE photo_checks SET dismissed_at=coalesce(dismissed_at,now()) WHERE workspace_id=$1 AND id=$2 AND state IN ('READY','FAILED');

-- name: WatchPhotoAssets :many
SELECT id,asset_id FROM plant_photos WHERE workspace_id=$1 AND id=ANY($2::uuid[]) AND deleted_at IS NULL;

-- name: ChatPhoto :one
SELECT ph.id,ph.plant_id,ph.asset_id,ph.caption,coalesce(ph.taken_at,ph.created_at)::timestamptz AS at,p.name AS plant_name
FROM plant_photos ph JOIN assets a ON a.id=ph.asset_id JOIN plants p ON p.id=ph.plant_id
WHERE ph.workspace_id=$1 AND ph.id=$2 AND ph.deleted_at IS NULL AND a.state='READY';

-- name: WateredSince :many
-- By when it was recorded: a backdated watering is news to an earlier brief too.
SELECT DISTINCT plant_id FROM activities WHERE workspace_id=$1 AND kind='WATER' AND voided_at IS NULL AND created_at>$2;

-- name: CreateBrief :one
INSERT INTO garden_briefs(id,workspace_id,local_day,requested) VALUES($1,$2,$3,$4)
ON CONFLICT DO NOTHING RETURNING *;

-- name: ClaimBrief :one
UPDATE garden_briefs SET state='RUNNING',attempts=attempts+1,claimed_at=now()
WHERE id=(SELECT b.id FROM garden_briefs b WHERE b.workspace_id=$1 AND b.attempts<3
 AND (b.state='PENDING' AND (b.claimed_at IS NULL OR b.claimed_at<now()-interval '2 minutes') OR b.state='RUNNING' AND b.claimed_at<sqlc.arg(stale_before)::timestamptz)
 ORDER BY b.created_at LIMIT 1 FOR UPDATE SKIP LOCKED)
RETURNING *;

-- name: FailExhaustedBriefs :exec
UPDATE garden_briefs SET state='FAILED',error='The brief was interrupted too many times.',finished_at=now()
WHERE state='RUNNING' AND attempts>=3 AND claimed_at<sqlc.arg(stale_before)::timestamptz;

-- name: FinishBrief :execrows
UPDATE garden_briefs SET state=sqlc.arg(state),result=sqlc.narg(result),model=sqlc.narg(model),error=sqlc.narg(error),
 finished_at=CASE WHEN sqlc.arg(state)='PENDING' THEN NULL ELSE now() END
WHERE id=$1 AND state='RUNNING' AND attempts=$2;

-- name: LatestReadyBrief :one
SELECT * FROM garden_briefs WHERE workspace_id=$1 AND state='READY' ORDER BY created_at DESC LIMIT 1;

-- name: LatestBrief :one
SELECT * FROM garden_briefs WHERE workspace_id=$1 ORDER BY created_at DESC LIMIT 1;

-- name: PruneBriefs :exec
DELETE FROM garden_briefs WHERE created_at<$1;

-- name: GardenAIAttempts :one
-- Model calls since an instant: separate daily allowances, shared monthly ceiling.
SELECT count(*) FILTER (WHERE kind='PHOTO') AS photo_attempts, count(*) FILTER (WHERE kind='BRIEF') AS brief_attempts,
 count(*) FILTER (WHERE kind='CHAT') AS chat_attempts, count(*) FILTER (WHERE billable) AS billable_attempts
FROM garden_ai_calls WHERE workspace_id=$1 AND created_at>=$2;

-- name: RecordGardenAICall :exec
INSERT INTO garden_ai_calls(workspace_id,kind,billable) VALUES($1,$2,$3);

-- name: PruneGardenAICalls :exec
DELETE FROM garden_ai_calls WHERE created_at<$1;

-- name: RecentGardenActivity :many
SELECT a.plant_id,p.name AS plant_name,a.kind,a.occurred_at,left(coalesce(a.note,''),240)::text AS note FROM activities a JOIN plants p ON p.id=a.plant_id
WHERE a.workspace_id=$1 AND a.voided_at IS NULL AND a.occurred_at>now()-interval '21 days' AND p.status='ACTIVE' ORDER BY a.occurred_at DESC LIMIT 40;

-- name: ExportSensorSources :many
SELECT (to_jsonb(t)-'credential_ciphertext'-'ingest_token_hash')::jsonb AS row FROM sensor_sources t WHERE workspace_id=$1 ORDER BY id;
-- name: ExportSoilSensors :many
SELECT to_jsonb(t)::jsonb AS row FROM soil_sensors t WHERE workspace_id=$1 ORDER BY id;
-- name: ExportSoilReadings :many
SELECT to_jsonb(r)::jsonb AS row FROM soil_readings r JOIN soil_sensors s ON s.id=r.sensor_id WHERE s.workspace_id=$1 ORDER BY r.sensor_id,r.bucket;
-- name: ExportWatchSettings :many
SELECT to_jsonb(t)::jsonb AS row FROM garden_watch_settings t WHERE workspace_id=$1;
-- name: ExportPlantWatchSettings :many
SELECT to_jsonb(t)::jsonb AS row FROM plant_watch_settings t WHERE workspace_id=$1 ORDER BY plant_id;
-- name: ExportPhotoChecks :many
SELECT to_jsonb(t)::jsonb AS row FROM photo_checks t WHERE workspace_id=$1 ORDER BY created_at,id;
-- name: ExportGardenBriefs :many
SELECT to_jsonb(t)::jsonb AS row FROM garden_briefs t WHERE workspace_id=$1 ORDER BY created_at,id;
