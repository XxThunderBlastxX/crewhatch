-- +goose Up
-- A tool server the team connected. The key is encrypted, see internal/tools/secret.go.
CREATE TABLE connections (
    id           uuid PRIMARY KEY,
    workspace_id uuid NOT NULL REFERENCES workspaces ON DELETE CASCADE,
    name         text NOT NULL,
    url          text NOT NULL,
    header       text NOT NULL DEFAULT '',
    secret       bytea,
    tools        jsonb NOT NULL DEFAULT '[]', -- as they were when an admin last checked
    problem      text NOT NULL DEFAULT '',
    created_by   uuid REFERENCES users ON DELETE SET NULL,
    checked_at   timestamptz NOT NULL DEFAULT now(),
    created_at   timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX connections_workspace ON connections (workspace_id);

-- rules maps a tool's name to allow, ask or off. shared lets everyone on the
-- team use a private category, and lets it be used in open channels.
ALTER TABLE bot_tools
    ADD COLUMN connection_id uuid REFERENCES connections ON DELETE SET NULL,
    ADD COLUMN rules jsonb NOT NULL DEFAULT '{}',
    ADD COLUMN shared boolean NOT NULL DEFAULT false;

-- The built-in Excel files, one for each category. previous holds the file from
-- before the last change, so one mistake can be undone.
CREATE TABLE workbooks (
    workspace_id uuid NOT NULL REFERENCES workspaces ON DELETE CASCADE,
    category     text NOT NULL,
    data         bytea NOT NULL,
    previous     bytea,
    version      int NOT NULL DEFAULT 1,
    updated_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_id, category)
);

-- Every use of a tool: the log, and the actions that wait for a yes.
CREATE TABLE tool_calls (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id  uuid NOT NULL REFERENCES workspaces ON DELETE CASCADE,
    channel_id    uuid NOT NULL REFERENCES channels ON DELETE CASCADE,
    reply_id      uuid NOT NULL REFERENCES messages ON DELETE CASCADE,
    message_id    uuid UNIQUE REFERENCES messages ON DELETE CASCADE, -- the card in the chat, for changes
    bot_id        uuid NOT NULL REFERENCES bots ON DELETE CASCADE,
    requested_by  uuid NOT NULL REFERENCES users,
    category      text NOT NULL,
    option_id     text NOT NULL,
    connection_id uuid,
    source        text NOT NULL, -- the tool's name for people, kept if the connection goes
    tool          text NOT NULL,
    title         text NOT NULL,
    input         jsonb NOT NULL,
    changes       boolean NOT NULL,
    status        text NOT NULL CHECK (status IN ('waiting', 'approved', 'running', 'done', 'failed', 'declined')),
    result        text NOT NULL DEFAULT '',
    decided_by    uuid REFERENCES users ON DELETE SET NULL,
    resumed       boolean NOT NULL DEFAULT false, -- the bot already carried on after this
    created_at    timestamptz NOT NULL DEFAULT now(),
    finished_at   timestamptz
);
CREATE INDEX tool_calls_workspace ON tool_calls (workspace_id, created_at DESC);
CREATE INDEX tool_calls_reply ON tool_calls (reply_id);

-- +goose Down
DROP TABLE tool_calls, workbooks;
ALTER TABLE bot_tools DROP COLUMN connection_id, DROP COLUMN rules, DROP COLUMN shared;
DROP TABLE connections;
