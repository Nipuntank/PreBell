-- Minimal stubs of Supabase-managed schemas so sqlc can parse our migrations.
-- Not applied to any database. (auth.users is only read once, by the own-auth migration that
-- copies its rows into public.app_user; Go code never queries it.)
create schema if not exists auth;
create table auth.users (
  id uuid primary key,
  email text,
  raw_user_meta_data jsonb,
  created_at timestamptz
);
create function auth.uid() returns uuid language sql as $$ select null::uuid $$;
