-- name: CreateWorkspace :one
INSERT INTO workspaces (name, created_by) VALUES ($1, $2) RETURNING *;

-- name: GetWorkspace :one
SELECT * FROM workspaces WHERE id = $1;

-- name: ListWorkspacesForUser :many
SELECT w.id, w.name, m.role FROM workspaces w JOIN members m ON m.workspace_id = w.id
WHERE m.user_id = $1 ORDER BY w.created_at;

-- name: AddMember :exec
INSERT INTO members (workspace_id, user_id, role) VALUES ($1, $2, $3)
ON CONFLICT (workspace_id, user_id) DO NOTHING;

-- name: GetMember :one
SELECT * FROM members WHERE workspace_id = $1 AND user_id = $2;

-- name: ListMembers :many
SELECT u.id, u.name, m.role FROM members m JOIN users u ON u.id = m.user_id
WHERE m.workspace_id = $1 ORDER BY m.joined_at, u.name;

-- name: ListMembersForGuest :many
-- The people a guest shares a channel with.
SELECT u.id, u.name, m.role FROM members m JOIN users u ON u.id = m.user_id
WHERE m.workspace_id = @workspace_id AND (m.user_id = @guest_id OR EXISTS (
    SELECT 1 FROM channel_viewers g JOIN channel_viewers v ON v.channel_id = g.channel_id
    WHERE g.workspace_id = @workspace_id AND g.user_id = @guest_id AND v.user_id = m.user_id))
ORDER BY m.joined_at, u.name;

-- name: PromoteGuest :exec
UPDATE members SET role = $3 WHERE workspace_id = $1 AND user_id = $2 AND role = 'guest';

-- name: LeaveChannels :exec
-- Coming back to the team later doesn't open the old private channels.
DELETE FROM channel_users cu USING channels c
WHERE c.id = cu.channel_id AND c.kind = 'channel' AND c.workspace_id = $1 AND cu.user_id = $2;

-- name: CloseHostless :exec
-- Guests don't stay behind in a private channel that nobody on the team can open.
DELETE FROM channel_users cu USING channels c
WHERE c.id = cu.channel_id AND c.private AND c.workspace_id = $1
    AND NOT EXISTS (SELECT 1 FROM channel_viewers v WHERE v.channel_id = c.id AND v.role <> 'guest');

-- name: RemoveMember :execrows
DELETE FROM members WHERE workspace_id = $1 AND user_id = $2 AND role <> 'owner';

-- name: CreateInvite :one
INSERT INTO invites (workspace_id, token_hash, role, created_by, max_uses, expires_at, channel_ids)
VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING *;

-- name: GetInvite :one
SELECT i.*, w.name AS workspace_name, u.name AS inviter_name
FROM invites i JOIN workspaces w ON w.id = i.workspace_id JOIN users u ON u.id = i.created_by
WHERE i.token_hash = $1 AND i.expires_at > now() AND i.uses < i.max_uses;

-- name: UseInvite :one
UPDATE invites SET uses = uses + 1
WHERE token_hash = $1 AND expires_at > now() AND uses < max_uses RETURNING *;

-- name: CreateBot :one
INSERT INTO bots (workspace_id, role_id, name, handle) VALUES ($1, $2, $3, $4) RETURNING *;

-- name: ListBots :many
SELECT * FROM bots WHERE workspace_id = $1 ORDER BY created_at, name;

-- name: GetBot :one
SELECT * FROM bots WHERE id = $1;

-- name: ListBotTools :many
SELECT t.* FROM bot_tools t JOIN bots b ON b.id = t.bot_id WHERE b.workspace_id = $1;

-- name: SetBotTool :exec
-- A different tool starts with fresh rules, because the old ones named other actions.
INSERT INTO bot_tools (bot_id, category, option_id, connection_id, rules) VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (bot_id, category) DO UPDATE SET option_id = excluded.option_id, connection_id = excluded.connection_id,
    rules = excluded.rules, shared = false, updated_at = now();
