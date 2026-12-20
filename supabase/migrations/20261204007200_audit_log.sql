-- PreBell — Activity log (audit trail). Additive only.
--
--   * audit_log (NEW): one row per change a user makes (or that is made for them: imports, broker sync, SIP
--     generator, corporate actions). Written by AFTER row triggers, so every write path (web, Telegram bot,
--     broker sync, imports, Python jobs) is covered without handler code.
--       entity    account | holding | transaction | asset | import | review_item | alert_rule |
--                 notification_settings | ai_prefs | telegram_link | profile | broker_connection | report |
--                 target_allocation | saved_screen
--       action    create | update | delete
--       source    web | telegram | broker_sync | import | job | null (unknown, usually the web app).
--                 Taken from `set_config('app.audit_source', '<source>', true)` when a writer sets it; else
--                 inferred inside the same DB transaction (a broker/csv/cas/sip/corporate-action transaction
--                 row, an import commit); else null.
--       summary   human readable ("Holding RELIANCE (Zerodha): qty 300 → 250").
--       changes   only the changed fields: {"field": [old, new]}; create = [null, new] of the row's fields,
--                 delete = [old, null]. Secrets (token/password/hash/encrypted columns) never appear.
--       tx_id     the writing DB transaction: the web groups bulk changes (an import commit, an account
--                 delete cascade) by it. Null on the import history rows backfilled below.
--   * Not audited (derived / system / noisy): lot (rebuilt from transactions on every recompute), prices,
--     news, job_run, message_log, alert_event, ai_usage, chat, sessions, login_log, link codes.
--   * UPDATEs that only touch updated_at / as_of / last_sync_at / derived columns write nothing; a delete +
--     re-insert of the same key in one transaction (target_allocation save) is folded into one update.
--   * Auditing never blocks the user's write: a failure inside the trigger is downgraded to a WARNING.
--
-- RLS on, no policies (the API connects as the database owner and filters by user_id).

create table if not exists public.audit_log (
  id         bigserial primary key,
  user_id    uuid not null references public.app_user(id) on delete cascade,
  at         timestamptz not null default now(),
  entity     text not null,
  entity_id  text,
  action     text not null check (action in ('create','update','delete')),
  source     text,
  summary    text not null,
  changes    jsonb not null default '{}'::jsonb,
  tx_id      bigint
);
create index if not exists audit_log_user_at_idx on public.audit_log (user_id, at desc, id desc);
alter table public.audit_log enable row level security;
revoke all on public.audit_log from anon, authenticated;
revoke all on sequence public.audit_log_id_seq from anon, authenticated;

-- ---------- helpers ----------

-- Column names that may hold secrets: never copied into changes.
create or replace function public.audit_is_secret(k text) returns boolean
language sql immutable as $$
  select k ~* '(token|secret|password|passwd|hash|encrypted|api_key|otp)'
$$;

-- Numbers without trailing zeros (300.000000 → 300), long text cut to 200 chars.
create or replace function public.audit_clean(v jsonb) returns jsonb
language sql immutable as $$
  select case
    when v is null or jsonb_typeof(v) = 'null' then 'null'::jsonb
    when jsonb_typeof(v) = 'number' then to_jsonb(trim_scale((v #>> '{}')::numeric))
    when jsonb_typeof(v) = 'string' and length(v #>> '{}') > 200 then to_jsonb(left(v #>> '{}', 199) || '…')
    else v
  end
$$;

-- One value for a summary line (timestamps in IST, dates as "02 Dec 2026").
create or replace function public.audit_fmt(k text, v jsonb) returns text
language sql stable as $$
  select case
    when v is null or jsonb_typeof(v) = 'null' then '—'
    when jsonb_typeof(v) = 'boolean' then case when (v #>> '{}')::boolean then 'on' else 'off' end
    when jsonb_typeof(v) = 'number' then
      case when k ~ '(^|_|\.)(avg_cost|price|amount|charges|invested|value|target_price|cost_per_unit|realised_pnl)$'
           then '₹' else '' end || trim_scale((v #>> '{}')::numeric)::text
    when jsonb_typeof(v) = 'string' and (v #>> '{}') ~ '^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}' then
      to_char((v #>> '{}')::timestamptz at time zone 'Asia/Kolkata', 'DD Mon YYYY HH24:MI')
    when jsonb_typeof(v) = 'string' and (v #>> '{}') ~ '^\d{4}-\d{2}-\d{2}$' then
      to_char((v #>> '{}')::date, 'DD Mon YYYY')
    when jsonb_typeof(v) = 'string' then
      case when length(v #>> '{}') > 40 then left(v #>> '{}', 39) || '…' else v #>> '{}' end
    else case when length(v::text) > 40 then left(v::text, 39) || '…' else v::text end
  end
$$;

-- "stock" / "fund" / "account" instead of raw ids.
create or replace function public.audit_ref(k text, v jsonb, out key text, out val jsonb)
language plpgsql stable as $$
begin
  key := k;
  val := public.audit_clean(v);
  if v is null or jsonb_typeof(v) = 'null' then
    if k = 'instrument_id' then key := 'stock'; elsif k = 'scheme_code' then key := 'fund'; elsif k = 'account_id' then key := 'account'; end if;
    return;
  end if;
  if k = 'instrument_id' then
    key := 'stock';
    select to_jsonb(coalesce(i.nse_symbol, i.name)) into val from public.instrument i where i.id = (v #>> '{}')::bigint;
  elsif k = 'scheme_code' then
    key := 'fund';
    select to_jsonb(s.name) into val from public.mf_scheme s where s.scheme_code = (v #>> '{}')::int;
  elsif k = 'account_id' then
    key := 'account';
    select to_jsonb(a.label) into val from public.account a where a.id = (v #>> '{}')::bigint;
  end if;
  val := coalesce(val, to_jsonb('#' || (v #>> '{}')));
end $$;

-- Changed fields between two rows: {field: [old, new]}. Objects (params, meta, routing, analysis_prefs) are
-- compared key by key ("params.price"). A null side = create / delete: every non-null field is listed.
create or replace function public.audit_diff(o jsonb, n jsonb, ign text[]) returns jsonb
language plpgsql stable as $$
declare
  k text;
  ov jsonb; nv jsonb;
  sk text;
  r record;
  out jsonb := '{}'::jsonb;
begin
  for k in select distinct x from (select jsonb_object_keys(coalesce(o, '{}'::jsonb)) x
                                    union select jsonb_object_keys(coalesce(n, '{}'::jsonb))) ks order by 1 loop
    continue when k = any(ign) or public.audit_is_secret(k);
    ov := coalesce(o -> k, 'null'::jsonb);
    nv := coalesce(n -> k, 'null'::jsonb);
    continue when ov = nv;
    if (o is null or n is null) and jsonb_typeof(coalesce(n, o) -> k) = 'object' and coalesce(n, o) -> k = '{}'::jsonb then
      continue;
    end if;
    if jsonb_typeof(ov) = 'object' and jsonb_typeof(nv) = 'object' then
      for sk in select distinct x from (select jsonb_object_keys(ov) x union select jsonb_object_keys(nv)) s order by 1 loop
        continue when public.audit_is_secret(sk) or coalesce(ov -> sk, 'null'::jsonb) = coalesce(nv -> sk, 'null'::jsonb);
        out := out || jsonb_build_object(k || '.' || sk,
          jsonb_build_array(public.audit_clean(ov -> sk), public.audit_clean(nv -> sk)));
      end loop;
    else
      if o is not null and n is not null then
        select * into r from public.audit_ref(k, ov);
        out := out || jsonb_build_object(r.key, jsonb_build_array(r.val, (public.audit_ref(k, nv)).val));
      else
        select * into r from public.audit_ref(k, case when o is null then nv else ov end);
        out := out || jsonb_build_object(r.key, case when o is null then jsonb_build_array(null, r.val) else jsonb_build_array(r.val, null) end);
      end if;
    end if;
  end loop;
  return out;
end $$;

-- "RELIANCE" / "Parag Parikh Flexi Cap Fund - Direct Growth" (+ " (Zerodha)" when with_account).
create or replace function public.audit_security(r jsonb, with_account boolean) returns text
language plpgsql stable as $$
declare
  s text; a text;
begin
  if r ->> 'instrument_id' is not null then
    select coalesce(i.nse_symbol, i.name) into s from public.instrument i where i.id = (r ->> 'instrument_id')::bigint;
    s := coalesce(s, 'stock #' || (r ->> 'instrument_id'));
  elsif r ->> 'scheme_code' is not null then
    select m.name into s from public.mf_scheme m where m.scheme_code = (r ->> 'scheme_code')::int;
    s := coalesce(s, 'fund #' || (r ->> 'scheme_code'));
  end if;
  if with_account and r ->> 'account_id' is not null then
    select x.label into a from public.account x where x.id = (r ->> 'account_id')::bigint;
    if a is not null then s := coalesce(s, '') || ' (' || a || ')'; end if;
  end if;
  return coalesce(s, '');
end $$;

-- Import outcome line, used by the trigger and by the history backfill below.
create or replace function public.audit_import_summary(j jsonb) returns text
language plpgsql stable as $$
declare
  name text := coalesce(nullif(j ->> 'file_name', ''),
                        case when j ->> 'source' like 'broker_%' then 'broker sync' || coalesce(' (' || (j ->> 'account_label') || ')', '')
                             else j ->> 'source' end);
  s jsonb := coalesce(j -> 'summary', '{}'::jsonb);
  parts text[] := '{}';
  st text := j ->> 'status';
  plural text;
  k text; lbl text; n int;
begin
  if st = 'committed' then
    foreach k in array array['holdingsAdded','holdingsUpdated','holdingsRemoved','txnsAdded','accountsCreated'] loop
      n := coalesce((s ->> k)::int, 0);
      continue when n = 0;
      lbl := case k when 'holdingsAdded' then 'holding% added' when 'holdingsUpdated' then 'holding% updated'
                    when 'holdingsRemoved' then 'holding% removed' when 'txnsAdded' then 'transaction% added'
                    else 'account% created' end;
      plural := case when n = 1 then '' else 's' end;
      parts := parts || (n || ' ' || replace(lbl, '%', plural));
    end loop;
    return 'Import committed: ' || name || ' — ' || coalesce(nullif(array_to_string(parts, ', '), ''), 'nothing new');
  elsif st = 'failed' then
    return 'Import failed: ' || name || coalesce(' — ' || left(nullif(j ->> 'error', ''), 120), '');
  elsif st = 'cancelled' then
    return 'Import cancelled: ' || name;
  elsif st = 'preview_ready' then
    return 'Import uploaded: ' || name || ' (waiting for review)';
  end if;
  return 'Import started: ' || name;
end $$;

-- Summary line for one audit row.
create or replace function public.audit_summary(ent text, act text, label text, ch jsonb, r jsonb) returns text
language plpgsql stable as $$
declare
  noun text := case ent
    when 'transaction' then 'transaction' when 'asset' then 'asset' when 'review_item' then 'review list item'
    when 'alert_rule' then 'alert rule' when 'notification_settings' then 'notification settings'
    when 'ai_prefs' then 'AI preferences' when 'telegram_link' then 'Telegram link'
    when 'broker_connection' then 'broker connection' when 'target_allocation' then 'target allocation'
    when 'saved_screen' then 'saved screen' else ent end;
  head text := upper(left(noun, 1)) || substr(noun, 2) || case when label <> '' then ' ' || label else '' end;
  parts text[] := '{}';
  k text; n int := 0; total int;
begin
  if act = 'create' then
    case ent
      when 'holding' then
        return format('Added holding %s: %s @ %s', label, public.audit_fmt('qty', r -> 'qty'), public.audit_fmt('avg_cost', r -> 'avg_cost'));
      when 'transaction' then
        if r ->> 'kind' = 'dividend' then
          return format('Added dividend %s: %s on %s', label, public.audit_fmt('amount', r -> 'amount'), to_char((r ->> 'txn_date')::date, 'DD Mon YYYY'));
        end if;
        return format('Added %s %s: %s%s on %s', upper(replace(r ->> 'kind', '_', ' ')), label, public.audit_fmt('qty', r -> 'qty'),
                      case when r -> 'price' is not null and jsonb_typeof(r -> 'price') <> 'null' then ' @ ' || public.audit_fmt('price', r -> 'price') else '' end,
                      to_char((r ->> 'txn_date')::date, 'DD Mon YYYY'));
      when 'review_item' then return format('Added %s to review list', label);
      when 'report' then return format('Requested report on %s', label);
      when 'import' then return public.audit_import_summary(r);
      when 'account' then return format('Created account %s (%s)', label, r ->> 'kind');
      when 'asset' then return format('Added asset %s: %s', label, public.audit_fmt('value', coalesce(r -> 'value', r -> 'invested')));
      else return 'Created ' || noun || case when label <> '' then ' ' || label else '' end;
    end case;
  elsif act = 'delete' then
    if ent = 'review_item' then return format('Removed %s from review list', label); end if;
    return 'Deleted ' || noun || case when label <> '' then ' ' || label else '' end;
  end if;

  -- update
  if ent = 'import' then return public.audit_import_summary(r); end if;
  if ent = 'telegram_link' then
    return case when ch -> 'telegram' ->> 1 = 'linked' then
                  case when ch -> 'telegram' ->> 0 = 'linked' then 'Telegram re-linked to another chat' else 'Telegram linked' end
                else 'Telegram unlinked' end;
  end if;
  if ent = 'report' and ch ? 'status' then
    return format('Report on %s %s', label, case when r ->> 'status' = 'done' then 'finished' else 'failed' end);
  end if;
  select count(*) into total from jsonb_object_keys(ch);
  for k in select jsonb_object_keys(ch) order by 1 loop
    n := n + 1;
    exit when n > 3;
    parts := parts || format('%s %s → %s', replace(k, '_', ' '), public.audit_fmt(k, ch -> k -> 0), public.audit_fmt(k, ch -> k -> 1));
  end loop;
  return head || ': ' || array_to_string(parts, ', ') || case when total > 3 then format(' (+%s more)', total - 3) else '' end;
end $$;

-- Writes one audit row. A create that follows a delete of the same key in the same transaction becomes an
-- update (or nothing, when the values came back unchanged).
create or replace function public.audit_write(uid uuid, ent text, eid text, act text, src text, label text, ch jsonb, r jsonb)
returns void
language plpgsql security definer set search_path = public as $$
declare
  txid bigint := pg_current_xact_id()::text::bigint;
  prev record;
  merged jsonb := '{}'::jsonb;
  k text;
begin
  if uid is null or (act = 'update' and ch = '{}'::jsonb) then return; end if;
  -- The user is being deleted (cascade): nothing to keep.
  if not exists (select 1 from public.app_user u where u.id = uid) then return; end if;

  if act = 'create' and eid is not null then
    select id, changes into prev from public.audit_log
    where user_id = uid and at = now() and tx_id = txid and entity = ent and entity_id = eid and action = 'delete'
    order by id desc limit 1;
    if found then
      for k in select x from (select jsonb_object_keys(prev.changes) x union select jsonb_object_keys(ch)) ks loop
        continue when coalesce(prev.changes -> k -> 0, 'null'::jsonb) = coalesce(ch -> k -> 1, 'null'::jsonb);
        merged := merged || jsonb_build_object(k, jsonb_build_array(prev.changes -> k -> 0, ch -> k -> 1));
      end loop;
      if merged = '{}'::jsonb then
        delete from public.audit_log where id = prev.id;
      else
        update public.audit_log set action = 'update', changes = merged,
          summary = public.audit_summary(ent, 'update', label, merged, r)
        where id = prev.id;
      end if;
      return;
    end if;
  end if;

  insert into public.audit_log (user_id, entity, entity_id, action, source, summary, changes, tx_id)
  values (uid, ent, eid, act, src, public.audit_summary(ent, act, label, ch, r), ch, txid);
end $$;

-- ---------- the trigger ----------

create or replace function public.audit_row() returns trigger
language plpgsql security definer set search_path = public as $$
declare
  tbl text := TG_TABLE_NAME;
  o jsonb;
  n jsonb;
  r jsonb;
  uid uuid;
  act text := case TG_OP when 'INSERT' then 'create' when 'UPDATE' then 'update' else 'delete' end;
  ign text[] := array['id', 'user_id', 'created_at', 'updated_at'];
  ent text;
  eid text;
  label text := '';
  src text;
  inferred text;
  ch jsonb;
  tg_old text; tg_new text;
begin
  if TG_OP <> 'INSERT' then o := to_jsonb(OLD); end if;
  if TG_OP <> 'DELETE' then n := to_jsonb(NEW); end if;
  r := coalesce(n, o);
  begin -- auditing must never block the user's write
    uid := (r ->> case when tbl = 'report' then 'created_by' else 'user_id' end)::uuid;
    if uid is null then return null; end if;
    eid := r ->> 'id';

    src := nullif(current_setting('app.audit_source', true), '');
    if src is not null and src not in ('web', 'telegram', 'broker_sync', 'import', 'job') then src := null; end if;
    inferred := nullif(current_setting('app.audit_source_inferred', true), '');

    case tbl
      when 'account' then
        ent := 'account'; label := '''' || (r ->> 'label') || '''';
      when 'holding' then
        ent := 'holding'; label := public.audit_security(r, true);
        ign := ign || array['as_of', 'invested'];
      when 'portfolio_txn' then
        ent := 'transaction'; label := public.audit_security(r, true);
        ign := ign || array['import_job_id', 'external_id'];
        inferred := coalesce(case r ->> 'source' when 'broker' then 'broker_sync' when 'csv' then 'import' when 'cas_pdf' then 'import'
                                                 when 'sip_generator' then 'job' when 'corporate_action' then 'job' end, inferred);
        if inferred is not null then perform set_config('app.audit_source_inferred', inferred, true); end if;
      when 'asset_manual' then
        ent := 'asset'; label := '''' || (r ->> 'label') || '''';
      when 'import_job' then
        ent := 'import';
        inferred := case when r ->> 'source' like 'broker_%' then 'broker_sync' else 'import' end;
        if act = 'update' then
          -- only the outcome matters, not uploaded → parsing → preview_ready
          if o ->> 'status' = n ->> 'status' or n ->> 'status' not in ('committed', 'failed', 'cancelled') then return null; end if;
          ch := jsonb_build_object('status', jsonb_build_array(o -> 'status', n -> 'status'));
          if n ->> 'status' = 'failed' and n ->> 'error' is not null then
            ch := ch || jsonb_build_object('error', jsonb_build_array(null, public.audit_clean(n -> 'error')));
          end if;
          if n ->> 'status' = 'committed' then
            -- rows written earlier in this commit (holdings, accounts) had no source yet
            update public.audit_log set source = coalesce(src, inferred)
            where user_id = uid and at = now() and tx_id = pg_current_xact_id()::text::bigint and source is null;
            perform set_config('app.audit_source_inferred', inferred, true);
          end if;
        else
          ign := ign || array['preview', 'summary', 'storage_path', 'error', 'status'];
        end if;
      when 'star' then
        ent := 'review_item'; label := public.audit_security(r, false);
      when 'alert_rule' then
        ent := 'alert_rule';
        label := replace(r ->> 'kind', '_', ' ') || coalesce(nullif(' · ' || public.audit_security(r, false), ' · '), '');
      when 'notification_channel' then
        ent := 'notification_settings'; eid := r ->> 'channel'; label := '(' || (r ->> 'channel') || ')';
        ign := ign || array['channel'];
        if TG_OP = 'INSERT' then
          -- a defaults row created on first visit is not a change; compare with the column defaults
          act := 'update';
          o := n || '{"enabled": true, "quiet_from": "22:30:00", "quiet_to": "07:30:00", "daily_cap": 20, "muted_until": null,
                     "critical_in_quiet": true, "morning_brief": true, "evening_brief": true, "routing": {},
                     "premarket": true, "news_picks": true}'::jsonb;
        elsif TG_OP = 'DELETE' then
          return null;
        end if;
      when 'broker_connection' then
        ent := 'broker_connection'; label := initcap(r ->> 'broker');
        ign := ign || array['token_expires_at', 'last_sync_at', 'last_error'];
      when 'report' then
        ent := 'report'; label := public.audit_security(r, false);
        if act = 'update' then
          if o ->> 'status' = n ->> 'status' or n ->> 'status' not in ('done', 'failed') then return null; end if;
          ch := jsonb_build_object('status', jsonb_build_array(o -> 'status', n -> 'status'));
        else
          ign := ign || array['content_md', 'score', 'model', 'cost_usd', 'finished_at', 'error', 'created_by', 'status', 'signal'];
        end if;
      when 'target_allocation' then
        ent := 'target_allocation'; eid := r ->> 'bucket'; label := r ->> 'bucket';
        ign := ign || array['bucket'];
      when 'saved_screen' then
        ent := 'saved_screen'; label := '''' || (r ->> 'name') || '''';
        ign := ign || array['last_match_ids', 'last_run_at'];
      when 'profile' then
        if TG_OP = 'DELETE' then return null; end if;
        if TG_OP = 'INSERT' then
          -- signup creates the row; only non-default settings are worth a line
          o := n || '{"analysis_prefs": {}, "telegram_chat_id": null, "telegram_linked_at": null}'::jsonb;
        end if;
        src := coalesce(src, inferred);
        -- Telegram link: never store the chat id, only linked / not linked
        tg_old := case when o ->> 'telegram_chat_id' is null then 'not linked' else 'linked' end;
        tg_new := case when n ->> 'telegram_chat_id' is null then 'not linked' else 'linked' end;
        if o -> 'telegram_chat_id' is distinct from n -> 'telegram_chat_id' then
          perform public.audit_write(uid, 'telegram_link', null, 'update', src, '',
                                     jsonb_build_object('telegram', jsonb_build_array(tg_old, tg_new)), n);
        end if;
        -- AI preferences: compared key by key, without the "analysis_prefs." prefix
        select coalesce(jsonb_object_agg(regexp_replace(e.key, '^analysis_prefs\.', ''), e.value), '{}'::jsonb) into ch
        from jsonb_each(public.audit_diff(jsonb_build_object('analysis_prefs', o -> 'analysis_prefs'),
                                          jsonb_build_object('analysis_prefs', n -> 'analysis_prefs'), '{}')) e;
        perform public.audit_write(uid, 'ai_prefs', null, 'update', src, '', ch, n);
        if TG_OP = 'UPDATE' then
          perform public.audit_write(uid, 'profile', null, 'update', src, '',
            public.audit_diff(o, n, ign || array['analysis_prefs', 'telegram_chat_id', 'telegram_linked_at']), n);
        end if;
        return null;
      else
        return null;
    end case;

    if ch is null then
      ch := public.audit_diff(case when act = 'create' then null else o end, case when act = 'delete' then null else n end, ign);
    end if;
    perform public.audit_write(uid, ent, eid, act, coalesce(src, inferred), label, ch, r);
  exception when others then
    raise warning 'audit_row(%): % (%)', tbl, sqlerrm, sqlstate;
  end;
  return null;
end $$;

do $$
declare
  t text;
begin
  foreach t in array array['account', 'holding', 'portfolio_txn', 'asset_manual', 'import_job', 'star', 'alert_rule',
                           'notification_channel', 'broker_connection', 'report', 'target_allocation', 'saved_screen',
                           'profile'] loop
    execute format('drop trigger if exists %I on public.%I', t || '_audit', t);
    execute format('create trigger %I after insert or update or delete on public.%I for each row execute function public.audit_row()',
                   t || '_audit', t);
  end loop;
end $$;

-- ---------- import history (real rows, not invented changes) ----------
-- The old "Recent imports" list on Add portfolio came from import_job; one line per existing job keeps it.
insert into public.audit_log (user_id, at, entity, entity_id, action, source, summary, changes, tx_id)
select j.user_id, j.created_at, 'import', j.id::text, 'create',
       case when j.source like 'broker_%' then 'broker_sync' else 'import' end,
       public.audit_import_summary(to_jsonb(j)),
       jsonb_build_object('source', jsonb_build_array(null, j.source), 'status', jsonb_build_array(null, j.status))
         || case when j.file_name is not null then jsonb_build_object('file_name', jsonb_build_array(null, j.file_name)) else '{}'::jsonb end,
       null
from public.import_job j
where not exists (select 1 from public.audit_log a where a.entity = 'import' and a.entity_id = j.id::text and a.user_id = j.user_id);
