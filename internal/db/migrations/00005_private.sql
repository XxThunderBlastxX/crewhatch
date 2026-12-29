-- +goose Up
ALTER TABLE channels ADD COLUMN private boolean NOT NULL DEFAULT false;

-- Only public names are unique. "That name is taken" would tell people that a
-- private channel exists.
DROP INDEX channels_name;
CREATE UNIQUE INDEX channels_name ON channels (workspace_id, name) WHERE kind = 'channel' AND NOT private;

ALTER TABLE members DROP CONSTRAINT members_role_check;
ALTER TABLE members ADD CONSTRAINT members_role_check CHECK (role IN ('owner', 'admin', 'member', 'guest'));
ALTER TABLE invites DROP CONSTRAINT invites_role_check;
ALTER TABLE invites ADD CONSTRAINT invites_role_check CHECK (role IN ('admin', 'member', 'guest'));
ALTER TABLE invites ADD COLUMN channel_ids uuid[] NOT NULL DEFAULT '{}'; -- where a guest gets in

-- The one place that decides who may see a channel. channel_users lists who is
-- in a direct message or a private channel, and which guests are in a public one.
CREATE VIEW channel_viewers AS
SELECT c.id AS channel_id, c.workspace_id, m.user_id, m.role FROM channels c
JOIN members m ON m.workspace_id = c.workspace_id
WHERE (c.kind = 'channel' AND NOT c.private AND m.role <> 'guest')
    OR ((c.kind = 'channel' OR m.role <> 'guest')
        AND EXISTS (SELECT 1 FROM channel_users cu WHERE cu.channel_id = c.id AND cu.user_id = m.user_id));

-- +goose Down
DROP VIEW channel_viewers;
DELETE FROM members WHERE role = 'guest';
DELETE FROM invites WHERE role = 'guest';
DELETE FROM channels WHERE private;
ALTER TABLE invites DROP COLUMN channel_ids;
ALTER TABLE invites DROP CONSTRAINT invites_role_check;
ALTER TABLE invites ADD CONSTRAINT invites_role_check CHECK (role IN ('admin', 'member'));
ALTER TABLE members DROP CONSTRAINT members_role_check;
ALTER TABLE members ADD CONSTRAINT members_role_check CHECK (role IN ('owner', 'admin', 'member'));
DROP INDEX channels_name;
CREATE UNIQUE INDEX channels_name ON channels (workspace_id, name) WHERE kind = 'channel';
ALTER TABLE channels DROP COLUMN private;
