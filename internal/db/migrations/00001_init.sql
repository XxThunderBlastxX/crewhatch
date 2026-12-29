-- +goose Up
CREATE TABLE users (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    email         text NOT NULL,
    name          text NOT NULL,
    password_hash text NOT NULL,
    created_at    timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX users_email_key ON users (lower(email));

-- Only a hash of each session token is stored, so a leaked backup can't sign anyone in.
CREATE TABLE sessions (
    token_hash bytea PRIMARY KEY,
    user_id    uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    expires_at timestamptz NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX sessions_user ON sessions (user_id);

CREATE TABLE workspaces (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name       text NOT NULL,
    created_by uuid NOT NULL REFERENCES users,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE members (
    workspace_id uuid NOT NULL REFERENCES workspaces ON DELETE CASCADE,
    user_id      uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    role         text NOT NULL CHECK (role IN ('owner', 'admin', 'member')),
    joined_at    timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_id, user_id)
);
CREATE INDEX members_user ON members (user_id);

CREATE TABLE invites (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL REFERENCES workspaces ON DELETE CASCADE,
    token_hash   bytea NOT NULL UNIQUE,
    role         text NOT NULL CHECK (role IN ('admin', 'member')),
    created_by   uuid NOT NULL REFERENCES users,
    max_uses     int NOT NULL,
    uses         int NOT NULL DEFAULT 0,
    expires_at   timestamptz NOT NULL,
    created_at   timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE bots (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL REFERENCES workspaces ON DELETE CASCADE,
    role_id      text NOT NULL,
    name         text NOT NULL,
    handle       text NOT NULL,
    created_at   timestamptz NOT NULL DEFAULT clock_timestamp(), -- keeps the order they were added in
    UNIQUE (workspace_id, role_id),
    UNIQUE (workspace_id, handle)
);

-- The tool a team picked for each category a role needs.
CREATE TABLE bot_tools (
    bot_id     uuid NOT NULL REFERENCES bots ON DELETE CASCADE,
    category   text NOT NULL,
    option_id  text NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (bot_id, category)
);

-- last_rev numbers every change in a channel, so a client that was away can ask
-- for "everything after 41" and miss nothing.
CREATE TABLE channels (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL REFERENCES workspaces ON DELETE CASCADE,
    kind         text NOT NULL CHECK (kind IN ('channel', 'dm')),
    name         text NOT NULL,
    topic        text NOT NULL DEFAULT '',
    dm_key       text,
    last_rev     bigint NOT NULL DEFAULT 0,
    created_by   uuid REFERENCES users ON DELETE SET NULL,
    created_at   timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX channels_name ON channels (workspace_id, name) WHERE kind = 'channel';
CREATE UNIQUE INDEX channels_dm ON channels (workspace_id, dm_key) WHERE kind = 'dm';

-- Who may see a DM. Ordinary channels are open to the whole workspace.
CREATE TABLE channel_users (
    channel_id uuid NOT NULL REFERENCES channels ON DELETE CASCADE,
    user_id    uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    PRIMARY KEY (channel_id, user_id)
);
CREATE TABLE channel_bots (
    channel_id uuid NOT NULL REFERENCES channels ON DELETE CASCADE,
    bot_id     uuid NOT NULL REFERENCES bots ON DELETE CASCADE,
    PRIMARY KEY (channel_id, bot_id)
);

CREATE TABLE messages (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    channel_id uuid NOT NULL REFERENCES channels ON DELETE CASCADE,
    seq        bigint NOT NULL,
    rev        bigint NOT NULL,
    user_id    uuid REFERENCES users ON DELETE SET NULL,
    bot_id     uuid REFERENCES bots ON DELETE SET NULL,
    body       text NOT NULL,
    status     text NOT NULL DEFAULT 'done' CHECK (status IN ('working', 'done', 'error')),
    client_id  text,
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (channel_id, seq)
);
CREATE INDEX messages_rev ON messages (channel_id, rev);
CREATE UNIQUE INDEX messages_client ON messages (channel_id, user_id, client_id) WHERE client_id IS NOT NULL;

CREATE TABLE channel_reads (
    channel_id uuid NOT NULL REFERENCES channels ON DELETE CASCADE,
    user_id    uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    last_seq   bigint NOT NULL,
    PRIMARY KEY (channel_id, user_id)
);

-- A computer one member connected. Jobs only ever run on the requester's own.
CREATE TABLE runners (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL REFERENCES workspaces ON DELETE CASCADE,
    user_id      uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    name         text NOT NULL,
    token_hash   bytea NOT NULL UNIQUE,
    agents       jsonb NOT NULL DEFAULT '[]',
    repos        jsonb NOT NULL DEFAULT '[]',
    last_seen_at timestamptz,
    created_at   timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE runner_pairings (
    code_hash    bytea PRIMARY KEY,
    workspace_id uuid NOT NULL REFERENCES workspaces ON DELETE CASCADE,
    user_id      uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    expires_at   timestamptz NOT NULL
);

CREATE TABLE jobs (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL REFERENCES workspaces ON DELETE CASCADE,
    channel_id   uuid NOT NULL REFERENCES channels ON DELETE CASCADE,
    message_id   uuid NOT NULL UNIQUE REFERENCES messages ON DELETE CASCADE,
    requested_by uuid NOT NULL REFERENCES users,
    runner_id    uuid REFERENCES runners ON DELETE SET NULL,
    agent        text NOT NULL,
    repo         text NOT NULL,
    task         text NOT NULL,
    status       text NOT NULL DEFAULT 'queued' CHECK (status IN ('proposed', 'queued', 'running', 'done', 'failed', 'stopped')),
    branch       text NOT NULL DEFAULT '',
    summary      text NOT NULL DEFAULT '',
    diffstat     text NOT NULL DEFAULT '',
    created_at   timestamptz NOT NULL DEFAULT now(),
    started_at   timestamptz,
    finished_at  timestamptz
);
CREATE INDEX jobs_runner ON jobs (runner_id, status);
CREATE TABLE job_events (
    job_id     uuid NOT NULL REFERENCES jobs ON DELETE CASCADE,
    n          int NOT NULL,
    kind       text NOT NULL,
    text       text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (job_id, n)
);

-- +goose Down
DROP TABLE job_events, jobs, runner_pairings, runners, channel_reads, messages, channel_bots,
    channel_users, channels, bot_tools, bots, invites, members, workspaces, sessions, users;
