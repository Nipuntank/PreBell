-- StockAgent — own authentication (see docs/auth.md)
--
-- Supabase Auth is no longer used. The Go API signs users in with email + password (argon2id),
-- keeps one user_session row per sign-in and hands the browser an HttpOnly cookie holding an
-- encrypted (JWE) short-lived JWT that names (user, session_id). Every request re-checks the row.
--
--   app_user      — the account (ids copied from auth.users so every existing user_id keeps working)
--   user_session  — one row per sign-in: 24 h hard life, 4 h inactivity, min_access_iat for single-use renewals
--   login_log     — every sign-in attempt, success or not
--   email_code    — 6-digit codes for sign-up and password reset (hashed, 15 min, 5 attempts)
--
-- Foreign keys from public tables to auth.users are re-pointed at app_user by
-- 20261201009990_repoint_user_fks.sql (numbered last so it also catches tables added in between).

create table if not exists public.app_user (
  id                 uuid primary key default gen_random_uuid(),
  email              text not null unique check (email = lower(email)),
  password_hash      text,                                   -- argon2id PHC string; null = must set one (signup/forgot flow)
  display_name       text,
  is_active          boolean not null default true,
  must_set_password  boolean not null default false,
  created_at         timestamptz not null default now(),
  updated_at         timestamptz not null default now(),
  last_login_at      timestamptz
);
comment on table public.app_user is 'StockAgent accounts (own auth; replaces auth.users).';

drop trigger if exists app_user_updated_at on public.app_user;
create trigger app_user_updated_at before update on public.app_user
  for each row execute function public.set_updated_at();

create table if not exists public.user_session (
  id               bigint generated always as identity primary key,
  user_id          uuid not null references public.app_user(id) on delete cascade,
  created_at       timestamptz not null default now(),
  expires_at       timestamptz not null,                     -- sign-in + 24 h; never extended
  min_access_iat   timestamptz not null default now(),       -- a token issued before this (to the minute) cannot be renewed
  last_invoked_at  timestamptz not null default now(),       -- touched at most once a minute; > 4 h old = revoked
  revoked          boolean not null default false,
  is_deleted       boolean not null default false,           -- logout
  ip               text,
  user_agent       text
);
create index if not exists user_session_user_idx on public.user_session (user_id);
create index if not exists user_session_last_invoked_idx on public.user_session (last_invoked_at);

create table if not exists public.login_log (
  id          bigint generated always as identity primary key,
  email       text not null,
  user_id     uuid references public.app_user(id) on delete set null,
  success     boolean not null,
  reason      text,                                          -- server-side only, never shown to the client
  ip          text,
  user_agent  text,
  created_at  timestamptz not null default now()
);
create index if not exists login_log_email_created_idx on public.login_log (email, created_at desc);

create table if not exists public.email_code (
  id           bigint generated always as identity primary key,
  email        text not null check (email = lower(email)),
  purpose      text not null check (purpose in ('signup','reset')),
  code_hash    text not null,                                -- HMAC-SHA256(SECRET_KEY, purpose|email|code), hex
  attempts     integer not null default 0,
  expires_at   timestamptz not null,
  consumed_at  timestamptz,
  created_at   timestamptz not null default now()
);
create index if not exists email_code_lookup_idx on public.email_code (email, purpose, created_at desc);

-- Existing Supabase users keep their ids (every per-user row points at them). They have no
-- password here: they finish "First time? Set up your account" or "Forgot password" once.
insert into public.app_user (id, email, display_name, must_set_password, created_at)
select u.id,
       coalesce(lower(u.email), u.id::text || '@no-email.invalid'),
       coalesce(p.display_name, u.raw_user_meta_data->>'name'),
       true,
       coalesce(u.created_at, now())
from auth.users u
left join public.profile p on p.user_id = u.id
on conflict do nothing;

-- Go now enforces the invite allowlist and creates the profile row.
drop trigger if exists enforce_invite_allowlist on auth.users;
drop trigger if exists create_profile_for_new_user on auth.users;
