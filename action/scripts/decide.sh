#!/usr/bin/env bash
# Fails the job according to fail-on, after artifacts, SARIF and the comment were published.
# Exit codes of pgairlock: 0 green, 1 red/findings, 2 usage, 3 amber, 4 policy, 5 environment.
# Usage, policy and environment errors always fail: no trustworthy proof exists.
set -euo pipefail

code="${EXIT_CODE:-}"
mode="${INPUT_FAIL_ON:-red}"

if [[ ! "$code" =~ ^[0-9]+$ ]]; then
  echo "::error::pgairlock did not report an exit code" >&2
  exit 1
fi

case "$mode" in
  red | amber | never) ;;
  *) echo "::error::fail-on must be red, amber or never (got '$mode')" >&2; exit 1 ;;
esac

case "$code" in
  0) exit 0 ;;
  1)
    if [[ "$mode" == never ]]; then echo "::warning::pgairlock: red proof or lint findings"; exit 0; fi
    echo "::error::pgairlock: red proof or lint findings"; exit 1 ;;
  3)
    if [[ "$mode" == amber ]]; then echo "::error::pgairlock: amber proof (incomplete evidence)"; exit 1; fi
    echo "::warning::pgairlock: amber proof (incomplete evidence)"; exit 0 ;;
  2) echo "::error::pgairlock: usage error"; exit 1 ;;
  4) echo "::error::pgairlock: refused by policy"; exit 1 ;;
  *) echo "::error::pgairlock: environment error (exit $code)"; exit 1 ;;
esac
