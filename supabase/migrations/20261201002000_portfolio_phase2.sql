-- StockAgent — Phase 2 additions to the portfolio tables (no new tables).

-- Snapshot holdings (quick entry / holdings-only imports) have no dated transactions.
-- as_of = the date their qty + avg cost were true; split/bonus with ex_date > as_of adjusts them once
-- and moves as_of forward, so re-running the corporate-action job is idempotent.
alter table public.holding
  add column as_of        date not null default current_date,
  add column realised_pnl numeric(18,2) not null default 0;   -- FIFO realised P&L (+ dividends) from txns

-- What the user uploaded (display only) and the account label they chose for a broker file.
alter table public.import_job
  add column file_name     text,
  add column account_label text;

-- Recompute reads all txns of one position in one account.
create index portfolio_txn_pos_instr_idx on public.portfolio_txn (account_id, instrument_id) where instrument_id is not null;
create index portfolio_txn_pos_scheme_idx on public.portfolio_txn (account_id, scheme_code) where scheme_code is not null;
create index lot_pos_idx on public.lot (account_id, instrument_id, scheme_code);
create index corporate_action_pending_idx on public.corporate_action (ex_date) where applied_at is null;
