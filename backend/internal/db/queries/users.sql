-- name: CreateUser :one
INSERT INTO users (username, password_hash, is_admin)
VALUES (@username, @password_hash, @is_admin)
RETURNING *;

-- name: GetUserByID :one
SELECT * FROM users WHERE id = @id;

-- name: GetUserByUsername :one
SELECT * FROM users WHERE username = @username;

-- name: ListUsers :many
SELECT * FROM users ORDER BY id;

-- name: SetUserDisabled :one
UPDATE users SET disabled = @disabled WHERE id = @id RETURNING *;

-- name: UpdatePassword :execrows
UPDATE users SET password_hash = @password_hash WHERE id = @id;

-- name: UpdateUserTimezone :one
UPDATE users SET timezone = @timezone WHERE id = @id RETURNING *;

-- name: CountUsers :one
SELECT count(*) FROM users;

-- name: ListUsersWithWAStatus :many
SELECT u.*, a.status AS wa_status
FROM users u
LEFT JOIN wa_accounts a ON a.user_id = u.id
ORDER BY u.id;

-- name: GetUserWithWAStatus :one
SELECT u.*, a.status AS wa_status
FROM users u
LEFT JOIN wa_accounts a ON a.user_id = u.id
WHERE u.id = @id;

-- name: RecordLoginFailure :one
-- Counts one wrong password. Updates only when the user is neither locked nor in
-- a backoff, so a parallel request that already started one yields no row.
-- Right-hand sides see the old row values.
UPDATE users SET
  failed_login_count = CASE
    WHEN failed_login_count + 1 < @max_failures::int THEN failed_login_count + 1
    ELSE 0
  END,
  login_strikes = CASE
    WHEN failed_login_count + 1 < @max_failures::int THEN login_strikes
    ELSE login_strikes + 1
  END,
  login_backoff_until = CASE
    WHEN failed_login_count + 1 < @max_failures::int THEN NULL
    WHEN login_strikes + 1 >= @max_strikes::int THEN NULL
    ELSE now() + @backoff::interval
  END,
  locked_at = CASE
    WHEN failed_login_count + 1 >= @max_failures::int AND login_strikes + 1 >= @max_strikes::int THEN now()
    ELSE NULL
  END
WHERE id = @id
  AND locked_at IS NULL
  AND (login_backoff_until IS NULL OR login_backoff_until <= now())
RETURNING login_backoff_until, locked_at;

-- name: ResetLoginFailures :exec
UPDATE users SET failed_login_count = 0, login_strikes = 0, login_backoff_until = NULL
WHERE id = @id
  AND (failed_login_count <> 0 OR login_strikes <> 0 OR login_backoff_until IS NOT NULL);

-- name: UnlockUser :one
UPDATE users SET failed_login_count = 0, login_strikes = 0, login_backoff_until = NULL, locked_at = NULL
WHERE id = @id
RETURNING *;

-- name: UnlockUserByUsername :one
UPDATE users SET failed_login_count = 0, login_strikes = 0, login_backoff_until = NULL, locked_at = NULL
WHERE username = @username
RETURNING *;
