#!/bin/sh
# Prepares the local demo (docker-compose.yml, service `init`): the lab template and lab roles through
# `pgairlock lab init`, then the console state through `pgairlock admin`. Safe to re-run: objects that
# already exist are kept.
set -eu
: "${PGAIRLOCK_DATABASE_URL:?}" "${PGAIRLOCK_DEMO_PASSWORD:?set PGAIRLOCK_DEMO_PASSWORD}"
: "${PGAIRLOCK_LAB_DSN:?}" "${PGAIRLOCK_LAB_CONFIG:?}"

# The lab config (role passwords) and the lab live together: `docker compose down -v` removes both.
# --force rebuilds a template left behind by an interrupted first run.
if [ -f "$PGAIRLOCK_LAB_CONFIG" ]; then
  echo "lab exists ($PGAIRLOCK_LAB_CONFIG)"
else
  pgairlock lab init --force
fi

pgairlock admin migrate
pgairlock admin team create demo 2>/dev/null || echo "team demo exists"
for u in dev dba dba2; do
  printf '%s\n' "$PGAIRLOCK_DEMO_PASSWORD" | pgairlock admin user create "$u@demo.test" --password-stdin 2>/dev/null || echo "user $u exists"
done
pgairlock admin member add dev@demo.test demo --role developer
pgairlock admin member add dba@demo.test demo --role dba
pgairlock admin member add dba2@demo.test demo --role dba
pgairlock admin project create demo orders 2>/dev/null || echo "project demo/orders exists"
echo "add an environment to demo/orders in the console as a DBA (Environments) before approving"
echo "demo ready: http://127.0.0.1:8080/console/ (dev@demo.test, dba@demo.test, dba2@demo.test)"
