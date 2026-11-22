-- name: CreateMessage :one
INSERT INTO messages (user_id, title, body) VALUES (@user_id, @title, @body) RETURNING *;

-- name: GetMessage :one
SELECT * FROM messages WHERE id = @id AND user_id = @user_id;

-- name: ListMessages :many
SELECT m.*,
       (SELECT count(*) FROM targets t WHERE t.message_id = m.id) AS target_count,
       (SELECT s.next_run_at FROM schedules s JOIN targets t ON t.id = s.target_id
         WHERE t.message_id = m.id AND s.enabled AND s.next_run_at IS NOT NULL
         ORDER BY s.next_run_at LIMIT 1) AS next_send_at
FROM messages m
WHERE m.user_id = @user_id
  AND (sqlc.narg('status')::message_status IS NULL OR m.status = sqlc.narg('status'))
ORDER BY m.updated_at DESC, m.id DESC;

-- name: UpdateMessage :one
UPDATE messages SET title = @title, body = @body, updated_at = now()
WHERE id = @id AND user_id = @user_id
RETURNING *;

-- name: SetMessageStatus :one
UPDATE messages SET status = @status, updated_at = now()
WHERE id = @id AND user_id = @user_id
RETURNING *;

-- name: DeleteMessage :execrows
DELETE FROM messages WHERE id = @id AND user_id = @user_id;

-- name: CountMessagesByStatus :many
SELECT status, count(*) AS count FROM messages GROUP BY status;
