-- +goose Up
-- The companies or servers whose models a team can use. Each team has its own.
CREATE TABLE providers (
    id           uuid PRIMARY KEY,
    workspace_id uuid NOT NULL REFERENCES workspaces ON DELETE CASCADE,
    kind         text NOT NULL,
    format       text NOT NULL CHECK (format IN ('anthropic', 'openai')),
    url          text NOT NULL,
    secret       bytea, -- the key, encrypted like the keys of tools
    created_by   uuid REFERENCES users ON DELETE SET NULL,
    updated_at   timestamptz NOT NULL DEFAULT now(),
    UNIQUE (workspace_id, kind)
);

-- The model the team's bots think with. Without a provider they give a fixed reply.
ALTER TABLE workspaces ADD COLUMN provider_id uuid REFERENCES providers ON UPDATE CASCADE ON DELETE SET NULL;
ALTER TABLE workspaces ADD COLUMN model text NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE workspaces DROP COLUMN model;
ALTER TABLE workspaces DROP COLUMN provider_id;
DROP TABLE providers;
