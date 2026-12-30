-- name: CountUsers :one
SELECT count(*) FROM users;

-- name: CreateUser :one
INSERT INTO users (email, name, password_hash) VALUES ($1, $2, $3) RETURNING *;

-- name: GetUserByEmail :one
SELECT * FROM users WHERE lower(email) = lower(@email::text);

-- name: CreateSession :exec
INSERT INTO sessions (token_hash, user_id, expires_at) VALUES ($1, $2, $3);

-- name: GetSessionUser :one
SELECT u.* FROM sessions s JOIN users u ON u.id = s.user_id
WHERE s.token_hash = $1 AND s.expires_at > now();

-- name: DeleteSession :exec
DELETE FROM sessions WHERE token_hash = $1;

-- name: DeleteExpired :exec
WITH a AS (DELETE FROM sessions WHERE sessions.expires_at < now()),
     b AS (DELETE FROM runner_pairings WHERE runner_pairings.expires_at < now()),
     c AS (DELETE FROM resets WHERE resets.expires_at < now())
DELETE FROM invites WHERE invites.expires_at < now() - interval '30 days';

-- name: CreateReset :exec
INSERT INTO resets (token_hash, user_id, expires_at) VALUES ($1, $2, $3);

-- name: UseReset :one
DELETE FROM resets WHERE token_hash = $1 AND expires_at > now() RETURNING user_id;

-- name: SetPassword :one
UPDATE users SET password_hash = $2 WHERE id = $1 RETURNING *;

-- name: SignOutEverywhere :exec
-- Also ends what could let someone back in: other reset links and codes for
-- pairing a computer.
WITH a AS (DELETE FROM sessions WHERE sessions.user_id = $1),
     b AS (DELETE FROM resets WHERE resets.user_id = $1)
DELETE FROM runner_pairings WHERE runner_pairings.user_id = $1;

-- name: GetUserByGoogle :one
SELECT * FROM users WHERE google_id = @google_id::text;

-- name: CreateGoogleUser :one
INSERT INTO users (email, name, google_id) VALUES (@email, @name, @google_id::text) RETURNING *;

-- name: ConnectGoogle :execrows
UPDATE users SET google_id = @google_id::text WHERE id = @id AND google_id IS NULL;
