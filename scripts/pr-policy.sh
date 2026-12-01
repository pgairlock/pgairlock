#!/usr/bin/env bash
# pr-policy gate (.ai/specs/2026-11-29-delivery-workflow.md, W2, W3, W4). Read-only: it never labels or comments.
#
# Usage: scripts/pr-policy.sh <pr number> [owner/repo]
#   exit 0, prints "pr-policy: ok (<class>)"   class = shared | feature | docs | stack | draft
#   exit 1, prints one "pr-policy: W<n>: ..." line per violated rule (an API error also exits non-zero).
#
# W3 size: additions + deletions over the PR's files, excluding go.sum, web/pnpm-lock.yaml, *.gen.go,
#   web/src/api/schema.d.ts and golden files (any testdata/ directory), must be <= 600, unless the label
#   size:exception is present and its latest `labeled` event is by a login with maintain or admin permission.
# W2 stacks: a base other than main needs the label stack (same maintainer rule). The base must be the head of an
#   open PR that targets main or is labelled stack; the chain to main is at most 3 PRs; at most one chain is open
#   (the chain with the oldest bottom PR wins); only the bottom PR may change go.mod, go.sum, lockfiles, generated
#   code or migrations.
# W4 WIP by class, over open non-draft PRs targeting main. Class = strictest of the changed paths:
#   shared (limit 1) > feature (limit 3, no two touching the same Go package directory) > docs (limit 6).
#   Only PRs with a lower number count against this one, so the oldest stay green and the newest goes red.
# A draft PR is ok. A stacked PR (base != main) is not in the W4 set.
set -euo pipefail
pr="$1"
repo="${2:-$(gh repo view --json nameWithOwner --jq .nameWithOwner)}"
max_lines=600 max_chain=3
limit() { case "$1" in shared) echo 1 ;; feature) echo 3 ;; docs) echo 6 ;; esac; }

pr_json="$(gh api "repos/$repo/pulls/$pr")"
if [[ "$(jq -r .draft <<<"$pr_json")" == "true" ]]; then echo "pr-policy: ok (draft)"; exit 0; fi
pr_files() { gh api --paginate "repos/$repo/pulls/$1/files?per_page=100" | jq -s 'add // []'; }
files="$(pr_files "$pr")"
open="$(gh api --paginate "repos/$repo/pulls?state=open&per_page=100" | jq -s 'add // []')"
has_label() { jq -e --arg l "$2" 'any(.labels[]?; .name == $l)' <<<"$1" >/dev/null; }
# by_maintainer <pr> <label>: the latest `labeled` event of the label is by a maintain/admin login. Errors -> no.
by_maintainer() {
  local actor role
  actor="$(gh api --paginate "repos/$repo/issues/$1/events?per_page=100" \
    | jq -rs --arg l "$2" '[add[] | select(.event == "labeled" and .label.name == $l)] | last | .actor.login // empty')" || return 1
  [[ -n "$actor" ]] || return 1
  role="$(gh api "repos/$repo/collaborators/$actor/permission" | jq -r '.role_name // empty')" || return 1
  [[ "$role" == admin || "$role" == maintain ]]
}
violations=()

# --- W3 size
lines="$(jq '[.[] | select(.filename | test("(^|/)testdata/|\\.gen\\.go$|^go\\.sum$|^web/pnpm-lock\\.yaml$|^web/src/api/schema\\.d\\.ts$") | not)
  | .additions + .deletions] | add // 0' <<<"$files")"
if (( lines > max_lines )) && ! { has_label "$pr_json" size:exception && by_maintainer "$pr" size:exception; }; then
  violations+=("W3: $lines changed lines > $max_lines (excluding lockfiles, generated and golden files); a maintainer may label size:exception")
fi

# --- W2 stacks
base="$(jq -r .base.ref <<<"$pr_json")"
if [[ "$base" != main ]]; then
  class=stack
  if ! { has_label "$pr_json" stack && by_maintainer "$pr" stack; }; then
    violations+=("W2: base is '$base', not main: stacked PRs need the stack label (set by a maintainer)")
  else
    # chain: walk base -> head of an open PR until main. {len, bottom, err}
    # shellcheck disable=SC2016 # jq variables
    walk='def heads: map(select((.head.repo.full_name // $repo) == $repo) | {key: .head.ref, value: .}) | from_entries;
      def walk($m; $p; $k):
        if $p.base.ref == "main" then {len: $k, bottom: $p.number}
        elif $k > ($max + 1) then {len: $k, err: "chain"}
        else $m[$p.base.ref] as $q
          | if $q == null then {len: $k, err: "missing", ref: $p.base.ref}
            elif ($q.base.ref != "main" and ([$q.labels[]?.name] | index("stack") | not)) then {len: $k, err: "unlabelled", ref: $q.number}
            else walk($m; $q; $k + 1) end end;'
    chain="$(jq --argjson p "$pr_json" --arg repo "$repo" --argjson max "$max_chain" "$walk walk(heads; \$p; 1)" <<<"$open")"
    case "$(jq -r '.err // empty' <<<"$chain")" in
      missing) violations+=("W2: base '$base' is not the head of an open PR (chain breaks at '$(jq -r .ref <<<"$chain")')") ;;
      unlabelled) violations+=("W2: #$(jq -r .ref <<<"$chain") in the chain neither targets main nor has the stack label") ;;
      chain) violations+=("W2: stack chain to main is longer than $max_chain PRs") ;;
    esac
    len="$(jq .len <<<"$chain")"; bottom="$(jq -r '.bottom // empty' <<<"$chain")"
    (( len <= max_chain )) || [[ -z "$bottom" ]] || violations+=("W2: stack chain to main is $len PRs, at most $max_chain")
    if [[ -n "$bottom" ]]; then
      older="$(jq -r --arg repo "$repo" --argjson max "$max_chain" --argjson b "$bottom" "$walk"'
        heads as $m | [.[] | select(.draft | not) | select(.base.ref != "main") | walk($m; .; 1).bottom // empty
        | select(. < $b)] | unique | map("#\(.)") | join(", ")' <<<"$open")"
      [[ -z "$older" ]] || violations+=("W2: a second open stack chain: the chain on $older is open; at most one chain at a time")
    fi
  fi
  protected="$(jq -r '[.[].filename | select(test("^go\\.(mod|sum)$|^web/pnpm-lock\\.yaml$|\\.gen\\.go$|^web/src/api/schema\\.d\\.ts$|^internal/store/migrations/"))] | join(", ")' <<<"$files")"
  [[ -z "$protected" ]] || violations+=("W2: only the bottom PR of a stack may change go.mod, go.sum, lockfiles, generated code or migrations: $protected")
fi

# --- W4 WIP by class (PRs targeting main only)
# shellcheck disable=SC2016 # jq variables
classify='def shared: test("^internal/store/migrations/|^schema/[^/]+\\.json$|^pkg/engine/plan/plan\\.go$|^pkg/engine/rehearse/rehearse\\.go$|^(internal/cli/testdata|pkg/proof/render/testdata|lab/regression)/");
  def docs: test("^docs/|\\.md$|^\\.ai/(specs|runs|qa)/");
  [.[].filename] as $f
  | {class: (if any($f[]; shared) then "shared" elif ($f | length) > 0 and all($f[]; docs) then "docs" else "feature" end),
     pkgs: ([$f[] | select(endswith(".go")) | split("/")[:-1] | join("/") | if . == "" then "." else . end] | unique)}'
if [[ "$base" == main ]]; then
  me="$(jq "$classify" <<<"$files")"; class="$(jq -r .class <<<"$me")"
  same=0 overlap=()
  for n in $(jq -r --argjson pr "$pr" '.[] | select((.draft | not) and .base.ref == "main" and .number < $pr) | .number' <<<"$open"); do
    other="$(pr_files "$n" | jq "$classify")"
    [[ "$(jq -r .class <<<"$other")" == "$class" ]] || continue
    same=$((same + 1))
    if [[ "$class" == feature ]]; then
      common="$(jq -rn --argjson a "$me" --argjson b "$other" '[$a.pkgs[] | select(IN($b.pkgs[]))] | join(", ")')"
      [[ -z "$common" ]] || overlap+=("#$n ($common)")
    fi
  done
  max="$(limit "$class")"
  (( same < max )) || violations+=("W4: $same older open $class PR(s); at most $max $class PR(s) open: wait for one to merge")
  (( ${#overlap[@]} == 0 )) || violations+=("W4: feature PRs must change disjoint Go packages; already changed by ${overlap[*]}")
fi

if (( ${#violations[@]} )); then printf 'pr-policy: %s\n' "${violations[@]}"; exit 1; fi
echo "pr-policy: ok ($class)"
