-- name: CreatePairing :exec
INSERT INTO runner_pairings (code_hash, workspace_id, user_id, expires_at) VALUES ($1, $2, $3, $4);

-- name: TakePairing :one
DELETE FROM runner_pairings WHERE code_hash = $1 AND expires_at > now() RETURNING *;

-- name: CreateRunner :one
INSERT INTO runners (workspace_id, user_id, name, token_hash) VALUES ($1, $2, $3, $4) RETURNING *;

-- name: GetRunnerByToken :one
-- A runner stops working as soon as its owner leaves the workspace.
SELECT r.* FROM runners r JOIN members m ON m.workspace_id = r.workspace_id AND m.user_id = r.user_id
WHERE r.token_hash = $1;

-- name: GetRunner :one
SELECT * FROM runners WHERE id = $1;

-- name: ListRunnersForUser :many
SELECT * FROM runners WHERE workspace_id = $1 AND user_id = $2 ORDER BY created_at;

-- name: UpdateRunner :exec
UPDATE runners SET agents = $2, repos = $3, last_seen_at = now() WHERE id = $1;

-- name: DeleteRunner :execrows
DELETE FROM runners WHERE id = $1 AND user_id = $2;

-- name: CreateJob :one
INSERT INTO jobs (workspace_id, channel_id, message_id, requested_by, runner_id, agent, model, effort, repo, task, status)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11) RETURNING *;

-- name: ApproveJob :one
UPDATE jobs SET status = 'queued', agent = $3, model = $4, effort = $5 WHERE id = $1 AND requested_by = $2 AND status = 'proposed' RETURNING *;

-- name: GetJob :one
SELECT * FROM jobs WHERE id = $1;

-- name: ListJobsForMessages :many
SELECT * FROM jobs WHERE message_id = ANY(@message_ids::uuid[]);

-- name: ListJobsInChannel :many
SELECT * FROM jobs WHERE channel_id = $1 ORDER BY created_at DESC LIMIT 10;

-- name: ListQueuedJobs :many
SELECT * FROM jobs WHERE runner_id = $1 AND status = 'queued' ORDER BY created_at;

-- name: ListRunningJobs :many
SELECT * FROM jobs WHERE runner_id = $1 AND status = 'running';

-- name: StartJob :one
UPDATE jobs SET status = 'running', branch = $2, started_at = now()
WHERE id = $1 AND status = 'queued' RETURNING *;

-- name: FinishJob :one
-- The runner knows whether a branch was left. Without its word, the last known one stays.
UPDATE jobs SET status = $2, summary = $3, diffstat = $4, branch = CASE WHEN @keep_branch::boolean THEN branch ELSE @branch::text END, finished_at = now()
WHERE id = $1 AND status IN ('proposed', 'queued', 'running') RETURNING *;

-- name: AddJobEvent :execrows
INSERT INTO job_events (job_id, n, kind, text) VALUES ($1, $2, $3, $4) ON CONFLICT DO NOTHING;

-- name: ListJobEvents :many
SELECT * FROM job_events WHERE job_id = $1 ORDER BY n;
