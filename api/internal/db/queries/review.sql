-- Review list (stars) (per user; every query filters by user_id).

-- name: ListStars :many
select s.id, s.instrument_id, s.scheme_code, s.target_price, s.note, s.created_at,
       i.nse_symbol, i.name as instrument_name, i.kind,
       m.name as scheme_name, m.latest_nav, m.latest_nav_date,
       st.close, st.prev_close, st.change_pct, st.trade_date,
       q.ltp, q.change_pct as q_change_pct, q.quoted_at
from star s
left join instrument i on i.id = s.instrument_id
left join mf_scheme m on m.scheme_code = s.scheme_code
left join instrument_stat st on st.instrument_id = s.instrument_id
left join quote_latest q on q.instrument_id = s.instrument_id
where s.user_id = sqlc.arg(user_id)
order by s.created_at desc;

-- name: UpsertStarInstrument :one
insert into star (user_id, instrument_id, target_price, note)
values (sqlc.arg(user_id), sqlc.arg(instrument_id), sqlc.narg(target_price), sqlc.narg(note))
on conflict (user_id, instrument_id) where instrument_id is not null
do update set target_price = excluded.target_price, note = excluded.note
returning *;

-- name: UpsertStarScheme :one
insert into star (user_id, scheme_code, target_price, note)
values (sqlc.arg(user_id), sqlc.arg(scheme_code), sqlc.narg(target_price), sqlc.narg(note))
on conflict (user_id, scheme_code) where scheme_code is not null
do update set target_price = excluded.target_price, note = excluded.note
returning *;

-- name: UpdateStar :one
update star set target_price = sqlc.narg(target_price), note = sqlc.narg(note)
where id = sqlc.arg(id) and user_id = sqlc.arg(user_id)
returning *;

-- name: DeleteStar :execrows
delete from star where id = sqlc.arg(id) and user_id = sqlc.arg(user_id);

-- name: GetStarForInstrument :one
select * from star where user_id = sqlc.arg(user_id) and instrument_id = sqlc.arg(instrument_id);

-- name: GetStarForScheme :one
select * from star where user_id = sqlc.arg(user_id) and scheme_code = sqlc.arg(scheme_code);

-- name: RecentNavsForUserStars :many
-- Last NAVs of the user's starred schemes (newest first) for the day change.
select n.scheme_code, n.nav_date, n.nav from mf_nav n
where n.scheme_code in (select s.scheme_code from star s where s.user_id = sqlc.arg(user_id) and s.scheme_code is not null)
  and n.nav_date >= current_date - 30
order by n.scheme_code, n.nav_date desc;
