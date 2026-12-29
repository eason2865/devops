#!/usr/bin/env bash
# Disposable, loopback-only development environment. Never uses an existing database.
set -euo pipefail
cd "$(dirname "$0")"
mode=${1:-demo}
case "$mode" in demo|verify) ;; *) echo 'usage: ./local.sh [demo|verify]' >&2; exit 2;; esac
work=$(mktemp -d)
cleanup() {
  trap - EXIT INT TERM
  for pid in "${ui:-}" "${server:-}"; do
    if [[ -n "$pid" ]]; then kill "$pid" 2>/dev/null || :; wait "$pid" 2>/dev/null || :; fi
  done
  if [[ -n "${db:-}" ]]; then docker stop "$db" >/dev/null || :; fi
  for binary in "$work/demo" "$work/probe"; do if [[ -f "$binary" ]]; then unlink "$binary"; fi; done
  rmdir "$work"
}
db='' ui='' server=''
trap cleanup EXIT
trap 'exit 130' INT TERM
go build -o "$work/demo" .
go build -o "$work/probe" ./cmd/probe
(cd web && pnpm install --frozen-lockfile)
if [[ "$mode" == verify ]]; then
  go vet ./...
  (cd web && pnpm test && pnpm build)
  if grep -Eq 'dev/(accounts|login)' web/dist/assets/*.js; then
    echo "Development login in production bundle" >&2
    exit 1
  fi
  (cd checks && pnpm install --frozen-lockfile)
fi
secret=$(openssl rand -hex 20)
db=$(POSTGRES_PASSWORD="$secret" docker run --rm -d -p 127.0.0.1::5432 -e POSTGRES_PASSWORD postgres@sha256:cf78e76683b9ca8c5733cbbdce6c9262b45b6767934dd0a95e671f9a0fc20685)
address=$(docker port "$db" 5432/tcp)
url="postgres://postgres:$secret@$address/postgres?sslmode=disable"
for ((i=0;i<60;i++)); do
  if docker exec "$db" pg_isready -h 127.0.0.1 -U postgres >/dev/null; then break; fi
  sleep 0.5
done
if [[ "$mode" == verify ]]; then TEST_DATABASE_URL="$url" go test -race -count=2 ./...; fi
LOCAL_DEMO=1 DATABASE_URL="$url" "$work/demo" &
server=$!
for ((i=0;i<60;i++)); do
  kill -0 "$server"
  if "$work/probe" >/dev/null 2>&1; then break; fi
  sleep 0.25
done
"$work/probe"
(cd web && exec node node_modules/vite/bin/vite.js --host 127.0.0.1 --port 5173 --strictPort) &
ui=$!
for ((i=0;i<60;i++)); do
  kill -0 "$ui"
  if curl -fsS http://127.0.0.1:5173/api/dev/accounts >/dev/null 2>&1; then break; fi
  sleep 0.25
done
kill -0 "$ui" "$server"
curl -fsS http://127.0.0.1:5173/api/dev/accounts >/dev/null
if [[ "$mode" == verify ]]; then
  (cd checks && pnpm test)
else
  echo "Open http://127.0.0.1:5173/ · Ctrl+C stops the demo and removes its temporary database"
  while kill -0 "$ui" && kill -0 "$server"; do sleep 2; done
  exit 1
fi
