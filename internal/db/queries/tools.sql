-- name: CreateConnection :one
INSERT INTO connections (id, workspace_id, name, url, header, secret, tools, created_by)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING *;

-- name: ListConnections :many
SELECT * FROM connections WHERE workspace_id = $1 ORDER BY created_at;

-- name: GetConnection :one
SELECT * FROM connections WHERE id = $1 AND workspace_id = $2;

-- name: SetConnectionTools :exec
UPDATE connections SET tools = $2, problem = '', checked_at = now() WHERE id = $1;

-- name: SetConnectionProblem :execrows
UPDATE connections SET problem = $2, checked_at = now() WHERE id = $1 AND problem <> $2;

-- name: DeleteConnection :execrows
DELETE FROM connections WHERE id = $1 AND workspace_id = $2;

-- name: GetBotTool :one
SELECT * FROM bot_tools WHERE bot_id = $1 AND category = $2;

-- name: SetToolRules :execrows
UPDATE bot_tools SET rules = $3, shared = $4, updated_at = now() WHERE bot_id = $1 AND category = $2;

-- name: CreateWorkbook :exec
INSERT INTO workbooks (workspace_id, category, data) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING;

-- name: GetWorkbook :one
SELECT * FROM workbooks WHERE workspace_id = $1 AND category = $2;

-- name: LockWorkbook :one
SELECT * FROM workbooks WHERE workspace_id = $1 AND category = $2 FOR UPDATE;

-- name: SaveWorkbook :exec
UPDATE workbooks SET previous = data, data = $3, version = version + 1, updated_at = now()
WHERE workspace_id = $1 AND category = $2;

-- name: UndoWorkbook :execrows
UPDATE workbooks SET data = previous, previous = NULL, version = version + 1, updated_at = now()
WHERE workspace_id = $1 AND category = $2 AND previous IS NOT NULL;

-- name: CreateToolCall :one
INSERT INTO tool_calls (workspace_id, channel_id, reply_id, message_id, bot_id, requested_by, category, option_id,
    connection_id, source, tool, title, input, changes, status)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15) RETURNING *;

-- name: GetToolCall :one
SELECT * FROM tool_calls WHERE id = $1;

-- name: ListToolCallsForMessages :many
SELECT * FROM tool_calls WHERE message_id = ANY(@message_ids::uuid[]);

-- name: DecideToolCall :one
-- A yes only counts for a day, so an old card can't surprise anyone.
UPDATE tool_calls SET status = @status::text, decided_by = @decided_by,
    finished_at = CASE WHEN @status::text = 'declined' THEN now() END
WHERE id = @id AND status = 'waiting' AND (@status::text = 'declined' OR created_at > now() - interval '1 day') RETURNING *;

-- name: BeginToolCall :one
UPDATE tool_calls SET status = 'running' WHERE id = $1 AND status = 'approved' RETURNING *;

-- name: FinishToolCall :one
UPDATE tool_calls SET status = $2, result = $3, finished_at = now() WHERE id = $1 AND status = 'running' RETURNING *;

-- name: ListInterruptedToolCalls :many
SELECT * FROM tool_calls WHERE status = 'running';

-- name: CountChangesInReply :one
SELECT count(*) FROM tool_calls WHERE reply_id = $1 AND (changes OR message_id IS NOT NULL);

-- name: ClaimResume :many
-- Answers with rows once for each reply: when all its actions are settled, the
-- reply itself is finished, and a person said yes to at least one.
UPDATE tool_calls t SET resumed = true
WHERE t.reply_id = $1 AND t.decided_by IS NOT NULL AND t.status IN ('done', 'failed') AND NOT t.resumed
    AND NOT EXISTS (SELECT 1 FROM tool_calls o WHERE o.reply_id = $1 AND o.status IN ('waiting', 'approved', 'running'))
    AND EXISTS (SELECT 1 FROM messages m WHERE m.id = $1 AND m.status <> 'working')
RETURNING *;

-- name: ListActivity :many
SELECT t.*, b.name AS bot_name, u.name AS requester_name, coalesce(d.name, '')::text AS decider_name,
    (NOT EXISTS (SELECT 1 FROM channel_viewers v WHERE v.channel_id = c.id AND v.user_id = @viewer))::boolean AS private
FROM tool_calls t JOIN bots b ON b.id = t.bot_id JOIN users u ON u.id = t.requested_by
JOIN channels c ON c.id = t.channel_id LEFT JOIN users d ON d.id = t.decided_by
WHERE t.workspace_id = @workspace_id AND t.created_at < @before
ORDER BY t.created_at DESC LIMIT @max_rows;

-- name: ListLookupsForMessages :many
-- What a bot read with its tools while it wrote a message. Changes have a card.
SELECT reply_id, source, count(*) FILTER (WHERE status = 'done') AS done, count(*) FILTER (WHERE status = 'failed') AS failed
FROM tool_calls WHERE reply_id = ANY(@message_ids::uuid[]) AND message_id IS NULL AND status IN ('done', 'failed')
GROUP BY reply_id, source ORDER BY min(created_at);

-- name: ListMessagesWithoutTools :many
-- Which of these messages no tool stands behind: not in that message, not
-- earlier in the same bot's work on the task, and not at a teammate it asked.
-- An answer reused from a few minutes ago counts as having one.
WITH RECURSIVE asked AS (
    SELECT r.reply_id AS root, o.reply_id AS reply, false AS reused
    FROM task_replies r JOIN messages m ON m.id = r.reply_id
    JOIN task_replies o ON o.task_id = r.task_id JOIN messages n ON n.id = o.reply_id AND n.bot_id = m.bot_id
    WHERE r.reply_id = ANY(@message_ids::uuid[])
    UNION
    SELECT q.message_id, q.message_id, q.reused FROM bot_requests q WHERE q.message_id = ANY(@message_ids::uuid[])
    UNION
    SELECT a.root, q.message_id, q.reused FROM asked a JOIN bot_requests q ON q.from_reply = a.reply
)
SELECT a.root::uuid AS id FROM asked a LEFT JOIN tool_calls t ON t.reply_id = a.reply AND t.status = 'done'
GROUP BY a.root HAVING count(t.id) = 0 AND NOT bool_or(a.reused);
