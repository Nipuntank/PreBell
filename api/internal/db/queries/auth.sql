-- Own authentication (internal/auth). See docs/auth.md.

-- name: AuthGetUserByEmail :one
select id, email, password_hash, display_name, is_active, must_set_password
from app_user where email = lower(@email::text);

-- name: AuthIsInvited :one
select exists(select 1 from invite_allowlist where email = lower(@email::text));

-- name: AuthClaimOrCreateUser :one
-- Creates the account, or claims one migrated from Supabase Auth (password_hash is null).
-- Returns no row when the email already has a password.
insert into app_user (email, password_hash, display_name, must_set_password)
values (lower(@email::text), @password_hash::text, @display_name::text, false)
on conflict (email) do update
  set password_hash     = excluded.password_hash,
      display_name      = coalesce(nullif(excluded.display_name, ''), app_user.display_name),
      must_set_password = false
  where app_user.password_hash is null
returning id, email, display_name;

-- name: AuthUpsertProfile :exec
insert into profile (user_id, display_name)
values (@user_id, nullif(@display_name::text, ''))
on conflict (user_id) do update
  set display_name = coalesce(nullif(excluded.display_name, ''), profile.display_name);

-- name: AuthSetPassword :exec
update app_user set password_hash = @password_hash::text, must_set_password = false where id = @id;

-- name: AuthTouchLastLogin :exec
update app_user set last_login_at = @now where id = @id;

-- name: AuthCreateSession :one
insert into user_session (user_id, created_at, expires_at, min_access_iat, last_invoked_at, ip, user_agent)
values (@user_id, @now, @expires_at, @now, @now, @ip, @user_agent)
returning id;

-- name: AuthGetSessionForReissue :one
select s.id, s.user_id, s.expires_at, s.min_access_iat, s.last_invoked_at, u.is_active
from user_session s
join app_user u on u.id = s.user_id
where s.id = @id and not s.revoked and not s.is_deleted and s.expires_at > @now;

-- name: AuthMarkReissued :execrows
update user_session set min_access_iat = @now, last_invoked_at = @now
where id = @id and not revoked and not is_deleted;

-- name: AuthValidateSession :one
-- THE per-request query: one round trip validates the user and the session together.
select u.id as user_id, u.email, u.display_name, s.id as session_id, s.last_invoked_at
from app_user u
join user_session s on s.user_id = u.id
where u.id = @user_id and s.id = @session_id
  and u.is_active and not s.revoked and not s.is_deleted and s.expires_at > @now;

-- name: AuthRevokeSession :exec
update user_session set revoked = true where id = @id;

-- name: AuthTouchSession :exec
update user_session set last_invoked_at = @now where id = @id;

-- name: AuthDeleteSession :exec
update user_session set is_deleted = true where id = @id and user_id = @user_id;

-- name: AuthRevokeUserSessions :exec
update user_session set revoked = true where user_id = @user_id and not revoked;

-- name: AuthInsertLoginLog :exec
insert into login_log (email, user_id, success, reason, ip, user_agent)
values (@email, @user_id, @success, @reason, @ip, @user_agent);

-- name: AuthInvalidateCodes :exec
update email_code set consumed_at = now()
where email = lower(@email::text) and purpose = @purpose and consumed_at is null;

-- name: AuthInsertCode :exec
insert into email_code (email, purpose, code_hash, expires_at)
values (lower(@email::text), @purpose, @code_hash, @expires_at);

-- name: AuthLatestCode :one
select id, code_hash, attempts, expires_at
from email_code
where email = lower(@email::text) and purpose = @purpose and consumed_at is null and expires_at > @now
order by created_at desc, id desc
limit 1;

-- name: AuthSpendCodeAttempt :one
-- Counts the attempt BEFORE the comparison; no row = the code is out of attempts.
update email_code set attempts = attempts + 1
where id = @id and attempts < @max_attempts::int and consumed_at is null
returning attempts;

-- name: AuthConsumeCode :execrows
update email_code set consumed_at = now() where id = @id and consumed_at is null;

-- name: AuthGetProfile :one
select user_id, display_name, risk_level, timezone from profile where user_id = @user_id;
