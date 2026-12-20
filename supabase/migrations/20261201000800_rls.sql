-- StockAgent — Row Level Security
-- The Go service and Python jobs connect as the database owner and bypass RLS;
-- they MUST still filter per-user queries by user_id (sqlc queries take it as a parameter).
-- RLS protects any direct Supabase client access (anon/authenticated roles).

do $$
declare
  t text;
  shared_tables text[] := array[
    'instrument','market_holiday','price_daily','quote_latest','quote_intraday','index_value',
    'metal_rate','fii_dii_flow','global_quote','mf_scheme','mf_nav','mf_holding',
    'fundamental_annual','fundamental_quarterly','shareholding','corporate_action',
    'technical_daily','score_daily','signal_daily','news_item','news_company','filing',
    'news_impact','impact_check','report'
  ];
  own_tables text[] := array[
    'profile','account','broker_connection','import_job','portfolio_txn','lot','holding',
    'asset_manual','portfolio_snapshot','target_allocation','star','notification_channel',
    'alert_rule','alert_event','chat_session','chat_message'
  ];
  locked_tables text[] := array[
    'invite_allowlist','job_run','raw_blob','telegram_link_code','message_log','ai_usage'
  ];
begin
  foreach t in array shared_tables loop
    execute format('alter table public.%I enable row level security', t);
    execute format('create policy %I on public.%I for select to authenticated using (true)', t || '_read', t);
  end loop;

  foreach t in array own_tables loop
    execute format('alter table public.%I enable row level security', t);
    execute format(
      'create policy %I on public.%I for all to authenticated using (user_id = (select auth.uid())) with check (user_id = (select auth.uid()))',
      t || '_own', t);
  end loop;

  -- No policies => no access for anon/authenticated; server-side only.
  foreach t in array locked_tables loop
    execute format('alter table public.%I enable row level security', t);
  end loop;
end $$;

-- broker tokens are never readable from the browser, even by their owner
revoke select (token_encrypted) on public.broker_connection from authenticated, anon;

-- Views run with the caller's rights so RLS on holding/star applies
alter view public.tracked_instrument set (security_invoker = true);
alter view public.tracked_scheme set (security_invoker = true);
