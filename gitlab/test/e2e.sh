#!/usr/bin/env bash
# Runs the GitLab template's own job script, as a GitLab runner would, inside the job image
# (postgres:<major>) against the GitHub Action e2e fixtures (action/test/fixtures): a merge
# request adding the red migration, then one adding the green migration. GitLab is simulated
# by its CI_* variables and the template's input defaults; no GitLab instance, no token (the
# note is built but not posted).
# Usage: gitlab/test/e2e.sh LINUX_PGAIRLOCK_BINARY [PG_MAJOR]
# Needs docker and go (to extract the script from the template).
set -euo pipefail
root="$(cd "$(dirname "$0")/../.." && pwd)"
bin="$(cd "$(dirname "${1:?usage: e2e.sh LINUX_PGAIRLOCK_BINARY [PG_MAJOR]}")" && pwd)/$(basename "$1")"
pg="${2:-17}"
# Docker must be able to mount it (Colima or Docker Desktop share only some host paths).
tmp="$(mktemp -d "${PGAIRLOCK_E2E_TMP:-${TMPDIR:-/tmp}}/gitlab-e2e.XXXXXX")"
trap 'rm -rf "$tmp"' EXIT
fails=0
ok() { echo "ok   $1"; }
bad() { echo "FAIL $1"; fails=$((fails + 1)); }
expect() { if [[ "$2" == "$3" ]]; then ok "$1"; else bad "$1 (want '$2', got '$3')"; fi; }

(cd "$root" && go run ./gitlab/test/extract) > "$tmp/job-script.sh"

# run NAME FIXTURE: a merge request that adds the fixture migration; sets rc and out.
run() {
  local name="$1" fixture="$2" repo="$tmp/$1" template="${3:-pgairlock_golden}" command="${4:-}"
  mkdir -p "$repo/migrations"
  git -C "$repo" init -q -b main
  git -C "$repo" -c user.email=ci@example.com -c user.name=ci commit -q --allow-empty -m base
  local base
  base="$(git -C "$repo" rev-parse HEAD)"
  cp "$fixture" "$repo/migrations/"
  git -C "$repo" add migrations
  git -C "$repo" -c user.email=ci@example.com -c user.name=ci commit -q -m "add $(basename "$fixture")"
  set +e
  docker run --rm \
    -v "$repo:/builds/acme/shop" -v "$bin:/usr/local/bin/pgairlock:ro" -v "$tmp/job-script.sh:/pgairlock-job.sh:ro" \
    -w /builds/acme/shop --entrypoint "" \
    -e CI=true -e GITLAB_CI=true -e CI_PROJECT_DIR=/builds/acme/shop -e CI_PIPELINE_SOURCE=merge_request_event \
    -e CI_MERGE_REQUEST_DIFF_BASE_SHA="$base" -e CI_MERGE_REQUEST_IID=1 -e CI_PROJECT_ID=1 \
    -e CI_API_V4_URL=https://gitlab.example.com/api/v4 -e CI_JOB_URL=https://gitlab.example.com/acme/shop/-/jobs/1 \
    -e PGAIRLOCK_VERSION= -e PGAIRLOCK_BINARY_PATH=/usr/local/bin/pgairlock -e PGAIRLOCK_PG_VERSION="$pg" \
    -e 'PGAIRLOCK_MIGRATIONS=migrations/**/*.sql' -e PGAIRLOCK_FILES= -e PGAIRLOCK_FROM= -e PGAIRLOCK_DIR= \
    -e PGAIRLOCK_PENDING=all -e PGAIRLOCK_TOOL_VERSION= -e PGAIRLOCK_BUDGET= -e PGAIRLOCK_TEMPLATE="$template" \
    -e PGAIRLOCK_TEMPLATE_COMMAND="$command" -e PGAIRLOCK_LAB_ROWS=100000 -e PGAIRLOCK_FAIL_ON=red -e PGAIRLOCK_NOTE=true \
    -e PGAIRLOCK_OUT_DIR=/builds/acme/shop/pgairlock \
    "postgres:$pg" bash -c "bash /pgairlock-job.sh; rc=\$?; chown -R $(id -u):$(id -g) /builds/acme/shop; exit \$rc" \
    > "$tmp/$name.log" 2>&1
  rc=$?
  set -e
  out="$repo/pgairlock"
  echo "--- $name job log (exit $rc)"
  sed 's/^/  /' "$tmp/$name.log"
}

run red "$root/action/test/fixtures/red/V4__idx.sql"
expect "red: job fails" 1 "$rc"
expect "red: exit code recorded" 1 "$(cat "$out/exit-code" 2> /dev/null)"
expect "red: proof is red" red "$(jq -r .verdict "$out/proof-1.json" 2> /dev/null)"
expect "red: Code Quality report names PGA007 in the migration" "PGA007 migrations/V4__idx.sql critical" \
  "$(jq -r '.[0] | "\(.check_name) \(.location.path) \(.severity)"' "$out/gl-code-quality-report.json" 2> /dev/null)"
expect "red: note starts with the marker" "<!-- pgairlock-proof -->" "$(head -n 1 "$out/note.md" 2> /dev/null)"
expect "red: note says do not approve" 1 "$(grep -c 'RED: do not approve' "$out/note.md" 2> /dev/null)"
expect "red: note skipped without a token" 1 "$(grep -c 'PGAIRLOCK_GITLAB_TOKEN is not set' "$tmp/red.log")"
expect "red: the lab DSN (random password) is neither logged nor in the artifacts" 0 \
  "$(grep -rl 'postgres://postgres:' "$tmp/red.log" "$out" 2> /dev/null | wc -l | tr -d ' ')"

# The green merge request rehearses against a template built by template_command (psql reaches
# the lab without arguments), a copy of the demo template.
run green "$root/action/test/fixtures/green/V3__col.sql" myapp_tpl \
  "psql -q -c 'CREATE DATABASE myapp_tpl TEMPLATE pgairlock_golden' && psql -q -c 'ALTER DATABASE myapp_tpl IS_TEMPLATE true ALLOW_CONNECTIONS false'"
expect "green: job passes" 0 "$rc"
# (a rehearsal against a template that template_command did not build fails as an environment error)
expect "green: template_command ran" 1 "$(grep -c 'building the lab template' "$tmp/green.log")"
expect "green: proof is green" green "$(jq -r .verdict "$out/proof-1.json" 2> /dev/null)"
expect "green: empty Code Quality report" "[]" "$(jq -c . "$out/gl-code-quality-report.json" 2> /dev/null)"
expect "green: note says evidence holds" 1 "$(grep -c 'GREEN: evidence holds' "$out/note.md" 2> /dev/null)"

echo
if ((fails > 0)); then echo "$fails failure(s)"; exit 1; fi
echo "gitlab e2e passed"
