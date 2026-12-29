-- name: CreateChannel :one
INSERT INTO channels (workspace_id, kind, name, topic, created_by, private) VALUES ($1, 'channel', $2, $3, $4, $5) RETURNING *;

-- name: EnsureDM :one
INSERT INTO channels (workspace_id, kind, name, dm_key, created_by) VALUES ($1, 'dm', '', @dm_key::text, $2)
ON CONFLICT (workspace_id, dm_key) WHERE kind = 'dm' DO UPDATE SET dm_key = excluded.dm_key RETURNING *;

-- name: AddChannelUser :exec
INSERT INTO channel_users (channel_id, user_id) VALUES ($1, $2) ON CONFLICT DO NOTHING;

-- name: AddChannelBot :exec
INSERT INTO channel_bots (channel_id, bot_id) VALUES ($1, $2) ON CONFLICT DO NOTHING;

-- name: GetVisibleChannel :one
SELECT c.* FROM channels c JOIN channel_viewers v ON v.channel_id = c.id
WHERE c.id = @channel_id AND v.user_id = @user_id;

-- name: ListVisibleChannels :many
SELECT c.*,
    coalesce((SELECT r.last_seq FROM channel_reads r WHERE r.channel_id = c.id AND r.user_id = @user_id), 0)::bigint AS read_seq,
    coalesce((SELECT max(msg.seq) FROM messages msg WHERE msg.channel_id = c.id AND msg.thread_id IS NULL), 0)::bigint AS top_seq,
    coalesce((SELECT array_agg(cu.user_id) FROM channel_users cu WHERE cu.channel_id = c.id), '{}')::uuid[] AS user_ids,
    coalesce((SELECT array_agg(cb.bot_id) FROM channel_bots cb WHERE cb.channel_id = c.id), '{}')::uuid[] AS bot_ids
FROM channels c JOIN channel_viewers v ON v.channel_id = c.id
WHERE c.workspace_id = @workspace_id AND v.user_id = @user_id
ORDER BY c.kind, c.created_at;

-- name: ListChannelViewers :many
SELECT user_id FROM channel_viewers WHERE channel_id = $1;

-- name: CountHosts :one
-- The people in a channel who aren't guests.
SELECT count(*) FROM channel_viewers WHERE channel_id = $1 AND role <> 'guest';

-- name: HasGuests :one
SELECT EXISTS (SELECT 1 FROM channel_viewers WHERE channel_id = $1 AND role = 'guest');

-- name: LockChannel :one
SELECT * FROM channels WHERE id = $1 FOR UPDATE;

-- name: RemoveChannelUser :execrows
DELETE FROM channel_users WHERE channel_id = $1 AND user_id = $2;

-- name: AddInvitedGuest :execrows
-- Only where the person who invited them can still go.
INSERT INTO channel_users (channel_id, user_id)
SELECT v.channel_id, @guest_id FROM channel_viewers v JOIN invites i ON i.created_by = v.user_id AND i.workspace_id = v.workspace_id
WHERE i.id = @invite_id AND v.channel_id = ANY(i.channel_ids)
ON CONFLICT (channel_id, user_id) DO UPDATE SET user_id = excluded.user_id;

-- name: ListChannelBots :many
SELECT b.* FROM bots b JOIN channel_bots cb ON cb.bot_id = b.id WHERE cb.channel_id = $1;

-- name: GetChannel :one
SELECT * FROM channels WHERE id = $1;

-- name: BumpChannel :one
-- Takes a row lock, so message numbers in one channel can't race.
UPDATE channels SET last_rev = last_rev + 1 WHERE id = $1 RETURNING last_rev;

-- name: InsertMessage :one
INSERT INTO messages (channel_id, seq, rev, user_id, bot_id, body, status, client_id, thread_id)
VALUES (@channel_id, (SELECT coalesce(max(m.seq), 0) + 1 FROM messages m WHERE m.channel_id = @channel_id),
    @rev, @user_id, @bot_id, @body, @status, @client_id, @thread_id)
RETURNING *;

-- name: GetMessageByClientID :one
SELECT * FROM messages WHERE channel_id = $1 AND user_id = $2 AND client_id = $3;

-- name: GetMessage :one
SELECT * FROM messages WHERE id = $1;

-- name: UpdateMessage :one
UPDATE messages SET body = $2, status = $3, rev = $4 WHERE id = $1 RETURNING *;

-- name: ListMessages :many
-- The channel itself, without what was said in threads.
SELECT * FROM messages WHERE channel_id = @channel_id AND thread_id IS NULL AND seq < @before_seq ORDER BY seq DESC LIMIT @max_rows;

-- name: ListMessagesSince :many
SELECT * FROM messages WHERE channel_id = @channel_id AND rev > @since_rev ORDER BY rev LIMIT @max_rows;

-- name: MarkRead :exec
INSERT INTO channel_reads (channel_id, user_id, last_seq) VALUES ($1, $2, $3)
ON CONFLICT (channel_id, user_id) DO UPDATE SET last_seq = greatest(channel_reads.last_seq, excluded.last_seq);


-- name: ListThread :many
SELECT * FROM messages WHERE thread_id = @thread_id AND seq < @before_seq ORDER BY seq DESC LIMIT @max_rows;

-- name: ListThreadsForMessages :many
SELECT thread_id::uuid AS thread_id, count(*) AS replies, max(created_at)::timestamptz AS last_at,
    coalesce(array_agg(DISTINCT user_id) FILTER (WHERE user_id IS NOT NULL), '{}')::uuid[] AS user_ids,
    coalesce(array_agg(DISTINCT bot_id) FILTER (WHERE bot_id IS NOT NULL), '{}')::uuid[] AS bot_ids
FROM messages WHERE thread_id = ANY(@message_ids::uuid[]) GROUP BY thread_id;

-- name: ListThreadPeople :many
SELECT DISTINCT user_id::uuid AS user_id FROM messages WHERE (id = @thread_id OR thread_id = @thread_id) AND user_id IS NOT NULL;

-- name: CreateFile :one
INSERT INTO files (workspace_id, channel_id, user_id, name, kind, size) VALUES ($1, $2, $3, $4, $5, $6) RETURNING *;

-- name: CreateFileData :exec
INSERT INTO file_data (file_id, data) VALUES ($1, $2);

-- name: SumFiles :one
SELECT coalesce(sum(size), 0)::bigint FROM files WHERE workspace_id = $1 AND NOT deleted;

-- name: AttachFile :execrows
UPDATE files SET message_id = $2, n = $3 WHERE id = $1 AND user_id = $4 AND channel_id = $5 AND message_id IS NULL AND NOT deleted;

-- name: GetFile :one
SELECT * FROM files WHERE id = $1;

-- name: GetFileData :one
SELECT data FROM file_data WHERE file_id = $1;

-- name: ListFilesForMessages :many
SELECT * FROM files WHERE message_id = ANY(@message_ids::uuid[]) ORDER BY n;

-- name: MarkFileDeleted :exec
UPDATE files SET deleted = true WHERE id = $1;

-- name: DeleteFileData :exec
DELETE FROM file_data WHERE file_id = $1;

-- name: DeleteUnsentFiles :exec
DELETE FROM files WHERE message_id IS NULL AND created_at < now() - interval '1 day';

-- name: SearchMessages :many
-- longest is one of the words, on its own so the index can be used.
SELECT msg.* FROM messages msg JOIN channel_viewers v ON v.channel_id = msg.channel_id
WHERE v.workspace_id = @workspace_id AND v.user_id = @user_id
    AND (sqlc.narg('only_channel')::uuid IS NULL OR msg.channel_id = sqlc.narg('only_channel'))
    AND msg.status <> 'working' AND msg.body ILIKE @longest::text AND msg.body ILIKE ALL(@words::text[])
    AND msg.created_at < @before
ORDER BY msg.created_at DESC LIMIT @max_rows;

-- name: SearchFiles :many
SELECT f.*, msg.thread_id, msg.created_at AS sent_at FROM files f JOIN channel_viewers v ON v.channel_id = f.channel_id
JOIN messages msg ON msg.id = f.message_id
WHERE v.workspace_id = @workspace_id AND v.user_id = @user_id
    AND (sqlc.narg('only_channel')::uuid IS NULL OR f.channel_id = sqlc.narg('only_channel'))
    AND NOT f.deleted AND f.name ILIKE ALL(@words::text[])
ORDER BY f.created_at DESC LIMIT 20;

-- name: CreateNotice :one
-- A second reason to look at the same message doesn't count twice.
INSERT INTO notices (workspace_id, user_id, channel_id, message_id, kind) VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (user_id, message_id) DO NOTHING RETURNING *;

-- name: ListNotices :many
SELECT n.*, msg.thread_id, msg.user_id AS from_user, msg.bot_id AS from_bot, msg.body FROM notices n
JOIN messages msg ON msg.id = n.message_id
JOIN channel_viewers v ON v.channel_id = n.channel_id AND v.user_id = n.user_id -- they may have left since
WHERE n.workspace_id = $1 AND n.user_id = $2 ORDER BY n.created_at DESC LIMIT 60;

-- name: CountUnreadNotices :one
SELECT count(*) FROM notices n JOIN channel_viewers v ON v.channel_id = n.channel_id AND v.user_id = n.user_id
WHERE n.workspace_id = $1 AND n.user_id = $2 AND NOT n.read;

-- name: ReadNotices :execrows
-- Seeing a channel, or one of its threads, clears what pointed there.
UPDATE notices n SET read = true FROM messages m
WHERE m.id = n.message_id AND n.user_id = @user_id AND n.channel_id = @channel_id AND NOT n.read AND m.seq <= @seq
    AND m.thread_id IS NOT DISTINCT FROM sqlc.narg('thread_id')::uuid;

-- name: ReadAllNotices :exec
UPDATE notices SET read = true WHERE workspace_id = $1 AND user_id = $2 AND NOT read;
