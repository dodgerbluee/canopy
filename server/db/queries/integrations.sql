-- name: Integration :one
SELECT * FROM integrations WHERE workspace_id=$1 AND kind=$2;
-- name: SaveIntegration :one
-- No row comes back when someone else changed it since expected_revision.
INSERT INTO integrations(workspace_id,kind,enabled,settings,secret_ciphertext)
VALUES(sqlc.arg('workspace_id'),sqlc.arg('kind'),sqlc.arg('enabled'),sqlc.arg('settings'),sqlc.arg('secret_ciphertext'))
ON CONFLICT(workspace_id,kind) DO UPDATE SET enabled=excluded.enabled,settings=excluded.settings,secret_ciphertext=excluded.secret_ciphertext,revision=integrations.revision+1,updated_at=now()
WHERE integrations.revision=sqlc.arg('expected_revision')::int RETURNING *;
-- name: RemoveIntegration :execrows
DELETE FROM integrations WHERE workspace_id=$1 AND kind=$2 AND revision=$3;
-- name: LastEmailAttempt :one
SELECT state, error_code, attempted_at FROM delivery_attempts
WHERE workspace_id=$1 AND attempted_at > sqlc.arg('since') ORDER BY attempted_at DESC LIMIT 1;
-- name: ExportIntegrations :many
SELECT (to_jsonb(t)-'secret_ciphertext')::jsonb AS row FROM integrations t WHERE workspace_id=$1 ORDER BY kind;
