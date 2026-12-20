-- Portfolio. Every per-user query takes user_id.

-- ===== accounts =====

-- name: ListAccounts :many
select a.*,
       (select count(*) from holding h where h.account_id = a.id and h.qty > 0)::int as holding_count,
       (select count(*) from portfolio_txn t where t.account_id = a.id)::int as txn_count
from account a
where a.user_id = $1
order by a.created_at;

-- name: GetAccount :one
select * from account where id = $1 and user_id = $2;

-- name: FindAccount :one
select * from account where user_id = $1 and provider = $2 and label = $3;

-- name: FindAccountByRef :one
select * from account
where user_id = $1 and provider = $2 and external_ref_masked = $3
order by id limit 1;

-- name: CreateAccount :one
insert into account (user_id, kind, provider, label, external_ref_masked)
values ($1, $2, $3, $4, $5)
returning *;

-- name: UpdateAccount :one
update account set label = $3, external_ref_masked = $4
where id = $1 and user_id = $2
returning *;

-- name: DeleteAccount :execrows
delete from account where id = $1 and user_id = $2;

-- name: CountAccountContents :one
select (select count(*) from holding h where h.account_id = sqlc.arg(account_id) and h.user_id = sqlc.arg(user_id) and h.qty > 0)::int as holdings,
       (select count(*) from portfolio_txn t where t.account_id = sqlc.arg(account_id) and t.user_id = sqlc.arg(user_id))::int as txns;

-- ===== masters / lookup =====

-- name: LookupInstruments :many
select id, isin, nse_symbol, name, kind, sector, mcap_bucket
from instrument
where is_active and kind in ('stock','etf','sgb','reit','invit')
  and (upper(nse_symbol) like upper(sqlc.arg(prefix)::text) || '%'
       or isin = upper(sqlc.arg(prefix)::text)
       or name ilike all (sqlc.arg(patterns)::text[]))
order by (upper(nse_symbol) = upper(sqlc.arg(prefix)::text)) desc,
         (upper(nse_symbol) like upper(sqlc.arg(prefix)::text) || '%') desc,
         is_nifty500 desc, name
limit 12;

-- name: LookupSchemes :many
select scheme_code, isin_growth, name, amc, category, plan, option_type, latest_nav, latest_nav_date
from mf_scheme
where is_active
  and (name ilike all (sqlc.arg(patterns)::text[])
       or scheme_code::text = sqlc.arg(prefix)::text
       or isin_growth = upper(sqlc.arg(prefix)::text))
order by (plan = 'direct') desc, (option_type = 'growth') desc, name
limit 12;

-- name: GetInstrument :one
select * from instrument where id = $1;

-- name: GetScheme :one
select * from mf_scheme where scheme_code = $1;

-- name: InstrumentByISIN :one
select id, name from instrument where isin = $1;

-- name: InstrumentBySymbol :one
select id, name from instrument where upper(nse_symbol) = upper(sqlc.arg(symbol)::text);

-- name: SchemeByISIN :one
select scheme_code, name from mf_scheme where isin_growth = $1 or isin_reinvest = $1 limit 1;

-- ===== holdings =====

-- name: GetHolding :one
select * from holding where id = $1 and user_id = $2;

-- name: GetHoldingByPos :one
select * from holding
where user_id = $1 and account_id = $2
  and instrument_id is not distinct from sqlc.narg(instrument_id)::bigint
  and scheme_code is not distinct from sqlc.narg(scheme_code)::int;

-- name: InsertHolding :one
insert into holding (user_id, account_id, instrument_id, scheme_code, qty, avg_cost, entry_mode, as_of, realised_pnl)
values ($1, $2, $3, $4, $5, $6, $7, $8, $9)
returning *;

-- name: UpdateHolding :one
update holding set qty = $3, avg_cost = $4, entry_mode = $5, as_of = $6, realised_pnl = $7
where id = $1 and user_id = $2
returning *;

-- name: DeleteHolding :execrows
delete from holding where id = $1 and user_id = $2;

-- name: ListAccountHoldings :many
select h.*, coalesce(i.name, s.name)::text as name,
       (select count(*) from portfolio_txn t
         where t.account_id = h.account_id
           and t.instrument_id is not distinct from h.instrument_id
           and t.scheme_code is not distinct from h.scheme_code)::int as txn_count
from holding h
left join instrument i on i.id = h.instrument_id
left join mf_scheme s on s.scheme_code = h.scheme_code
where h.user_id = $1 and h.account_id = $2;

-- name: ListHoldingsValued :many
select h.id, h.account_id, a.label as account_label, a.provider as account_provider,
       h.instrument_id, h.scheme_code, h.qty, h.avg_cost, h.entry_mode, h.as_of, h.realised_pnl, h.updated_at,
       i.isin, i.nse_symbol, i.name as instrument_name, i.kind as instrument_kind, i.sector, i.industry, i.mcap_bucket,
       s.name as scheme_name, s.isin_growth, s.amc, s.category, s.plan, s.option_type, s.expense_ratio,
       s.latest_nav, s.latest_nav_date,
       q.ltp as quote_ltp, q.change_abs as quote_change, q.prev_close as quote_prev, q.quoted_at,
       pd.trade_date as close_date, pd.close as close_price, pd.prev_close as close_prev,
       nv.nav as prev_nav,
       (select count(*) from portfolio_txn t
         where t.account_id = h.account_id
           and t.instrument_id is not distinct from h.instrument_id
           and t.scheme_code is not distinct from h.scheme_code)::int as txn_count
from holding h
join account a on a.id = h.account_id
left join instrument i on i.id = h.instrument_id
left join mf_scheme s on s.scheme_code = h.scheme_code
left join quote_latest q on q.instrument_id = h.instrument_id
left join price_daily pd on pd.instrument_id = h.instrument_id
  and pd.trade_date = (select max(p.trade_date) from price_daily p where p.instrument_id = h.instrument_id)
left join mf_nav nv on nv.scheme_code = h.scheme_code
  and nv.nav_date = (select max(n.nav_date) from mf_nav n where n.scheme_code = h.scheme_code and n.nav_date < s.latest_nav_date)
where h.user_id = $1
order by h.id;

-- ===== transactions =====

-- name: InsertTxn :one
insert into portfolio_txn (user_id, account_id, instrument_id, scheme_code, txn_date, kind, qty, price,
                           charges, amount, source, import_job_id, external_id, note)
values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)
returning *;

-- name: InsertTxnIfNew :execrows
insert into portfolio_txn (user_id, account_id, instrument_id, scheme_code, txn_date, kind, qty, price,
                           charges, amount, source, import_job_id, external_id, note)
values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)
on conflict (account_id, external_id) do nothing;

-- name: GetTxn :one
select * from portfolio_txn where id = $1 and user_id = $2;

-- name: UpdateTxn :one
update portfolio_txn
set txn_date = $3, kind = $4, qty = $5, price = $6, charges = $7, amount = $8, note = $9
where id = $1 and user_id = $2
returning *;

-- name: DeleteTxn :execrows
delete from portfolio_txn where id = $1 and user_id = $2;

-- name: ListPosTxns :many
select * from portfolio_txn
where user_id = $1 and account_id = $2
  and instrument_id is not distinct from sqlc.narg(instrument_id)::bigint
  and scheme_code is not distinct from sqlc.narg(scheme_code)::int
order by txn_date, id;

-- name: ListTxns :many
select t.*, a.label as account_label, coalesce(i.nse_symbol, '')::text as symbol,
       coalesce(i.name, s.name)::text as name
from portfolio_txn t
join account a on a.id = t.account_id
left join instrument i on i.id = t.instrument_id
left join mf_scheme s on s.scheme_code = t.scheme_code
where t.user_id = sqlc.arg(user_id)
  and (sqlc.narg(account_id)::bigint is null or t.account_id = sqlc.narg(account_id))
  and (sqlc.narg(instrument_id)::bigint is null or t.instrument_id = sqlc.narg(instrument_id))
  and (sqlc.narg(scheme_code)::int is null or t.scheme_code = sqlc.narg(scheme_code))
  and (sqlc.narg(from_date)::date is null or t.txn_date >= sqlc.narg(from_date))
  and (sqlc.narg(to_date)::date is null or t.txn_date <= sqlc.narg(to_date))
order by t.txn_date desc, t.id desc
limit sqlc.arg(row_limit);

-- name: ListUserFlowTxns :many
select account_id, instrument_id, scheme_code, txn_date, kind, qty, price, charges, amount
from portfolio_txn
where user_id = $1
order by txn_date, id;

-- name: ListAccountExternalIDs :many
select external_id::text from portfolio_txn where user_id = $1 and account_id = $2 and external_id is not null;

-- ===== lots =====

-- name: DeletePosLots :exec
delete from lot
where user_id = $1 and account_id = $2
  and instrument_id is not distinct from sqlc.narg(instrument_id)::bigint
  and scheme_code is not distinct from sqlc.narg(scheme_code)::int;

-- name: InsertLot :exec
insert into lot (user_id, account_id, instrument_id, scheme_code, buy_txn_id, buy_date, qty_open, cost_per_unit)
values ($1, $2, $3, $4, $5, $6, $7, $8);

-- name: ListPosLots :many
select * from lot
where user_id = $1 and account_id = $2
  and instrument_id is not distinct from sqlc.narg(instrument_id)::bigint
  and scheme_code is not distinct from sqlc.narg(scheme_code)::int
order by buy_date, id;

-- ===== corporate actions =====

-- name: InstrumentCorpActions :many
select id, kind, ex_date, ratio_from, ratio_to from corporate_action
where instrument_id = $1 and kind in ('split','bonus') and ex_date <= $2
order by ex_date;

-- name: PendingCorpActions :many
select id, instrument_id, kind, ex_date, ratio_from, ratio_to from corporate_action
where applied_at is null and kind in ('split','bonus') and ex_date <= $1
order by ex_date, id;

-- name: MarkCorpActionApplied :exec
update corporate_action set applied_at = now() where id = $1;

-- Snapshot (no-transaction) holdings of an instrument stated before the ex-date. System job: all users.
-- name: SnapshotHoldingsBefore :many
select h.* from holding h
where h.instrument_id = $1 and h.as_of < $2 and h.qty > 0
  and not exists (select 1 from portfolio_txn t where t.account_id = h.account_id and t.instrument_id = h.instrument_id);

-- name: AdjustSnapshotHolding :exec
update holding set qty = $2, avg_cost = $3, as_of = $4 where id = $1;

-- name: PositionsWithTxns :many
select distinct user_id, account_id from portfolio_txn where instrument_id = $1;

-- ===== mutual funds =====

-- name: SchemeNavs :many
select nav_date, nav from mf_nav
where scheme_code = $1 and nav_date between $2 and $3
order by nav_date;

-- name: SchemeNavBounds :one
select min(nav_date)::date as first_date, max(nav_date)::date as last_date, count(*)::int as n
from mf_nav where scheme_code = $1;

-- name: InsertNavs :execrows
insert into mf_nav (scheme_code, nav_date, nav)
select sqlc.arg(scheme_code)::int, unnest(sqlc.arg(dates)::date[]), unnest(sqlc.arg(navs)::numeric[])
on conflict do nothing;

-- ===== other assets =====

-- name: ListAssets :many
select * from asset_manual where user_id = $1 order by kind, id;

-- name: GetAsset :one
select * from asset_manual where id = $1 and user_id = $2;

-- name: CreateAsset :one
insert into asset_manual (user_id, kind, label, qty, purity, invested, value, as_of, meta)
values ($1, $2, $3, $4, $5, $6, $7, $8, $9)
returning *;

-- name: UpdateAsset :one
update asset_manual
set kind = $3, label = $4, qty = $5, purity = $6, invested = $7, value = $8, as_of = $9, meta = $10
where id = $1 and user_id = $2
returning *;

-- name: DeleteAsset :execrows
delete from asset_manual where id = $1 and user_id = $2;

-- name: LatestMetalRates :many
select distinct on (metal) metal, rate_inr, unit, rate_date, session, source
from metal_rate
order by metal, rate_date desc, (source = 'ibja') desc, session desc;

-- ===== benchmark =====

-- name: IndexSeries :many
select trade_date, close from index_value
where index_code = $1 and trade_date >= $2
order by trade_date;

-- name: IndexCodes :many
select distinct index_code from index_value where index_code = any(sqlc.arg(codes)::text[]);

-- ===== imports =====

-- name: CreateImportJob :one
insert into import_job (user_id, source, storage_path, status, file_name, account_label)
values ($1, $2, $3, 'uploaded', $4, $5)
returning id, user_id, source, status, file_name, account_label, created_at;

-- name: GetImportJob :one
select * from import_job where id = $1 and user_id = $2;

-- name: LockImportJob :one
select * from import_job where id = $1 and user_id = $2 for update;

-- name: ListImportJobs :many
select id, source, status, file_name, account_label, error, summary, created_at, updated_at,
       (preview -> 'counts') as counts
from import_job where user_id = $1
order by created_at desc limit 30;

-- name: SetImportStatus :exec
update import_job set status = $3, error = $4 where id = $1 and user_id = $2;

-- name: SetImportPreview :exec
update import_job set preview = $3, status = 'preview_ready', error = null where id = $1 and user_id = $2;

-- name: SetImportCommitted :exec
update import_job set status = 'committed', summary = $3, storage_path = null where id = $1 and user_id = $2;

-- name: SetImportCancelled :exec
update import_job set status = 'cancelled', storage_path = null where id = $1 and user_id = $2;

-- ===== broker connections =====

-- name: ListBrokerConnections :many
select id, broker, account_id, status, token_expires_at, last_sync_at, last_error, created_at, updated_at
from broker_connection where user_id = $1;

-- name: GetBrokerConnection :one
select * from broker_connection where user_id = $1 and broker = $2;

-- name: UpsertBrokerConnection :one
insert into broker_connection (user_id, broker, status, token_encrypted, token_expires_at, last_error)
values ($1, $2, $3, $4, $5, $6)
on conflict (user_id, broker) do update
  set status = excluded.status, token_encrypted = excluded.token_encrypted,
      token_expires_at = excluded.token_expires_at, last_error = excluded.last_error
returning id, broker, status, token_expires_at, last_sync_at;

-- name: SetBrokerSynced :exec
update broker_connection set last_sync_at = now(), account_id = coalesce($3, account_id), status = $4, last_error = $5
where user_id = $1 and broker = $2;

-- name: DeleteBrokerConnection :execrows
delete from broker_connection where user_id = $1 and broker = $2;
