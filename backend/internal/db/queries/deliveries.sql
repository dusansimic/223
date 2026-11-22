-- name: InsertDelivery :one
INSERT INTO deliveries AS d (schedule_id, target_id, message_id, account_id, group_jid, scheduled_for,
                        status, next_attempt_at, wa_message_id, last_error)
VALUES (sqlc.narg('schedule_id'), sqlc.narg('target_id'), @message_id, @account_id, @group_jid,
        @scheduled_for, @status, @next_attempt_at, @wa_message_id, sqlc.narg('last_error'))
ON CONFLICT (schedule_id, scheduled_for) DO NOTHING
RETURNING d.id;

-- name: ClaimNextDelivery :one
UPDATE deliveries d SET status = 'sending', attempts = attempts + 1, locked_until = now() + interval '3 minutes'
WHERE d.id = (
    SELECT q.id FROM deliveries q
    WHERE q.account_id = @account_id AND q.status IN ('pending', 'retry') AND q.next_attempt_at <= now()
    ORDER BY q.next_attempt_at FOR UPDATE SKIP LOCKED LIMIT 1)
RETURNING d.*;

-- name: MarkDeliverySent :exec
UPDATE deliveries
SET status = 'sent', body_snapshot = @body_snapshot, sent_at = @sent_at, locked_until = NULL, last_error = NULL
WHERE id = @id;

-- name: MarkDeliveryRetry :exec
UPDATE deliveries
SET status = 'retry', next_attempt_at = @next_attempt_at, last_error = @last_error, locked_until = NULL
WHERE id = @id;

-- name: MarkDeliveryFailed :exec
UPDATE deliveries SET status = 'failed', last_error = @last_error, locked_until = NULL WHERE id = @id;

-- name: RecoverStaleSending :execrows
UPDATE deliveries SET status = 'retry', locked_until = NULL
WHERE status = 'sending' AND locked_until < now();

-- name: CancelPendingForAccount :execrows
UPDATE deliveries SET status = 'canceled', last_error = @reason, locked_until = NULL
WHERE account_id = @account_id AND status IN ('pending', 'retry');

-- name: RetryDelivery :one
UPDATE deliveries d
SET status = 'retry', attempts = 0, next_attempt_at = now(), locked_until = NULL
WHERE d.id = @id AND d.status = 'failed'
  AND d.account_id IN (SELECT a.id FROM wa_accounts a WHERE a.user_id = @user_id)
RETURNING d.*;

-- name: CancelDelivery :one
UPDATE deliveries d
SET status = 'canceled', locked_until = NULL
WHERE d.id = @id AND d.status IN ('pending', 'retry')
  AND d.account_id IN (SELECT a.id FROM wa_accounts a WHERE a.user_id = @user_id)
RETURNING d.*;

-- name: ListDeliveries :many
SELECT d.*, m.title AS message_title, g.name AS group_name, g.community_name
FROM deliveries d
JOIN wa_accounts a ON a.id = d.account_id
JOIN messages m ON m.id = d.message_id
LEFT JOIN wa_groups g ON g.account_id = d.account_id AND g.jid = d.group_jid
WHERE a.user_id = @user_id
  AND (sqlc.narg('message_id')::bigint IS NULL OR d.message_id = sqlc.narg('message_id'))
  AND (sqlc.narg('statuses')::text[] IS NULL OR d.status::text = ANY(sqlc.narg('statuses')::text[]))
  AND (sqlc.narg('from_time')::timestamptz IS NULL OR d.scheduled_for >= sqlc.narg('from_time'))
  AND (sqlc.narg('to_time')::timestamptz IS NULL OR d.scheduled_for < sqlc.narg('to_time'))
  AND (sqlc.narg('cursor_created_at')::timestamptz IS NULL
       OR (d.created_at, d.id) < (sqlc.narg('cursor_created_at')::timestamptz, sqlc.narg('cursor_id')::bigint))
ORDER BY d.created_at DESC, d.id DESC
LIMIT @lim::int;

-- name: CountDeliveriesByStatus :many
SELECT status, count(*) AS count FROM deliveries
WHERE status IN ('pending', 'retry', 'sending')
GROUP BY status;

-- name: OldestDueAge :one
SELECT COALESCE(EXTRACT(EPOCH FROM (now() - min(next_attempt_at))), 0)::float8 AS age_seconds
FROM deliveries
WHERE status IN ('pending', 'retry') AND next_attempt_at <= now();

-- name: DeliveryCounts24h :many
SELECT d.status, count(*) AS count
FROM deliveries d
JOIN wa_accounts a ON a.id = d.account_id
WHERE a.user_id = @user_id AND d.created_at >= now() - interval '24 hours'
GROUP BY d.status;

-- name: ListRecentFailures :many
SELECT d.*, m.title AS message_title, g.name AS group_name, g.community_name
FROM deliveries d
JOIN wa_accounts a ON a.id = d.account_id
JOIN messages m ON m.id = d.message_id
LEFT JOIN wa_groups g ON g.account_id = d.account_id AND g.jid = d.group_jid
WHERE a.user_id = @user_id AND d.status = 'failed'
ORDER BY d.created_at DESC, d.id DESC
LIMIT @lim::int;

-- name: GetMessageBodyForDelivery :one
SELECT body, status FROM messages WHERE id = @id;

-- name: CancelDeliveryByID :exec
-- System use (sender): cancel a claimed delivery whose message is gone/archived.
UPDATE deliveries SET status = 'canceled', last_error = @reason, locked_until = NULL WHERE id = @id;

-- name: GetDeliveryForUser :one
SELECT d.*, m.title AS message_title, g.name AS group_name, g.community_name
FROM deliveries d
JOIN wa_accounts a ON a.id = d.account_id
JOIN messages m ON m.id = d.message_id
LEFT JOIN wa_groups g ON g.account_id = d.account_id AND g.jid = d.group_jid
WHERE d.id = @id AND a.user_id = @user_id;
