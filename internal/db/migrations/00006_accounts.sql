-- +goose Up
-- Google's own number for the person. Their email can change or pass to someone
-- else, so it never decides who is signing in.
ALTER TABLE users ADD COLUMN google_id text UNIQUE;
ALTER TABLE users ALTER COLUMN password_hash SET DEFAULT ''; -- empty for people who only use Google

-- Links for choosing a new password. Like sessions, only a hash is stored.
CREATE TABLE resets (
    token_hash bytea PRIMARY KEY,
    user_id    uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    expires_at timestamptz NOT NULL
);
CREATE INDEX resets_user ON resets (user_id);

-- +goose Down
DROP TABLE resets;
ALTER TABLE users ALTER COLUMN password_hash DROP DEFAULT;
ALTER TABLE users DROP COLUMN google_id;
