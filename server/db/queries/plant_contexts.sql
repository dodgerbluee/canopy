-- name: InsertPlantContext :one
-- The caller's "now" comes from the application's clock, and readers compare
-- with the database's. A context up to a minute ahead is clock difference,
-- so it starts now; otherwise it would be missing until the database caught up.
INSERT INTO plant_contexts (id, workspace_id, plant_id, effective_from, location_id, placement, pot_volume_liters, medium_note, light_note)
VALUES (sqlc.arg('id'), sqlc.arg('workspace_id'), sqlc.arg('plant_id'),
  CASE WHEN sqlc.arg('effective_from')::timestamptz <= clock_timestamp() + interval '1 minute'
    THEN LEAST(sqlc.arg('effective_from')::timestamptz, clock_timestamp())
    ELSE sqlc.arg('effective_from')::timestamptz END,
  sqlc.narg('location_id'), sqlc.arg('placement'), sqlc.narg('pot_volume_liters'), sqlc.narg('medium_note'), sqlc.narg('light_note'))
RETURNING *;

-- name: GetCurrentContext :one
-- clock_timestamp(), not now(): now() is the transaction start, which
-- would hide a just-inserted effective-now row from the collection-care
-- hook running inside the same transaction.
SELECT * FROM plant_contexts
WHERE plant_id = $1 AND effective_from <= clock_timestamp()
ORDER BY effective_from DESC, created_at DESC
LIMIT 1;

-- name: ListContextsForPlant :many
SELECT * FROM plant_contexts WHERE plant_id = $1 ORDER BY effective_from DESC LIMIT sqlc.arg('limit_count');
