#!/usr/bin/env bash
# Keeps the Telegram webhook reachable: runs a Cloudflare quick tunnel to the local API, points the bot
# at it (PUBLIC_API_URL in api/.env + make telegram-setup), and starts a fresh tunnel whenever the
# public URL stops answering (quick tunnels can be dropped by Cloudflare at any time).
# Run: scripts/tunnel-watchdog.sh   (log: var/tunnel-watchdog.log, tunnel: var/tunnel.log)
set -u
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
LOG="$ROOT/var/tunnel.log"; WLOG="$ROOT/var/tunnel-watchdog.log"
mkdir -p "$ROOT/var"
say() { echo "$(date '+%F %T') $*" >> "$WLOG"; }
PID=""
cleanup() { [ -n "$PID" ] && kill "$PID" 2>/dev/null; exit 0; }
trap cleanup INT TERM

start_tunnel() {
  [ -n "$PID" ] && kill "$PID" 2>/dev/null && wait "$PID" 2>/dev/null
  pkill -f "cloudflared tunnel --no-autoupdate --url http://localhost:8080" 2>/dev/null
  : > "$LOG"
  cloudflared tunnel --no-autoupdate --url http://localhost:8080 >> "$LOG" 2>&1 &
  PID=$!
  URL=""
  for _ in $(seq 1 30); do
    URL=$(grep -o 'https://[a-z0-9-]*\.trycloudflare\.com' "$LOG" | head -1)
    [ -n "$URL" ] && grep -q "Registered tunnel connection" "$LOG" && break
    sleep 2
  done
  if [ -z "$URL" ]; then say "tunnel did not start"; return 1; fi
  sleep 5
  sed -i '' "s|^PUBLIC_API_URL=.*|PUBLIC_API_URL=$URL|" "$ROOT/api/.env"
  if (cd "$ROOT/api" && go run ./cmd/telegram-setup >/dev/null 2>&1); then say "tunnel up, webhook set: $URL"
  else say "tunnel up but webhook setup failed: $URL"; fi
}

start_tunnel
FAILS=0
while true; do
  sleep 60
  if ! curl -s -o /dev/null --max-time 5 http://localhost:8080/healthz; then
    FAILS=0; continue # the API itself is down: nothing the tunnel can fix
  fi
  code=$(curl -s -o /dev/null -w '%{http_code}' --max-time 15 "$URL/healthz")
  if [ "$code" = "200" ] && kill -0 "$PID" 2>/dev/null; then FAILS=0; continue; fi
  FAILS=$((FAILS+1)); say "tunnel check failed ($code), $FAILS in a row"
  if [ "$FAILS" -ge 2 ]; then say "restarting tunnel"; start_tunnel || sleep 30; FAILS=0; fi
done
