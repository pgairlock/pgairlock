#!/usr/bin/env bash
# Starts a throwaway Postgres inside the job container, listening on 127.0.0.1 only: the lab.
# The lab endpoint guard accepts only 127.0.0.1/localhost on the lab port. A GitLab service is
# reached by its hostname (postgres) with the Docker executor, which the guard refuses, so the
# lab runs in the job's own network namespace instead (the job image is postgres:<pg_version>).
# Inputs (env): PGAIRLOCK_LAB_PORT, PGAIRLOCK_LAB_PASSWORD, PGAIRLOCK_WORK_DIR.
set -euo pipefail

port="${PGAIRLOCK_LAB_PORT:?PGAIRLOCK_LAB_PORT is required}"
password="${PGAIRLOCK_LAB_PASSWORD:?PGAIRLOCK_LAB_PASSWORD is required}"
work="${PGAIRLOCK_WORK_DIR:?PGAIRLOCK_WORK_DIR is required}"
data="$work/pgdata"

for t in initdb pg_ctl; do
  if ! command -v "$t" > /dev/null; then
    echo "pgairlock: $t not found; use a postgres image (postgres:<major>) as the job image" >&2
    exit 1
  fi
done

as_pg=()
if [[ "$(id -u)" == 0 ]]; then
  # Postgres refuses to run as root: drop to the image's postgres user.
  if command -v gosu > /dev/null; then as_pg=(gosu postgres)
  elif command -v su-exec > /dev/null; then as_pg=(su-exec postgres)
  else echo "pgairlock: running as root without gosu or su-exec; cannot start Postgres" >&2; exit 1
  fi
fi

mkdir -p "$data"
pwfile="$work/pgpass.init"
( umask 077; printf '%s\n' "$password" > "$pwfile" )
if (( ${#as_pg[@]} > 0 )); then chown -R postgres "$work"; fi

"${as_pg[@]+"${as_pg[@]}"}" initdb -D "$data" -U postgres --auth-local=trust --auth-host=scram-sha-256 \
  --pwfile="$pwfile" > "$work/initdb.log" 2>&1 || { cat "$work/initdb.log" >&2; exit 1; }
rm -f "$pwfile"
"${as_pg[@]+"${as_pg[@]}"}" pg_ctl -D "$data" -w -t 60 -l "$work/postgres.log" \
  -o "-c listen_addresses=127.0.0.1 -c port=$port -c unix_socket_directories=$work" start > /dev/null ||
  { cat "$work/postgres.log" >&2; exit 1; }
echo "pgairlock: lab Postgres on 127.0.0.1:$port"
