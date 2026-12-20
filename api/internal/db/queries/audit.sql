-- Activity log (audit_log, written by triggers — see migration 20261204007200). Per user: every query filters by user_id.

-- Newest first. Cursor = the id of the last row of the previous page; rows sort by (at, id), so the cursor row's
-- own (at, id) is the bound. A cursor id that is not the caller's matches nothing.
-- name: ListAudit :many
select a.id, a.at, a.entity, a.entity_id, a.action, a.source, a.summary, a.changes, a.tx_id
from audit_log a
where a.user_id = sqlc.arg(user_id)
  and (sqlc.narg(entity)::text is null or a.entity = sqlc.narg(entity))
  and (sqlc.narg(action)::text is null or a.action = sqlc.narg(action))
  and (sqlc.narg(from_at)::timestamptz is null or a.at >= sqlc.narg(from_at))
  and (sqlc.narg(to_at)::timestamptz is null or a.at < sqlc.narg(to_at))
  and (sqlc.narg(q)::text is null or a.summary ilike '%' || sqlc.narg(q) || '%' or a.entity_id = sqlc.narg(q))
  and (sqlc.narg(before_id)::bigint is null or (a.at, a.id) < (
        select b.at, b.id from audit_log b where b.id = sqlc.narg(before_id) and b.user_id = sqlc.arg(user_id)))
order by a.at desc, a.id desc
limit sqlc.arg(row_limit);
