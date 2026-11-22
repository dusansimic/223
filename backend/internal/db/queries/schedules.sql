-- name: CreateSchedule :one
INSERT INTO schedules (target_id, kind, timezone, once_at, times, weekdays, month_days,
                       starts_on, ends_on, enabled, next_run_at)
SELECT t.id, @kind::schedule_kind, @timezone::text, sqlc.narg('once_at')::timestamptz,
       COALESCE(@times::time[], '{}'), COALESCE(@weekdays::smallint[], '{}'), COALESCE(@month_days::smallint[], '{}'),
       sqlc.narg('starts_on')::date, sqlc.narg('ends_on')::date, @enabled::boolean,
       sqlc.narg('next_run_at')::timestamptz
FROM targets t
JOIN messages m ON m.id = t.message_id
WHERE t.id = @target_id AND m.user_id = @user_id
RETURNING *;

-- name: UpdateSchedule :one
UPDATE schedules s SET
    kind = @kind::schedule_kind, timezone = @timezone::text, once_at = sqlc.narg('once_at')::timestamptz,
    times = COALESCE(@times::time[], '{}'), weekdays = COALESCE(@weekdays::smallint[], '{}'), month_days = COALESCE(@month_days::smallint[], '{}'),
    starts_on = sqlc.narg('starts_on')::date, ends_on = sqlc.narg('ends_on')::date,
    enabled = @enabled::boolean, next_run_at = sqlc.narg('next_run_at')::timestamptz
WHERE s.id = @id
  AND s.target_id IN (SELECT t.id FROM targets t JOIN messages m ON m.id = t.message_id WHERE m.user_id = @user_id)
RETURNING s.*;

-- name: DeleteSchedule :execrows
DELETE FROM schedules s
WHERE s.id = @id
  AND s.target_id IN (SELECT t.id FROM targets t JOIN messages m ON m.id = t.message_id WHERE m.user_id = @user_id);

-- name: GetScheduleForUser :one
SELECT s.* FROM schedules s
JOIN targets t ON t.id = s.target_id
JOIN messages m ON m.id = t.message_id
WHERE s.id = @id AND m.user_id = @user_id;

-- name: ListSchedulesForMessage :many
SELECT s.* FROM schedules s
JOIN targets t ON t.id = s.target_id
JOIN messages m ON m.id = t.message_id
WHERE t.message_id = @message_id AND m.user_id = @user_id
ORDER BY s.target_id, s.id;

-- name: ListSchedulesForTarget :many
SELECT s.* FROM schedules s
JOIN targets t ON t.id = s.target_id
JOIN messages m ON m.id = t.message_id
WHERE s.target_id = @target_id AND m.user_id = @user_id
ORDER BY s.id;

-- name: SetScheduleNextRun :exec
UPDATE schedules
SET next_run_at = sqlc.narg('next_run_at'), last_planned_at = COALESCE(sqlc.narg('last_planned_at'), last_planned_at)
WHERE id = @id;

-- name: ClaimDueSchedules :many
SELECT s.*, t.account_id, t.group_jid, t.message_id
FROM schedules s
JOIN targets t ON t.id = s.target_id
JOIN messages m ON m.id = t.message_id
WHERE s.enabled AND s.next_run_at <= @now::timestamptz AND m.status = 'active'
ORDER BY s.next_run_at
FOR UPDATE OF s SKIP LOCKED
LIMIT @lim::int;

-- name: ListActiveSchedulesForUser :many
SELECT s.*, t.message_id, t.account_id, t.group_jid, m.title AS message_title,
       g.name AS group_name, g.community_name
FROM schedules s
JOIN targets t ON t.id = s.target_id
JOIN messages m ON m.id = t.message_id
JOIN wa_groups g ON g.account_id = t.account_id AND g.jid = t.group_jid
WHERE m.user_id = @user_id AND m.status = 'active' AND s.enabled
ORDER BY s.next_run_at NULLS LAST, s.id;

-- name: ListSchedulesForMessageRecompute :many
-- System use (caller already verified ownership): all schedules of a message.
SELECT s.* FROM schedules s
JOIN targets t ON t.id = s.target_id
WHERE t.message_id = @message_id
ORDER BY s.id;

-- name: CountActiveSchedulesByKind :many
SELECT s.kind, count(*) AS count
FROM schedules s
JOIN targets t ON t.id = s.target_id
JOIN messages m ON m.id = t.message_id
WHERE s.enabled AND s.next_run_at IS NOT NULL AND m.status = 'active'
GROUP BY s.kind;
