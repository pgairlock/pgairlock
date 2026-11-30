#!/usr/bin/env bash
# Records docs/assets/demo.gif and docs/assets/demo.mp4 from docs/demo/demo.tape.
# Needs Docker. Starts a separate lab Postgres (container pgairlock-demo-lab, 127.0.0.1:55433),
# builds the 5M-row template and the lab roles, then runs VHS in a container that shares the
# lab container's network namespace, so pgairlock connects to the lab on 127.0.0.1:5432.
# Usage: docs/demo/record.sh            (keeps the lab container for reruns)
#        DEMO_ROWS=5000000 docs/demo/record.sh
#        docs/demo/record.sh lint-diff  (docs/assets/lint-diff.gif from lint-diff.tape; no database,
#                                        VHS runs with --network none)
set -euo pipefail
root="$(cd "$(dirname "$0")/../.." && pwd)"
lab=pgairlock-demo-lab
rows="${DEMO_ROWS:-5000000}"
vhs_image="${VHS_IMAGE:-ghcr.io/charmbracelet/vhs:v0.12.1}"
bin="$root/docs/demo/.bin"
mkdir -p "$bin" "$root/docs/assets"

arch="$(docker version --format '{{.Server.Arch}}')"
echo "record: building pgairlock for linux/$arch"
(cd "$root" && CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -trimpath -o "$bin/pgairlock" ./cmd/pgairlock)

if [ "${1:-}" = "lint-diff" ]; then
  echo "record: running VHS (lint-diff, no network)"
  docker run --rm --network none \
    -v "$root:/work" -w /work \
    -e PATH="/work/docs/demo/.bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin" \
    "$vhs_image" docs/demo/lint-diff.tape
  ls -la "$root/docs/assets/lint-diff.gif"
  exit 0
fi

(cd "$root" && go build -o "$bin/pgairlock-host" ./cmd/pgairlock)

if ! docker inspect "$lab" > /dev/null 2>&1; then
  docker run -d --name "$lab" -p 127.0.0.1:55433:5432 -e POSTGRES_PASSWORD=lab postgres:17 \
    -c log_lock_waits=on -c deadlock_timeout=10ms > /dev/null
fi
until docker exec "$lab" pg_isready -U postgres > /dev/null 2>&1; do sleep 1; done

echo "record: lab template ($rows rows) and roles"
PGAIRLOCK_LAB_PORT=55433 PGAIRLOCK_LAB_DSN='postgres://postgres:lab@127.0.0.1:55433/postgres?sslmode=disable' \
  "$bin/pgairlock-host" lab init --rows "$rows" --lab-config "$bin/lab.json" ||
  echo "record: keeping the existing template (lab init refused to rebuild it)"

echo "record: running VHS"
docker run --rm --network "container:$lab" \
  -v "$root:/work" -w /work \
  -e PATH="/work/docs/demo/.bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin" \
  -e PGAIRLOCK_LAB_DSN='postgres://postgres:lab@127.0.0.1:5432/postgres?sslmode=disable' \
  -e PGAIRLOCK_LAB_PORT=5432 \
  -e PGAIRLOCK_TEMPLATE=pgairlock_golden \
  -e PGAIRLOCK_LAB_CONFIG=/work/docs/demo/.bin/lab.json \
  "$vhs_image" docs/demo/demo.tape
ls -la "$root/docs/assets/demo.gif" "$root/docs/assets/demo.mp4"
