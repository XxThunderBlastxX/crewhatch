-- +goose Up
-- What the coding agent was told to think with. Empty is the agent's own default.
ALTER TABLE jobs ADD COLUMN model text NOT NULL DEFAULT '';
ALTER TABLE jobs ADD COLUMN effort text NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE jobs DROP COLUMN effort;
ALTER TABLE jobs DROP COLUMN model;
