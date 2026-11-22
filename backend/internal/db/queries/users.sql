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
