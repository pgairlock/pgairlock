#!/usr/bin/env bash
# Builds templates/pgairlock.yml from pgairlock.in.yml by embedding scripts/*.sh as heredocs:
# a CI/CD component ships only its template, so the job writes its scripts from the template.
# Usage: gitlab/build-template.sh [--check]   (--check fails when the template is stale)
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
eof=PGAIRLOCK_SCRIPT_EOF
scripts=(job.sh lab.sh resolve-binary.sh codequality.sh body.sh note.sh decide.sh)

gen() {
  local line s
  while IFS= read -r line || [[ -n "$line" ]]; do
    if [[ "$line" != "      #@SCRIPTS@" ]]; then
      printf '%s\n' "$line"
      continue
    fi
    for s in "${scripts[@]}"; do
      if grep -q "^$eof\$" "$here/scripts/$s" || grep -qF '$[[' "$here/scripts/$s"; then
        echo "build-template: $s contains the heredoc delimiter or \$[[" >&2
        exit 1
      fi
      printf "      cat > \"\$PGAIRLOCK_SCRIPTS/%s\" <<'%s'\n" "$s" "$eof"
      # Indent non-empty lines into the YAML literal block (empty lines stay empty).
      sed -e 's/^\(.\)/      \1/' "$here/scripts/$s"
      printf '      %s\n' "$eof"
    done
  done < "$here/pgairlock.in.yml"
}

if [[ "${1:-}" == --check ]]; then
  if ! diff -u "$here/templates/pgairlock.yml" <(gen) > /dev/null; then
    echo "gitlab/templates/pgairlock.yml is stale: run gitlab/build-template.sh" >&2
    exit 1
  fi
  echo "gitlab/templates/pgairlock.yml is up to date"
  exit 0
fi
mkdir -p "$here/templates"
gen > "$here/templates/pgairlock.yml"
echo "wrote gitlab/templates/pgairlock.yml"
