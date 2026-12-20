# PreBell — local dev commands
SUPABASE := npx --yes supabase@3.4.0
DB_URL   := postgresql://postgres:postgres@127.0.0.1:54322/postgres
PSQL     := docker exec -i supabase_db_stockagent psql -U postgres -v ON_ERROR_STOP=1

.PHONY: db-up db-down db-reset db-status sqlc api web jobs tick invite test test-api test-jobs test-web build telegram-setup

db-up:        ## start local Supabase (Postgres, Auth, Storage, Mailpit)
	$(SUPABASE) start
db-down:
	$(SUPABASE) stop
db-reset:     ## drop + re-apply all migrations in supabase/migrations (+ seed.sql)
	$(SUPABASE) db reset
db-status:
	$(SUPABASE) status

sqlc:         ## regenerate Go DB code after changing migrations or api/internal/db/queries
	cd api && sqlc generate

api:          ## run Go API on :8080
	cd api && go run ./cmd/server

web:          ## run Angular on :4200
	cd web && npx ng serve

jobs:         ## list Python jobs; run one with: make job J=<name>
	cd jobs && uv run prebelljobs --list
job:
	cd jobs && uv run prebelljobs $(J)

tick:         ## simulate Cloud Scheduler: one /cron/tick
	curl -s -X POST -H "X-Cron-Secret: local-dev-cron-secret" http://localhost:8080/cron/tick; echo

telegram-setup: ## register bot commands + webhook (skips without TELEGRAM_BOT_TOKEN; docs/telegram.md)
	cd api && go run ./cmd/telegram-setup

invite:       ## allow an email to sign up: make invite EMAIL=me@example.com
	echo "insert into invite_allowlist(email) values (lower('$(EMAIL)')) on conflict do nothing;" | $(PSQL)

test: test-api test-jobs test-web
test-api:
	cd api && go vet ./... && go test ./...
test-jobs:
	cd jobs && uv run ruff check . && uv run pytest -q
test-web:
	cd web && npx ng build --configuration development && npx ng test --watch=false --browsers=ChromeHeadless

build:
	cd api && go build ./... && cd ../web && npx ng build
