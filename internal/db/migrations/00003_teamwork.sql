-- +goose Up
-- Everything that follows from one message of a person: the bots it woke, whom
-- they asked, and what that used. Limits and Stop work on the whole of it.
CREATE TABLE tasks (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL REFERENCES workspaces ON DELETE CASCADE,
    channel_id   uuid NOT NULL REFERENCES channels ON DELETE CASCADE,
    message_id   uuid NOT NULL UNIQUE REFERENCES messages ON DELETE CASCADE,
    requested_by uuid NOT NULL REFERENCES users,
    status       text NOT NULL DEFAULT 'running' CHECK (status IN ('running', 'done', 'stopped')),
    requests     int NOT NULL DEFAULT 0,
    tokens       bigint NOT NULL DEFAULT 0,
    stopped_by   uuid REFERENCES users ON DELETE SET NULL,
    deadline     timestamptz NOT NULL,
    created_at   timestamptz NOT NULL DEFAULT now()
);

-- Which task each message a bot wrote belongs to.
CREATE TABLE task_replies (
    reply_id uuid PRIMARY KEY REFERENCES messages ON DELETE CASCADE,
    task_id  uuid NOT NULL REFERENCES tasks ON DELETE CASCADE
);
CREATE INDEX task_replies_task ON task_replies (task_id);

-- One bot asking another. message_id is its card in the chat, and also stands
-- for the asked bot's turn.
CREATE TABLE bot_requests (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    task_id      uuid NOT NULL REFERENCES tasks ON DELETE CASCADE,
    message_id   uuid NOT NULL UNIQUE REFERENCES messages ON DELETE CASCADE,
    from_reply   uuid NOT NULL REFERENCES messages ON DELETE CASCADE,
    from_bot     uuid NOT NULL REFERENCES bots ON DELETE CASCADE,
    to_bot       uuid NOT NULL REFERENCES bots ON DELETE CASCADE,
    requested_by uuid NOT NULL REFERENCES users,
    goal         text NOT NULL,
    context      text NOT NULL,
    wants        text NOT NULL,
    question     text NOT NULL DEFAULT '', -- the one question the asked bot may put back
    reply        text NOT NULL DEFAULT '', -- and what the asking bot said to it
    answer       text NOT NULL DEFAULT '',
    reused       boolean NOT NULL DEFAULT false,
    status       text NOT NULL DEFAULT 'working' CHECK (status IN ('working', 'question', 'done', 'declined', 'failed', 'stopped')),
    created_at   timestamptz NOT NULL DEFAULT now(),
    finished_at  timestamptz
);
CREATE INDEX bot_requests_task ON bot_requests (task_id);
CREATE INDEX bot_requests_from ON bot_requests (from_reply);

-- 0 means no limit for the monthly ones.
CREATE TABLE limits (
    workspace_id   uuid PRIMARY KEY REFERENCES workspaces ON DELETE CASCADE,
    task_requests  int NOT NULL,
    task_tokens    bigint NOT NULL,
    team_monthly   bigint NOT NULL,
    bot_monthly    bigint NOT NULL
);

CREATE TABLE usage (
    bot_id       uuid NOT NULL REFERENCES bots ON DELETE CASCADE,
    month        date NOT NULL,
    workspace_id uuid NOT NULL REFERENCES workspaces ON DELETE CASCADE,
    tokens       bigint NOT NULL,
    PRIMARY KEY (bot_id, month)
);
CREATE INDEX usage_workspace ON usage (workspace_id, month);

-- What the team wants its bots to remember. private notes belong to user_id.
CREATE TABLE notes (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL REFERENCES workspaces ON DELETE CASCADE,
    level        text NOT NULL CHECK (level IN ('team', 'channel', 'bot', 'private')),
    channel_id   uuid REFERENCES channels ON DELETE CASCADE,
    bot_id       uuid REFERENCES bots ON DELETE CASCADE,
    user_id      uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    text         text NOT NULL,
    written_by   uuid REFERENCES bots ON DELETE SET NULL, -- empty when a person wrote it
    source_id    uuid REFERENCES messages ON DELETE SET NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now(),
    CHECK ((level = 'channel') = (channel_id IS NOT NULL) AND (level = 'bot') = (bot_id IS NOT NULL))
);
CREATE INDEX notes_workspace ON notes (workspace_id);
CREATE INDEX notes_source ON notes (source_id);

-- +goose Down
DROP TABLE notes, usage, limits, bot_requests, task_replies, tasks;
