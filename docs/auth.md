# PreBell authentication

PreBell signs users in itself, in the Go API. It is single-tenant: no
tenants, no centres, no acting / support sessions. Supabase is only Postgres (and Storage) now; Supabase Auth,
email OTP, JWKS and `Authorization: Bearer` are gone.

## The design in one paragraph

Signing in inserts one `user_session` row and sets one HttpOnly cookie, `access_token`. The cookie
holds a **JWE** (compact, `dir` + `A256GCM`, key `JWE_KEY`) wrapping a **JWT** (HS256, key
`SECRET_KEY`) whose claims name the user and the session row. Every request decrypts and verifies
it, renews it inline if its only fault is that it expired, then runs **one SQL query** joining
`app_user` and `user_session` to confirm that the user is active and the session is live. The
browser never sees the token, and JavaScript cannot read it.

## Clocks

| Clock | Value | Where | Effect |
|---|---|---|---|
| Access token (JWT `exp`) | **12 h** | `AccessTokenTTL` | When it expires, the next request renews it inline on the same response, provided the session is still valid. |
| Cookie `Max-Age` | **24 h** (86400 s) | `CookieMaxAge` | Set again on every renewal. |
| Session row `expires_at` | **24 h from sign-in, never extended** | `SessionTTL` | After this, the user must sign in again however active they have been. |
| Inactivity | **4 h** without a request | `InactivityLimit` | The row is revoked and the request gets 401. |
| `last_invoked_at` touch | at most **once a minute** | `TouchInterval` | Keeps the inactivity check accurate to the minute without writing on every request. |
| Email code | **15 min**, **5 attempts** | `CodeTTL`, `CodeMaxAttempts` | Requesting a new code invalidates the previous one. |

## Endpoints

All `/auth/*` routes live outside the `/api` auth group. The token never appears in a response body.

| Method + path | Body | Answer |
|---|---|---|
| `POST /auth/login` | `{email, password}` | 200 `{user}` + `Set-Cookie`. 401 `Invalid email or password.` (same text for an unknown email, a wrong password, no password set yet, or an inactive user). 429 when rate-limited. Every attempt is written to `login_log`. |
| `POST /auth/signup/request-code` | `{email}` | Always 200 `{ok, message}`. A code is emailed only if the email is in `invite_allowlist` and has no password yet. |
| `POST /auth/signup/complete` | `{email, code, password, name}` | 200 `{user}` + `Set-Cookie`. Creates `app_user` + `profile`, or claims an account migrated from Supabase. 400 `Invalid or expired code.` |
| `POST /auth/password/forgot` | `{email}` | Always 200 `{ok, message}`. A code is emailed only if the account exists and is active. |
| `POST /auth/password/reset` | `{email, code, password}` | 200 `{ok, message}`. Sets the password, **revokes every session of the user**, and clears the cookie. The user then signs in again. |
| `GET /auth/authenticate` | – | The boot check. It runs the same validation and renewal as the middleware. 200 `{user, profile}`, 401, or 503. |
| `POST /auth/refresh` | – | Same as `authenticate` (kept as an alias). |
| `POST /auth/logout` | – | Soft-deletes the row (`is_deleted=true`) and clears the cookie (`Max-Age=0`). Always 200, and an expired token is accepted. |
| `GET /api/*` | – | The middleware puts `auth.User{ID, Email, DisplayName, SessionID}` on the context. 401 `{error}` / 503 `{error}`. |

Other rules:

- Passwords are at least 10 characters.
- Rate limits are kept in memory, keyed by action + IP + email, over a 15-minute window: login 10, code sends 5, code checks 10.
- A state-changing request whose `Origin` is not in `CORS_ORIGINS` gets 403. This is the CSRF guard for prod, where the cookie is `SameSite=None`.

### Go API that other code uses

```go
u := auth.FromContext(r.Context()) // *auth.User; every per-user query MUST use u.ID (uuid.UUID)
```

`modules.Deps.Auth` is an `*auth.Service`. The auth module (`internal/modules/auth`) mounts `d.Auth.Mount(r)`
for `/auth/*`; the server shell (`httpapi.Server.Routes()`) puts `r.Use(d.Auth.Middleware)` on `/api`.

## Database

The migrations below add these tables. All other tables are unchanged.

- `20261201000900_own_auth.sql` creates:
  - `app_user` (same uuid ids as the old `auth.users`; `password_hash` is null for migrated users);
  - `user_session`;
  - `login_log`;
  - `email_code` (`purpose` is `signup` or `reset`; the code is stored as an HMAC).

  It also drops the `enforce_invite_allowlist` and `create_profile_for_new_user` triggers on `auth.users`. Go now does both.
- `20261201009990_repoint_user_fks.sql` re-creates every foreign key in `public` that pointed at `auth.users(id)` so it points at `public.app_user(id)`, with the same `ON DELETE` action. It then drops every RLS policy in `public`, keeps RLS **enabled with no policies** on every public table, and revokes table grants from `anon`/`authenticated`. It is idempotent.

**For new migrations:** reference `public.app_user(id)` and add **no** RLS policies. The browser
never queries Supabase; only the DB owner (Go API, Python jobs) reads and writes.

## Environment (`api/.env`)

| Var | Required | Notes |
|---|---|---|
| `SECRET_KEY` | yes | HS256 key, at least 32 bytes. `openssl rand -hex 32` |
| `JWE_KEY` | yes | Exactly 64 hex characters (32 bytes). `openssl rand -hex 32` |
| `COOKIE_DOMAIN` | prod | For example `.example.com`. Required when `APP_ENV=prod`, or the server will not start. Leave it empty locally (host-only cookie). |
| `CORS_ORIGINS` | yes | Explicit origins. `*` is refused because the cookie is sent with credentials. |
| `SMTP_HOST`, `SMTP_PORT` (587 STARTTLS / 465 TLS), `SMTP_USER`, `SMTP_PASS`, `SMTP_FROM` | outside local | Setting `SMTP_HOST` selects SMTP. A non-local env without it refuses to start. |
| `MAILPIT_URL` | local | Default `http://127.0.0.1:54324`. Used when `SMTP_HOST` is empty. If Mailpit cannot be reached, the message (including the code) is written to the API log, in local mode only. |

`SUPABASE_URL` is no longer required.

**Prod hosting:** the web app and the API must share a registrable domain (for example `app.example.com` and
`api.example.com`, with `COOKIE_DOMAIN=.example.com`). Otherwise browsers treat the cookie as
third-party and drop it. A `*.pages.dev` web app calling a `*.run.app` API will not work.

## First account locally

1. Allow the email: `make invite EMAIL=you@example.com`.
2. Open http://localhost:4200/signup and enter the email.
3. Read the code in Mailpit at http://127.0.0.1:54324.
4. Enter the code, your name and a password.

Users copied from Supabase Auth have no password. They use "First time? Set up your account" (or
"Forgot password") once.

Local test accounts (already set up): `dev-tester@example.com`, `dev-tester2@example.com` and
`dev-tester3@example.com`, all with password **`dev-tester-pass-1`**.

## curl recipe (cookie-based)

```bash
API=http://localhost:8080          # your own port (e.g. 8081 / 8082 / 8083)
JAR=$(mktemp -d)/cookies.txt

# sign in: the cookie lands in $JAR (no token in the body)
curl -s -c "$JAR" -X POST "$API/auth/login" \
  -H 'Content-Type: application/json' \
  -d '{"email":"dev-tester@example.com","password":"dev-tester-pass-1"}'

# call the API with the cookie (-b sends it; -c keeps a renewed one)
curl -s -b "$JAR" -c "$JAR" "$API/api/me"
curl -s -b "$JAR" -c "$JAR" -X POST "$API/api/..." -H 'Content-Type: application/json' -d '{...}'

# who am I (boot check)
curl -s -b "$JAR" -c "$JAR" "$API/auth/authenticate"

# sign out
curl -s -b "$JAR" -c "$JAR" -X POST "$API/auth/logout"
```

Notes:

- Always pass **both** `-b` and `-c`, so that a token renewed after 12 h is kept.
- Do not send an `Origin` header unless it is one of `CORS_ORIGINS`.
- Signing in 10 times within 15 minutes for the same email and IP gets 429. Reuse the jar instead of signing in for every call.

Reading an emailed code from Mailpit (sign-up / reset):

```bash
ID=$(curl -s "http://127.0.0.1:54324/api/v1/search?query=to:dev-tester@example.com" \
     | python3 -c 'import sys,json;print(json.load(sys.stdin)["messages"][0]["ID"])')
curl -s "http://127.0.0.1:54324/api/v1/message/$ID" \
     | python3 -c 'import sys,json,re;print(re.search(r"\b(\d{6})\b",json.load(sys.stdin)["Text"]).group(1))'
```

In a Go handler test, skip the cookie and put a user on the context:

```go
req = req.WithContext(auth.WithUser(req.Context(), &auth.User{ID: uid, Email: "dev-tester@example.com"}))
```

## Tests

- `cd api && go test ./internal/auth/` runs the unit tests with a fake store and a fake clock. They cover:
  - the JWE round trip;
  - refusal of tampered tokens and tokens made with another key or secret;
  - refusal of tokens that are not yet valid, use `alg=none` or RS256, or have the wrong `token_type`;
  - renewal of an expired token, after which the older copy is refused;
  - no renewal past the 24 h session;
  - inactivity over 4 h → 401 and a revoked row;
  - at most one touch a minute;
  - DB error → 503 with no DB text and no cookie change;
  - argon2id;
  - the code attempt limit;
  - key and cookie configuration;
  - the Origin guard;
  - the rate limiter.
- `PREBELL_PG_TEST=postgresql://postgres:postgres@127.0.0.1:54322/postgres go test -run TestPGStore ./internal/auth/`
  runs the same session rules against real Postgres. It uses `dev-tester3`.
