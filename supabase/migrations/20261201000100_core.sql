-- StockAgent — core: helpers, users, ops
-- Conventions:
--   * Money / quantities: NUMERIC (exact). Dates: DATE. Instants: TIMESTAMPTZ.
--   * Enums are TEXT + CHECK (easy to extend, sqlc-friendly).
--   * Per-user tables have user_id -> auth.users and RLS "own rows only".
--   * Shared market tables: RLS on, authenticated users read-only; writes come
--     from the Go service / Python jobs, which connect as the DB owner (bypass RLS).

create extension if not exists pg_trgm;   -- fuzzy instrument / news title search

-- updated_at trigger helper -------------------------------------------------
create or replace function public.set_updated_at() returns trigger
language plpgsql as $$
begin
  new.updated_at := now();
  return new;
end $$;

-- Invite-only sign-up -------------------------------------------------------
create table public.invite_allowlist (
  email       text primary key check (email = lower(email)),
  note        text,
  created_at  timestamptz not null default now()
);
comment on table public.invite_allowlist is 'Only these emails may sign up (Phase 1: me + family).';

create or replace function public.enforce_invite_allowlist() returns trigger
language plpgsql security definer set search_path = public as $$
begin
  if new.email is null
     or not exists (select 1 from public.invite_allowlist a where a.email = lower(new.email)) then
    raise exception 'Sign-up is invite-only' using errcode = 'P0001';
  end if;
  return new;
end $$;

create trigger enforce_invite_allowlist
  before insert on auth.users
  for each row execute function public.enforce_invite_allowlist();

-- Profile (one per user) ----------------------------------------------------
create table public.profile (
  user_id             uuid primary key references auth.users(id) on delete cascade,
  display_name        text,
  risk_level          text not null default 'moderate'
                        check (risk_level in ('conservative','moderate','aggressive')),
  telegram_chat_id    bigint unique,
  telegram_linked_at  timestamptz,
  consent_at          timestamptz,            -- DPDP consent at sign-up
  timezone            text not null default 'Asia/Kolkata',
  created_at          timestamptz not null default now(),
  updated_at          timestamptz not null default now()
);
create trigger profile_updated_at before update on public.profile
  for each row execute function public.set_updated_at();

create or replace function public.create_profile_for_new_user() returns trigger
language plpgsql security definer set search_path = public as $$
begin
  insert into public.profile (user_id, display_name)
  values (new.id, coalesce(new.raw_user_meta_data->>'name', split_part(new.email, '@', 1)))
  on conflict (user_id) do nothing;
  return new;
end $$;

create trigger create_profile_for_new_user
  after insert on auth.users
  for each row execute function public.create_profile_for_new_user();

-- Ops: job runs + raw files -------------------------------------------------
create table public.job_run (
  id           bigint generated always as identity primary key,
  job_name     text not null,
  runner       text not null check (runner in ('go','python')),
  started_at   timestamptz not null default now(),
  finished_at  timestamptz,
  status       text not null default 'running'
                 check (status in ('running','ok','failed','skipped')),
  rows_written integer,
  detail       jsonb,
  error        text
);
create index job_run_name_started_idx on public.job_run (job_name, started_at desc);

create table public.raw_blob (
  id            bigint generated always as identity primary key,
  source        text not null,                 -- 'nse_bhavcopy', 'amfi_nav', 'ibja', ...
  for_date      date,
  fetched_at    timestamptz not null default now(),
  storage_path  text not null,                 -- R2 / local path
  bytes         bigint,
  sha256        text,
  unique (source, for_date, sha256)
);
