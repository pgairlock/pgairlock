#!/usr/bin/env bash
# Fails the job according to fail_on, after the Code Quality report and the note were written.
# Same policy as action/scripts/decide.sh. Exit codes of pgairlock: 0 green, 1 red/findings,
# 2 usage, 3 amber, 4 policy, 5 environment. Usage, policy and environment errors always fail:
# no trustworthy proof exists.
set -euo pipefail

code="${EXIT_CODE:-}"
mode="${PGAIRLOCK_FAIL_ON:-red}"

if [[ ! "$code" =~ ^[0-9]+$ ]]; then
  echo "pgairlock: no exit code was recorded" >&2
  exit 1
fi

case "$mode" in
  red | amber | never) ;;
  *) echo "pgairlock: fail_on must be red, amber or never (got '$mode')" >&2; exit 1 ;;
esac

case "$code" in
  0) echo "pgairlock: green"; exit 0 ;;
  1)
    if [[ "$mode" == never ]]; then echo "pgairlock: WARNING red proof or lint findings (fail_on never)"; exit 0; fi
    echo "pgairlock: ERROR red proof or lint findings" >&2; exit 1 ;;
  3)
    if [[ "$mode" == amber ]]; then echo "pgairlock: ERROR amber proof (incomplete evidence)" >&2; exit 1; fi
    echo "pgairlock: WARNING amber proof (incomplete evidence)"; exit 0 ;;
  2) echo "pgairlock: ERROR usage error" >&2; exit 1 ;;
  4) echo "pgairlock: ERROR refused by policy" >&2; exit 1 ;;
  *) echo "pgairlock: ERROR environment error (exit $code)" >&2; exit 1 ;;
esac
