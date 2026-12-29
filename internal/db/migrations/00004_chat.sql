-- +goose Up
-- Finds parts of words, in any language, without reading every message.
CREATE EXTENSION IF NOT EXISTS pg_trgm;

-- A reply points at the message its thread started from. Threads are one deep.
ALTER TABLE messages ADD COLUMN thread_id uuid REFERENCES messages ON DELETE CASCADE;
CREATE INDEX messages_thread ON messages (thread_id, seq) WHERE thread_id IS NOT NULL;
CREATE INDEX messages_words ON messages USING gin (body gin_trgm_ops);

-- A file is uploaded first and belongs to nobody's message until it is sent.
CREATE TABLE files (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL REFERENCES workspaces ON DELETE CASCADE,
    channel_id   uuid NOT NULL REFERENCES channels ON DELETE CASCADE,
    user_id      uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    message_id   uuid REFERENCES messages ON DELETE CASCADE,
    n            int NOT NULL DEFAULT 0, -- its place in the message
    name         text NOT NULL,
    kind         text NOT NULL, -- an image type browsers may show, or empty
    size         bigint NOT NULL,
    deleted      boolean NOT NULL DEFAULT false,
    created_at   timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX files_message ON files (message_id);
CREATE INDEX files_workspace ON files (workspace_id, created_at);
CREATE TABLE file_data (
    file_id uuid PRIMARY KEY REFERENCES files ON DELETE CASCADE,
    data    bytea NOT NULL
);
ALTER TABLE file_data ALTER COLUMN data SET STORAGE EXTERNAL; -- most are compressed already

-- Something in the chat that one person should look at.
CREATE TABLE notices (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL REFERENCES workspaces ON DELETE CASCADE,
    user_id      uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    channel_id   uuid NOT NULL REFERENCES channels ON DELETE CASCADE,
    message_id   uuid NOT NULL REFERENCES messages ON DELETE CASCADE,
    kind         text NOT NULL CHECK (kind IN ('mention', 'reply', 'answer', 'approval', 'job')),
    read         boolean NOT NULL DEFAULT false,
    created_at   timestamptz NOT NULL DEFAULT now(),
    UNIQUE (user_id, message_id)
);
CREATE INDEX notices_user ON notices (user_id, workspace_id, created_at DESC);

-- +goose Down
DROP TABLE notices, file_data, files;
ALTER TABLE messages DROP COLUMN thread_id;
DROP INDEX messages_words;
