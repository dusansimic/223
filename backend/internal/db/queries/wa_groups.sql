-- name: UpsertGroup :exec
INSERT INTO wa_groups (account_id, jid, name, community_jid, community_name, is_announce,
                       self_is_admin, is_default_sub, participant_count, left_at, updated_at)
VALUES (@account_id, @jid, @name, sqlc.narg('community_jid'), sqlc.narg('community_name'),
        @is_announce, @self_is_admin, @is_default_sub, sqlc.narg('participant_count'), NULL, now())
ON CONFLICT (account_id, jid) DO UPDATE SET
    name = EXCLUDED.name,
    community_jid = EXCLUDED.community_jid,
    community_name = EXCLUDED.community_name,
    is_announce = EXCLUDED.is_announce,
    self_is_admin = EXCLUDED.self_is_admin,
    is_default_sub = EXCLUDED.is_default_sub,
    participant_count = EXCLUDED.participant_count,
    left_at = NULL,
    updated_at = now();

-- name: MarkGroupsLeftExcept :execrows
UPDATE wa_groups SET left_at = now(), updated_at = now()
WHERE account_id = @account_id AND left_at IS NULL AND NOT (jid = ANY(@jids::text[]));

-- name: MarkGroupLeft :exec
UPDATE wa_groups SET left_at = now(), updated_at = now()
WHERE account_id = @account_id AND jid = @jid AND left_at IS NULL;

-- name: SearchGroups :many
-- @q = raw user query (lower + unaccent done in SQL; LIKE wildcards escaped in Go)
SELECT g.jid, g.name, g.community_jid, g.community_name, g.is_announce, g.self_is_admin,
       g.participant_count,
       similarity(g.search_text, f_unaccent(lower(@q::text))) AS score
FROM wa_groups g
WHERE g.account_id = @account_id AND g.left_at IS NULL
  AND EXISTS (SELECT 1 FROM wa_accounts a WHERE a.id = g.account_id AND a.user_id = @user_id)
  AND (@q::text = '' OR g.search_text ILIKE '%' || f_unaccent(lower(@q::text)) || '%'
       OR g.search_text % f_unaccent(lower(@q::text)))
ORDER BY (@q::text = ''), score DESC, g.community_name NULLS FIRST, g.name
LIMIT @lim::int;

-- name: GetGroup :one
SELECT g.* FROM wa_groups g
JOIN wa_accounts a ON a.id = g.account_id
WHERE a.user_id = @user_id AND g.account_id = @account_id AND g.jid = @jid;

-- name: GetGroupsByJIDs :many
SELECT g.* FROM wa_groups g
JOIN wa_accounts a ON a.id = g.account_id
WHERE a.user_id = @user_id AND g.account_id = @account_id AND g.jid = ANY(@jids::text[]);
