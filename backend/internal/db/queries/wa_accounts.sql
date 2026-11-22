-- name: GetOrCreateAccountForUser :one
INSERT INTO wa_accounts (user_id) VALUES (@user_id)
ON CONFLICT (user_id) DO UPDATE SET user_id = EXCLUDED.user_id
RETURNING *;

-- name: GetAccountByUser :one
SELECT * FROM wa_accounts WHERE user_id = @user_id;

-- name: GetAccountByID :one
SELECT * FROM wa_accounts WHERE id = @id;

-- name: ListLinkedAccounts :many
SELECT * FROM wa_accounts WHERE device_jid IS NOT NULL ORDER BY id;

-- name: SetAccountLinked :one
UPDATE wa_accounts
SET device_jid = @device_jid, phone = @phone, push_name = @push_name, linked_at = now()
WHERE id = @id
RETURNING *;

-- name: SetAccountStatus :exec
UPDATE wa_accounts
SET status = @status,
    status_detail = sqlc.narg('detail'),
    last_connected_at = CASE WHEN @status::wa_status = 'connected' THEN now() ELSE last_connected_at END
WHERE id = @id;

-- name: SetAccountUnlinked :exec
UPDATE wa_accounts
SET device_jid = NULL, phone = NULL, push_name = NULL, linked_at = NULL,
    status = @status, status_detail = NULL
WHERE id = @id;

-- name: SetGroupsSynced :exec
UPDATE wa_accounts SET groups_synced_at = now() WHERE id = @id;

-- name: CountAccountsByStatus :many
SELECT status, count(*) AS count FROM wa_accounts GROUP BY status;
