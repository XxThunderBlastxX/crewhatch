-- name: CreateChannel :one
INSERT INTO channels (workspace_id, kind, name, topic, created_by) VALUES ($1, 'channel', $2, $3, $4) RETURNING *;

-- name: EnsureDM :one
INSERT INTO channels (workspace_id, kind, name, dm_key, created_by) VALUES ($1, 'dm', '', @dm_key::text, $2)
ON CONFLICT (workspace_id, dm_key) WHERE kind = 'dm' DO UPDATE SET dm_key = excluded.dm_key RETURNING *;

-- name: AddChannelUser :exec
INSERT INTO channel_users (channel_id, user_id) VALUES ($1, $2) ON CONFLICT DO NOTHING;

-- name: AddChannelBot :exec
INSERT INTO channel_bots (channel_id, bot_id) VALUES ($1, $2) ON CONFLICT DO NOTHING;

-- name: GetVisibleChannel :one
-- The one place that decides whether a person may see a channel.
SELECT c.* FROM channels c
JOIN members m ON m.workspace_id = c.workspace_id AND m.user_id = @user_id
WHERE c.id = @channel_id AND (c.kind = 'channel' OR EXISTS (
    SELECT 1 FROM channel_users cu WHERE cu.channel_id = c.id AND cu.user_id = @user_id));

-- name: ListVisibleChannels :many
SELECT c.*,
    coalesce((SELECT r.last_seq FROM channel_reads r WHERE r.channel_id = c.id AND r.user_id = @user_id), 0)::bigint AS read_seq,
    coalesce((SELECT max(msg.seq) FROM messages msg WHERE msg.channel_id = c.id), 0)::bigint AS top_seq,
    coalesce((SELECT array_agg(cu.user_id) FROM channel_users cu WHERE cu.channel_id = c.id), '{}')::uuid[] AS user_ids,
    coalesce((SELECT array_agg(cb.bot_id) FROM channel_bots cb WHERE cb.channel_id = c.id), '{}')::uuid[] AS bot_ids
FROM channels c
WHERE c.workspace_id = @workspace_id AND (c.kind = 'channel' OR EXISTS (
    SELECT 1 FROM channel_users cu WHERE cu.channel_id = c.id AND cu.user_id = @user_id))
ORDER BY c.kind, c.created_at;

-- name: ListChannelUsers :many
SELECT user_id FROM channel_users WHERE channel_id = $1;

-- name: ListChannelBots :many
SELECT b.* FROM bots b JOIN channel_bots cb ON cb.bot_id = b.id WHERE cb.channel_id = $1;

-- name: GetChannel :one
SELECT * FROM channels WHERE id = $1;

-- name: BumpChannel :one
-- Takes a row lock, so message numbers in one channel can't race.
UPDATE channels SET last_rev = last_rev + 1 WHERE id = $1 RETURNING last_rev;

-- name: InsertMessage :one
INSERT INTO messages (channel_id, seq, rev, user_id, bot_id, body, status, client_id)
VALUES (@channel_id, (SELECT coalesce(max(m.seq), 0) + 1 FROM messages m WHERE m.channel_id = @channel_id),
    @rev, @user_id, @bot_id, @body, @status, @client_id)
RETURNING *;

-- name: GetMessageByClientID :one
SELECT * FROM messages WHERE channel_id = $1 AND user_id = $2 AND client_id = $3;

-- name: GetMessage :one
SELECT * FROM messages WHERE id = $1;

-- name: UpdateMessage :one
UPDATE messages SET body = $2, status = $3, rev = $4 WHERE id = $1 RETURNING *;

-- name: ListMessages :many
SELECT * FROM messages WHERE channel_id = @channel_id AND seq < @before_seq ORDER BY seq DESC LIMIT @max_rows;

-- name: ListMessagesSince :many
SELECT * FROM messages WHERE channel_id = @channel_id AND rev > @since_rev ORDER BY rev LIMIT @max_rows;

-- name: MarkRead :exec
INSERT INTO channel_reads (channel_id, user_id, last_seq) VALUES ($1, $2, $3)
ON CONFLICT (channel_id, user_id) DO UPDATE SET last_seq = greatest(channel_reads.last_seq, excluded.last_seq);
