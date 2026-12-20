-- StockAgent — move every per-user foreign key from auth.users to public.app_user, and close the
-- browser's direct path into the database.
--
-- Numbered late on purpose: on a fresh database it runs after every feature migration with a
-- lower number, so a table that still says "references auth.users(id)" is re-pointed here too.
-- Idempotent: a second run finds nothing left to move and no policy left to drop.
--
-- New migrations should reference public.app_user(id) directly and add NO RLS policies: the
-- browser never talks to Supabase any more; only the Go API / Python jobs (DB owner) read and write.

-- Accounts created in auth.users after 20261201000900 ran (e.g. on a long-lived dev database)
-- must exist in app_user before their rows can point at it.
insert into public.app_user (id, email, must_set_password, created_at)
select u.id, coalesce(lower(u.email), u.id::text || '@no-email.invalid'), true, coalesce(u.created_at, now())
from auth.users u
on conflict do nothing;

do $$
declare
  r     record;
  cols  text;
  del   text;
  upd   text;
begin
  for r in
    select c.oid, c.conname, c.conrelid, c.conrelid::regclass as tbl, c.conkey,
           c.confdeltype, c.confupdtype, c.condeferrable, c.condeferred
    from pg_constraint c
    join pg_class t      on t.oid = c.conrelid
    join pg_namespace n  on n.oid = t.relnamespace
    where c.contype = 'f'
      and c.confrelid = 'auth.users'::regclass
      and n.nspname = 'public'
  loop
    select string_agg(quote_ident(a.attname), ', ' order by k.ord)
      into cols
    from unnest(r.conkey) with ordinality as k(attnum, ord)
    join pg_attribute a on a.attrelid = r.conrelid and a.attnum = k.attnum;

    del := case r.confdeltype when 'c' then 'cascade' when 'n' then 'set null' when 'd' then 'set default'
                              when 'r' then 'restrict' else 'no action' end;
    upd := case r.confupdtype when 'c' then 'cascade' when 'n' then 'set null' when 'd' then 'set default'
                              when 'r' then 'restrict' else 'no action' end;

    execute format('alter table %s drop constraint %I', r.tbl, r.conname);
    execute format('alter table %s add constraint %I foreign key (%s) references public.app_user(id) on delete %s on update %s%s',
                   r.tbl, r.conname, cols, del, upd,
                   case when r.condeferrable then ' deferrable' || case when r.condeferred then ' initially deferred' else '' end
                        else '' end);
    raise notice 'repointed %.% (%) -> public.app_user(id) on delete %', r.tbl, r.conname, cols, del;
  end loop;
end $$;

-- No RLS policy survives in public; RLS stays ENABLED (with no policies) on every public table, so
-- the anon / authenticated roles can read and write nothing. The DB owner (Go API, Python jobs)
-- bypasses RLS and still filters every per-user query by user_id.
do $$
declare
  r record;
begin
  for r in select schemaname, tablename, policyname from pg_policies where schemaname = 'public' loop
    execute format('drop policy if exists %I on %I.%I', r.policyname, r.schemaname, r.tablename);
  end loop;

  for r in
    select c.relname
    from pg_class c join pg_namespace n on n.oid = c.relnamespace
    where n.nspname = 'public' and c.relkind in ('r', 'p')
  loop
    execute format('alter table public.%I enable row level security', r.relname);
  end loop;

  -- Views (and anything RLS cannot cover) are closed by privilege instead.
  execute 'revoke all on all tables in schema public from anon, authenticated';
end $$;
