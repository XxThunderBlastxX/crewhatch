-- name: CreateTask :one
INSERT INTO tasks (workspace_id, channel_id, message_id, requested_by, deadline) VALUES ($1, $2, $3, $4, $5) RETURNING *;

-- name: GetTask :one
SELECT * FROM tasks WHERE id = $1;

-- name: GetTaskOfReply :one
SELECT t.* FROM tasks t JOIN task_replies r ON r.task_id = t.id WHERE r.reply_id = $1;

-- name: AddTaskReply :exec
INSERT INTO task_replies (reply_id, task_id) VALUES ($1, $2);

-- name: ListTasksForMessages :many
SELECT * FROM tasks WHERE message_id = ANY(@message_ids::uuid[]);

-- name: CountTaskRequest :one
-- Counts one more request, unless the task has ended or had its share.
UPDATE tasks SET requests = requests + 1 WHERE id = $1 AND status = 'running' AND requests < @most::int RETURNING requests;

-- name: AddTaskTokens :exec
UPDATE tasks SET tokens = tokens + $2 WHERE id = $1;

-- name: ResumeTask :execrows
UPDATE tasks SET status = 'running', deadline = $2 WHERE id = $1 AND status <> 'stopped';

-- name: SettleTask :one
-- Ends a task once none of its bots is writing any more.
UPDATE tasks t SET status = 'done' WHERE t.id = $1 AND t.status = 'running' AND NOT EXISTS (
    SELECT 1 FROM task_replies r JOIN messages m ON m.id = r.reply_id WHERE r.task_id = t.id AND m.status = 'working')
RETURNING *;

-- name: StopTask :one
UPDATE tasks SET status = 'stopped', stopped_by = $2 WHERE id = $1 AND status = 'running' RETURNING *;

-- name: ListTaskWorking :many
SELECT m.* FROM task_replies r JOIN messages m ON m.id = r.reply_id WHERE r.task_id = $1 AND m.status = 'working';

-- name: DeclineTaskActions :many
UPDATE tool_calls SET status = 'declined', decided_by = $2, finished_at = now()
WHERE reply_id IN (SELECT reply_id FROM task_replies WHERE task_id = $1) AND status IN ('waiting', 'approved') RETURNING *;

-- name: TouchMessage :one
UPDATE messages SET rev = $2 WHERE id = $1 RETURNING *;

-- name: CreateBotRequest :one
INSERT INTO bot_requests (task_id, message_id, from_reply, from_bot, to_bot, requested_by, goal, context, wants)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9) RETURNING *;

-- name: GetBotRequest :one
SELECT * FROM bot_requests WHERE id = $1;

-- name: AnswerQuestion :one
-- A question can be answered once.
UPDATE bot_requests SET status = 'working', reply = $3 WHERE id = $1 AND from_reply = $2 AND status = 'question' AND reply = '' RETURNING *;

-- name: FinishBotRequest :one
UPDATE bot_requests SET status = @status, answer = @answer, reused = @reused,
    question = CASE WHEN @question::text = '' THEN question ELSE @question::text END, finished_at = now()
WHERE id = @id AND status = 'working' RETURNING *;

-- name: CloseQuestions :many
-- A question nobody answered ends with the reply that caused it.
UPDATE bot_requests SET status = 'stopped' WHERE from_reply = $1 AND status = 'question' RETURNING *;

-- name: FindSameRequest :one
-- Only for the same person in the same chat, so access can't leak through it.
SELECT r.* FROM bot_requests r JOIN tasks t ON t.id = r.task_id
WHERE r.to_bot = @to_bot AND r.requested_by = @requested_by AND t.channel_id = @channel_id AND r.status = 'done' AND NOT r.reused
    AND lower(r.goal) = lower(@goal::text) AND lower(r.context) = lower(@context::text) AND lower(r.wants) = lower(@wants::text)
    AND r.finished_at > now() - interval '10 minutes'
ORDER BY r.finished_at DESC LIMIT 1;

-- name: ListRequestsForMessages :many
SELECT * FROM bot_requests WHERE message_id = ANY(@message_ids::uuid[]);

-- name: CountRequestsFrom :one
SELECT count(*) FROM bot_requests WHERE from_reply = $1;

-- name: ListInterruptedRequests :many
SELECT * FROM bot_requests WHERE status = 'working';

-- name: GetLimits :one
SELECT * FROM limits WHERE workspace_id = $1;

-- name: SetLimits :exec
INSERT INTO limits (workspace_id, task_requests, task_tokens, team_monthly, bot_monthly) VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (workspace_id) DO UPDATE SET task_requests = excluded.task_requests, task_tokens = excluded.task_tokens,
    team_monthly = excluded.team_monthly, bot_monthly = excluded.bot_monthly;

-- name: AddUsage :exec
INSERT INTO usage (bot_id, month, workspace_id, tokens) VALUES ($1, date_trunc('month', now() AT TIME ZONE 'UTC')::date, $2, $3)
ON CONFLICT (bot_id, month) DO UPDATE SET tokens = usage.tokens + excluded.tokens;

-- name: ListUsage :many
SELECT bot_id, tokens FROM usage WHERE workspace_id = $1 AND month = date_trunc('month', now() AT TIME ZONE 'UTC')::date;

-- name: CreateNote :one
INSERT INTO notes (workspace_id, level, channel_id, bot_id, user_id, text, written_by, source_id)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING *;

-- name: ListNotes :many
-- What one person may see: shared notes, those of channels they are in, and
-- their own private ones.
SELECT * FROM notes n WHERE n.workspace_id = @workspace_id AND (n.level IN ('team', 'bot') OR (n.level = 'private' AND n.user_id = @user_id)
    OR (n.level = 'channel' AND EXISTS (SELECT 1 FROM channel_viewers v WHERE v.channel_id = n.channel_id AND v.user_id = @user_id))) ORDER BY created_at DESC LIMIT 500;

-- name: ListNotesForTurn :many
-- Private notes come along only in that person's private chats. A guest gets
-- only what was noted for the channel they are in.
SELECT * FROM notes WHERE workspace_id = @workspace_id AND ((level = 'channel' AND channel_id = @channel_id)
    OR (NOT @for_guest::boolean AND (level = 'team' OR (level = 'bot' AND bot_id = @bot_id))) OR (level = 'private' AND user_id = @user_id AND @in_private::boolean))
ORDER BY updated_at DESC, id LIMIT @max_notes;

-- name: GetNote :one
SELECT * FROM notes WHERE id = $1 AND workspace_id = $2;

-- name: UpdateNote :exec
UPDATE notes SET text = $2, level = $3, updated_at = now(),
    channel_id = CASE WHEN $3 = 'channel' THEN channel_id END, bot_id = CASE WHEN $3 = 'bot' THEN bot_id END WHERE id = $1;

-- name: DeleteNote :exec
DELETE FROM notes WHERE id = $1;

-- name: ListNotesForMessages :many
SELECT * FROM notes WHERE source_id = ANY(@message_ids::uuid[]) ORDER BY created_at;

-- name: CountNotesFrom :one
SELECT count(*) FROM notes WHERE source_id = $1;

-- name: UsedCategories :many
-- The kinds of tools used anywhere in a task.
SELECT DISTINCT c.category FROM tool_calls c JOIN task_replies r ON r.reply_id = c.reply_id WHERE r.task_id = $1;
