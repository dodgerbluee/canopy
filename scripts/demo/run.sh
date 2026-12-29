#!/usr/bin/env bash
# make demo: Canopy with a simulated garden, WH51 probes and model.
# Own database (canopy_demo) and storage (.artifacts/demo). Ctrl-C stops it;
# `make demo-reset` deletes the demo data. The forecast comes from Open-Meteo.
set -euo pipefail
cd "$(dirname "$0")/../.."
PG=${PG_NAME:-canopy-pg}
WEB=${DEMO_PORT:-4310} API=${DEMO_API_PORT:-8310} HOME_PORT=${DEMO_HOME_PORT:-8097}
export DATABASE_URL="postgres://postgres:devpw@localhost:55432/canopy_demo?sslmode=disable"
export CANOPY_ENV=dev CANOPY_ADDR=":$API" CANOPY_LOG_LEVEL=warn CANOPY_MEDIA_BACKEND=docker
export CANOPY_STORAGE_ROOT="$PWD/.artifacts/demo/storage" CANOPY_PUBLIC_URL="http://localhost:$WEB"
mkdir -p .artifacts/demo/storage
docker exec "$PG" psql -U postgres -tAc "SELECT 1 FROM pg_database WHERE datname='canopy_demo'" | grep -q 1 ||
  docker exec "$PG" createdb -U postgres canopy_demo
for c in api worker admin migrate; do (cd server && go build -o "../.artifacts/demo/$c" "./cmd/$c"); done
.artifacts/demo/migrate up
printf %s demo-garden > .artifacts/demo/password && chmod 600 .artifacts/demo/password
.artifacts/demo/admin owner create --password-file .artifacts/demo/password >/dev/null 2>&1 || true
pids=()
trap 'kill "${pids[@]}" 2>/dev/null || true' EXIT INT TERM
PORT=$HOME_PORT node scripts/demo/fake-home.mjs > .artifacts/demo/home.log 2>&1 & pids+=($!)
.artifacts/demo/api > .artifacts/demo/api.log 2>&1 & pids+=($!)
.artifacts/demo/worker > .artifacts/demo/worker.log 2>&1 & pids+=($!)
PORT=$WEB API_TARGET="http://127.0.0.1:$API" node scripts/serve-dist.mjs web/dist/web/browser > .artifacts/demo/web.log 2>&1 & pids+=($!)
for _ in $(seq 1 60); do curl -fsS "http://127.0.0.1:$API/readyz" >/dev/null 2>&1 && break; sleep 0.5; done
DEMO_URL="http://localhost:$WEB" DEMO_HOME="http://127.0.0.1:$HOME_PORT" node scripts/demo/seed.mjs
echo "Demo: http://localhost:$WEB  password: demo-garden  (Ctrl-C to stop)"
wait
