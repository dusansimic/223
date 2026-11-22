-- name: AddTarget :one
INSERT INTO targets (message_id, account_id, group_jid)
SELECT m.id, a.id, g.jid
FROM messages m
JOIN wa_accounts a ON a.user_id = m.user_id
JOIN wa_groups g ON g.account_id = a.id AND g.jid = @group_jid AND g.left_at IS NULL
WHERE m.id = @message_id AND m.user_id = @user_id
ON CONFLICT DO NOTHING
RETURNING *;

-- name: ListTargetsForMessage :many
SELECT t.id, t.message_id, t.account_id, t.group_jid,
       g.name, g.community_jid, g.community_name, g.is_announce, g.self_is_admin,
       g.participant_count, g.left_at
FROM targets t
JOIN messages m ON m.id = t.message_id
JOIN wa_groups g ON g.account_id = t.account_id AND g.jid = t.group_jid
WHERE t.message_id = @message_id AND m.user_id = @user_id
ORDER BY g.community_name NULLS FIRST, g.name, t.id;

-- name: GetTargetForUser :one
SELECT t.* FROM targets t
JOIN messages m ON m.id = t.message_id
WHERE t.id = @target_id AND m.user_id = @user_id;

-- name: DeleteTarget :execrows
DELETE FROM targets t
WHERE t.id = @id AND t.message_id IN (SELECT m.id FROM messages m WHERE m.user_id = @user_id);
