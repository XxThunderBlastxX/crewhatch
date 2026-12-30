-- name: ListProviders :many
SELECT * FROM providers WHERE workspace_id = $1 ORDER BY kind;

-- name: GetProvider :one
SELECT * FROM providers WHERE id = $1 AND workspace_id = $2;

-- name: GetChosenModel :one
SELECT sqlc.embed(p), w.model FROM workspaces w JOIN providers p ON p.id = w.provider_id WHERE w.id = $1;

-- name: DropMovedProvider :exec
-- A new address is another service, so the old model choice goes with it.
DELETE FROM providers WHERE workspace_id = $1 AND kind = $2 AND (url <> $3 OR format <> $4);

-- name: SaveProvider :one
INSERT INTO providers (id, workspace_id, kind, format, url, secret, created_by) VALUES ($1, $2, $3, $4, $5, $6, $7)
ON CONFLICT (workspace_id, kind) DO UPDATE SET id = excluded.id, secret = excluded.secret, created_by = excluded.created_by, updated_at = now()
RETURNING *;

-- name: DeleteProvider :execrows
DELETE FROM providers WHERE id = $1 AND workspace_id = $2;

-- name: ChooseModel :execrows
UPDATE workspaces w SET provider_id = p.id, model = @model FROM providers p
WHERE w.id = @workspace_id AND p.id = @provider_id AND p.workspace_id = w.id;
