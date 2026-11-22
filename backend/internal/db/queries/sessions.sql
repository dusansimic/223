-- name: CreateSession :one
INSERT INTO sessions (token_hash, user_id, created_at, last_seen_at, expires_at, user_agent, ip)
VALUES (@token_hash, @user_id, @created_at, @created_at, @expires_at, sqlc.narg('user_agent'), sqlc.narg('ip'))
RETURNING *;

-- name: GetSessionWithUser :one
SELECT s.token_hash, s.user_id, s.created_at, s.last_seen_at, s.expires_at,
       u.username, u.is_admin, u.timezone
FROM sessions s
JOIN users u ON u.id = s.user_id
WHERE s.token_hash = @token_hash AND s.expires_at > @now AND NOT u.disabled;

-- name: TouchSession :execrows
UPDATE sessions SET expires_at = @expires_at, last_seen_at = @last_seen_at
WHERE token_hash = @token_hash;

-- name: DeleteSession :execrows
DELETE FROM sessions WHERE token_hash = @token_hash;

-- name: DeleteSessionsForUser :execrows
DELETE FROM sessions WHERE user_id = @user_id;

-- name: DeleteSessionForUser :execrows
DELETE FROM sessions WHERE token_hash = @token_hash AND user_id = @user_id;

-- name: ListSessionsForUser :many
SELECT * FROM sessions
WHERE user_id = @user_id AND expires_at > now()
ORDER BY last_seen_at DESC;

-- name: ListAllSessions :many
SELECT s.*, u.username
FROM sessions s
JOIN users u ON u.id = s.user_id
WHERE s.expires_at > now() AND (sqlc.narg('user_id')::bigint IS NULL OR s.user_id = sqlc.narg('user_id'))
ORDER BY s.last_seen_at DESC;

-- name: DeleteExpiredSessions :execrows
DELETE FROM sessions WHERE expires_at <= now();

-- name: CountActiveSessions :one
SELECT count(*) FROM sessions WHERE expires_at > now();

-- name: DeleteSessionByPrefixForUser :execrows
DELETE FROM sessions
WHERE substring(token_hash from 1 for 16) = @prefix::bytea AND user_id = @user_id;

-- name: DeleteSessionByPrefix :execrows
DELETE FROM sessions WHERE substring(token_hash from 1 for 16) = @prefix::bytea;

-- name: DeleteOtherSessionsForUser :execrows
DELETE FROM sessions WHERE user_id = @user_id AND token_hash <> @keep_token_hash;
