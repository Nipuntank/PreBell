-- price_backfill bookkeeping: the start date from which yfinance history has already been requested.
-- NULL = never backfilled. Lets the job skip instruments that are done (incl. recent listings whose
-- history simply starts later) and re-run only when the retention window grows (1y -> 5y on starring).
alter table public.instrument add column if not exists price_history_from date;
