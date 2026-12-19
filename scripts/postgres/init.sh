#!/usr/bin/env bash
# Create this project's role + database on the host-shared Postgres.
set -euo pipefail

container="${LGW_PG_CONTAINER:-postgres}"
root="${LGW_PG_ROOT_USER:-postgres}"
sql_dir="$(cd "$(dirname "$0")" && pwd)"

if ! docker inspect -f '{{.State.Running}}' "$container" 2>/dev/null | grep -q true; then
  echo "postgres container '$container' is not running" >&2
  echo "start host infra first: cd ~/infra && docker compose up -d" >&2
  exit 1
fi

docker exec -i "$container" psql -U "$root" -v ON_ERROR_STOP=1 <"$sql_dir/init.sql"

exists="$(docker exec "$container" psql -U "$root" -tAc "SELECT 1 FROM pg_database WHERE datname='long_gateway'")"
if [ "$exists" != "1" ]; then
  docker exec "$container" psql -U "$root" -v ON_ERROR_STOP=1 -c "CREATE DATABASE long_gateway OWNER long_gateway"
fi

docker exec "$container" psql -U "$root" -d long_gateway -v ON_ERROR_STOP=1 -c "GRANT ALL ON SCHEMA public TO long_gateway"

echo "ok: database long_gateway owner long_gateway"
