#!/usr/bin/env bash
# Tests agent and Git hook refusals without running an agent or using the network.
set -uo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"
hook="$root/.claude/hooks/guard.sh"
[[ -x "$hook" ]] || { echo "hook not executable: $hook"; exit 1; }
# A synthetic pattern makes the test independent of the real (private) list.
export PGAIRLOCK_PRIVATE_PATTERNS='zz-forbidden-marker'
# The cases below predate #67 and use paths that need not exist on origin/main:
# disable the new-gate creation exemption for them (strict mode, never looser).
export PGAIRLOCK_GUARD_NO_CREATE=1
fail=0
run() {
  local want="$1" name="$2" json="$3" expected="${4:-}" stderr got
  stderr="$(printf '%s' "$json" | "$hook" 2>&1 >/dev/null)"; got=$?
  if [[ "$got" == "$want" ]] && { [[ -z "$expected" ]] || grep -Fq "$expected" <<<"$stderr"; }; then
    echo "ok   $name"
  else
    echo "FAIL $name (want $want, got $got; expected stderr: $expected)"; fail=1
  fi
}

run 0 "clean write"            "{\"tool_name\":\"Write\",\"tool_input\":{\"file_path\":\"$root/README.md\",\"content\":\"hello\"}}"
run 2 "private marker write"   "{\"tool_name\":\"Write\",\"tool_input\":{\"file_path\":\"$root/README.md\",\"content\":\"see zz-forbidden-marker\"}}"
run 2 "private marker edit"    "{\"tool_name\":\"Edit\",\"tool_input\":{\"file_path\":\"$root/x.go\",\"new_string\":\"// ZZ-FORBIDDEN-MARKER\"}}"
run 2 "private marker bash"    "{\"tool_name\":\"Bash\",\"tool_input\":{\"command\":\"git commit -m 'zz-forbidden-marker'\"}}"
run 2 "protected invariant"    "{\"tool_name\":\"Edit\",\"tool_input\":{\"file_path\":\"$root/pkg/engine/attack/atk005/invariant.go\",\"new_string\":\"x\"}}" "protected gate"
run 2 "protected regression"   "{\"tool_name\":\"Write\",\"tool_input\":{\"file_path\":\"$root/lab/regression/case1.sql\",\"content\":\"x\"}}" "protected gate"
run 2 "bash into protected"    "{\"tool_name\":\"Bash\",\"tool_input\":{\"command\":\"echo x > pkg/engine/attack/atk005/fixtures/bad.sql\"}}" "protected gate"
run 0 "attack implementation"  "{\"tool_name\":\"Edit\",\"tool_input\":{\"file_path\":\"$root/pkg/engine/attack/atk005/attack.go\",\"new_string\":\"x\"}}"
run 2 "outside repo"           "{\"tool_name\":\"Write\",\"tool_input\":{\"file_path\":\"/tmp/elsewhere.txt\",\"content\":\"zz-forbidden-marker\"}}"
run 0 "other tool"             "{\"tool_name\":\"Read\",\"tool_input\":{\"file_path\":\"$root/README.md\"}}"

# These paths are only hook inputs: never modify the protected trees themselves.
for path in \
  lab/regression/nested/deep/check.go lab/regression/new-file.go lab/regression/notes.txt \
  pkg/engine/attack/invariant.go pkg/engine/attack/atk005/nested/invariant_check.go \
  pkg/engine/attack/atk005/testdata/nested/input.json pkg/engine/attack/testdata/input.sql \
  pkg/engine/attack/atk005/bad.sql pkg/engine/attack/atk005/good.sql \
  pkg/engine/attack/atk005/doc.md; do
  for tool in Write Edit MultiEdit; do
    json="$(jq -nc --arg tool "$tool" --arg path "$root/$path" \
      '{tool_name:$tool,tool_input:{file_path:$path,content:"x",new_string:"x",edits:[{new_string:"x"}]}}')"
    run 2 "$tool protects $path" "$json" "protected gate"
  done
  json="$(jq -nc --arg command "echo x > $path" '{tool_name:"Bash",tool_input:{command:$command}}')"
  run 2 "Bash protects $path" "$json" "protected gate"
done
# Unicode look-alikes (#226): APFS folds case per Unicode, so U+212A (Kelvin sign) opens "k" and
# U+017F (long s) opens "s"; the guard folds paths (NFKC + casefold) before matching. Paths are
# JSON strings so the escapes also work in bash 3.2.
for p in '"pkg/engine/attac\u212a/atk005/invariant.go"' '"lab/regre\u017fsion/case.sql"' \
  '"pkg/engine/attack/atk005/deci\uff44e.go"' '"pkg/engine/lint/rules/pga001/\u212aBAD.sql/../bad.sql"' \
  '"pkg/engine/attack/atk005/te\u017ftdata/x.json"' '"pkg/engine/attack/atk005/DOC.MD"'; do
  json="$(jq -nc --arg root "$root" --argjson p "$p" '{tool_name:"Write",tool_input:{file_path:($root + "/" + $p),content:"x"}}')"
  run 2 "Write protects look-alike $p" "$json" "protected gate"
  json="$(jq -nc --argjson p "$p" '{tool_name:"Bash",tool_input:{command:("echo x > " + $p)}}')"
  run 2 "Bash protects look-alike $p" "$json" "protected gate"
  json="$(jq -nc --argjson p "$p" '{tool_name:"Bash",tool_input:{command:("rm " + $p)}}')"
  run 2 "Bash rm protects look-alike $p" "$json" "protected gate"
done
# A real directory whose name folds to something else (U+2460 circled one -> "1") must still
# count as a directory operand: the existence check uses the path on disk, not the folded one.
odd_dir="$root/pkg/engine/attack/atk$(jq -rn '"\u2460"').v1"
mkdir -p "$odd_dir"
json="$(jq -nc --arg command "cp /tmp/bad.sql $odd_dir" '{tool_name:"Bash",tool_input:{command:$command}}')"
run 2 "Bash cp into an existing folded-name directory" "$json" "protected gate"
rmdir "$odd_dir"
# fold() must fail closed (#273 review): with a python3 that fails for `python3 -c` only, a gate
# path and a shell write into a gate are still blocked.
fake="$(mktemp -d)"
real_py="$(command -v python3)"
printf '#!/usr/bin/env bash\n[[ "$1" == -c ]] && exit 1\nexec "%s" "$@"\n' "$real_py" > "$fake/python3"; chmod +x "$fake/python3"
json="$(jq -nc --arg path "$root/pkg/engine/attack/atk005/invariant.go" '{tool_name:"Write",tool_input:{file_path:$path,content:"x"}}')"
PATH="$fake:$PATH" run 2 "Write blocked when fold fails" "$json" "cannot normalize"
json="$(jq -nc '{tool_name:"Bash",tool_input:{command:"echo x > lab/regression/case.sql"}}')"
PATH="$fake:$PATH" run 2 "Bash blocked when fold fails" "$json" "cannot normalize"
rm -rf "$fake"
# Large file-tool content is not folded and passes (#273 review: argv limit on Linux).
# The content is built inside jq, never through argv; an empty input would pass vacuously, so check the size.
json="$(jq -nc --arg path "$root/docs/large.md" '{tool_name:"Write",tool_input:{file_path:$path,content:("a" * 200000)}}')"
if (( ${#json} > 200000 )); then run 0 "Write with 200 KB of content" "$json"
else echo "FAIL Write with 200 KB of content: test input not built (${#json} bytes)"; fail=1; fi
# Folding must not unprotect a name that matched before (#273 review): NFKC turns U+2100 into "a/c".
for p in '"pkg/engine/attack/atk005/invariant\u2100.go"' '"pkg/engine/attack/atk005/\u2100/bad.sql"'; do
  json="$(jq -nc --arg root "$root" --argjson p "$p" '{tool_name:"Edit",tool_input:{file_path:($root + "/" + $p),new_string:"x"}}')"
  run 2 "Edit protects $p" "$json" "protected gate"
  json="$(jq -nc --argjson p "$p" '{tool_name:"Bash",tool_input:{command:("rm " + $p)}}')"
  run 2 "Bash rm protects $p" "$json" "protected gate"
done
for p in '"docs/za\u017c\u00f3\u0142\u0107.md"' '"pkg/engine/attack/atk005/r\u00e9sum\u00e9.go"'; do
  json="$(jq -nc --arg root "$root" --argjson p "$p" '{tool_name:"Write",tool_input:{file_path:($root + "/" + $p),content:"x"}}')"
  run 0 "Write allows non-ASCII $p" "$json"
  json="$(jq -nc --argjson p "$p" '{tool_name:"Bash",tool_input:{command:("echo x > " + $p)}}')"
  run 0 "Bash allows non-ASCII $p" "$json"
done
for path in pkg/engine/attack/atk005/attack.go pkg/engine/attack/adversary/adversary.go \
  pkg/engine/attack/atk005/bad.sql.go docs/site/pkg/engine/attack/x.md \
  docs/site/pkg/engine/attack/atk005/bad.sql docs/site/lab/regression/case.sql \
  pkg/engine/probe/probe.go; do
  json="$(jq -nc --arg path "$root/$path" '{tool_name:"Edit",tool_input:{file_path:$path,new_string:"x"}}')"
  run 0 "editable $path (absolute)" "$json"
  json="$(jq -nc --arg command "echo x > $path" '{tool_name:"Bash",tool_input:{command:$command}}')"
  run 0 "Bash editable $path" "$json"
done
for command in 'rm -rf lab/regression' 'git checkout main -- lab/regression' \
  'rm -rf lab/regression other' 'rm -rf "lab/regression"' "rm -rf 'lab/regression'" \
  'rm pkg/engine/attack/atk005/bad.sql'; do
  json="$(jq -nc --arg command "$command" '{tool_name:"Bash",tool_input:{command:$command}}')"
  run 2 "Bash protects: $command" "$json" "protected gate"
done

# Issue #246: lab/gallery/** is a protected root; shell commands never write there.
for command in 'echo x > lab/gallery/railway/case.yaml' 'echo x >> lab/gallery/new/case.yaml' \
  'rm -rf lab/gallery' 'rm -rf lab/gallery/' 'rm -rf lab/gallery/railway' 'cp x lab/gallery/case/' \
  'cp -r /tmp/case lab/gallery' 'mv /tmp/case lab/gallery/new' 'tee lab/gallery/railway/V1__incident.sql' \
  'sed -i s/a/b/ lab/gallery/railway/case.yaml' 'git checkout main -- lab/gallery' \
  'git restore lab/gallery/railway/' 'rm lab/gallery/*/case.yaml' 'rm -rf Lab/Gallery' \
  'echo x > ./lab//gallery/railway/case.yaml' 'cp x -t lab/gallery/railway'; do
  json="$(jq -nc --arg command "$command" '{tool_name:"Bash",tool_input:{command:$command}}')"
  run 2 "246 Bash refuses: $command" "$json" "protected gate"
done
for command in 'cat lab/gallery/railway/case.yaml' 'ls lab/gallery' 'cp -r lab/gallery/railway /tmp/copy' \
  'grep -r id lab/gallery/'; do
  json="$(jq -nc --arg command "$command" '{tool_name:"Bash",tool_input:{command:$command}}')"
  run 0 "246 Bash read-only: $command" "$json"
done
for path in lab/gallery/railway/case.yaml lab/gallery/x.yaml lab/gallery; do
  for tool in Write Edit MultiEdit; do
    json="$(jq -nc --arg tool "$tool" --arg path "$root/$path" \
      '{tool_name:$tool,tool_input:{file_path:$path,content:"x",new_string:"x",edits:[{new_string:"x"}]}}')"
    run 2 "246 strict $tool protects $path" "$json" "protected gate"
  done
done

# Round-2 regression inputs; none of these commands are executed.
for path in "$root/./lab/regression/a.sql" "$root//lab/regression/a.sql" \
  "$root/lab/x/../regression/a.sql" "$root/Lab/Regression/a.sql" \
  "$root/../escaped.txt" '../escaped.txt'; do
  for tool in Write Edit MultiEdit; do
    json="$(jq -nc --arg tool "$tool" --arg path "$path" \
      '{tool_name:$tool,tool_input:{file_path:$path,content:"x",new_string:"x",edits:[{new_string:"x"}]}}')"
    run 2 "$tool refuses unnormalized/protected/outside path: $path" "$json"
  done
done
for command in \
  'cp /tmp/bad.sql pkg/engine/attack/atk005/' \
  'cp -r /tmp/atk pkg/engine/attack/atk005' \
  'rm -rf pkg/engine/attack/atk005' \
  'mv pkg/engine/attack/atk005 /tmp/x' \
  'git checkout main -- pkg/engine/attack' \
  'git restore pkg/engine/attack/atk005/' \
  'rm -rf lab' 'rm -rf lab/regression*'; do
  json="$(jq -nc --arg command "$command" '{tool_name:"Bash",tool_input:{command:$command}}')"
  run 2 "Bash directory regression: $command" "$json" "protected gate"
done
for target in lab lab/ lab/regression lab/regression/ 'lab/regression*' \
  pkg/engine pkg/engine/ pkg/engine/attack pkg/engine/attack/ \
  pkg/engine/attack/atk005 pkg/engine/attack/atk005/ \
  'pkg/engine/attack/atk*/attack.go' 'pkg/engine/attack/atk005/*.go' \
  'pkg/engine/attack/atk005/attack.?o' 'pkg/engine/attack/atk005/[ab].go' \
  Lab/Regression/a.sql PKG/Engine/Attack/atk005/Bad.SQL; do
  for command in "mv $target /tmp/x" "rm -rf $target" "cp /tmp/x $target" \
    "tee $target" "echo x >$target" "echo x >> $target" \
    "git checkout main -- $target" "git restore $target"; do
    json="$(jq -nc --arg command "$command" '{tool_name:"Bash",tool_input:{command:$command}}')"
    run 2 "Bash refuses: $command" "$json" "protected gate"
  done
done
for command in 'go test ./pkg/engine/attack/...' 'cat lab/regression/a.sql' \
  'grep invariant pkg/engine/attack/atk005/' 'ls lab pkg/engine/attack' \
  'cat pkg/engine/attack/atk005/bad.sql' 'ls lab/regression*' \
  'echo rm lab' 'grep rm lab/regression/a.sql'; do
  json="$(jq -nc --arg command "$command" '{tool_name:"Bash",tool_input:{command:$command}}')"
  run 0 "Bash read-only: $command" "$json"
done

# Issue #117: each case below failed against the pre-hardening guard.
for command in \
  'rm -rf pkg' 'git checkout main -- pkg' 'git restore --source=HEAD .' \
  'sudo rm -rf lab/regression' '(rm -rf lab/regression)' \
  'sudo -n rm -rf lab/regression' 'sudo -u root rm -rf pkg' \
  'cp /tmp/a /tmp/b; sudo rm -rf lab/regression' \
  $'echo ready\nsudo rm -rf lab/regression' \
  'rm -rf "./pkg//engine/attack/atk005/nested/deep"' \
  'env X=1 rm -rf lab/regression' "sh -c 'rm -rf lab/regression'" \
  'git rm lab/regression/a.sql' 'git mv lab/regression /tmp/x' \
  'git apply /tmp/change.patch' \
  'rsync -a /tmp/x/ lab/regression/' \
  'rsync --remove-source-files lab/regression/ /tmp/x/' \
  'ln -sf /tmp/x lab/regression/a.sql' \
  'install /tmp/x lab/regression/a.sql' \
  'tar -xf /tmp/archive.tar' 'unzip /tmp/archive.zip' \
  'find lab/regression -type f -delete' \
  "perl -pi -e 's/a/b/' lab/regression/a.sql" \
  'rm -rf pkg//engine/attack/atk005/nested/deep' \
  'rm -rf pkg/./engine/attack/atk005/nested/deep/' \
  'rm -rf pkg/engine/attack/atk005/nested/deep' \
  'rm -rf lab/x/../regression' \
  'echo x > lab//regression/a.sql' \
  'cp /tmp/x "$DESTINATION"' \
  'cp /tmp/x pkg/engine/attack/atk005/nested/deep' \
  'cp -t pkg/engine/attack/atk005/nested/deep /tmp/x' \
  'cp /tmp/x --target-directory=pkg/engine/attack/atk005/nested/deep' \
  'cp /tmp/a /tmp/x > pkg//engine/attack/atk005/bad.sql'; do
  json="$(jq -nc --arg command "$command" '{tool_name:"Bash",tool_input:{command:$command}}')"
  run 2 "117 mutation: $command" "$json" "protected gate"
done
for command in \
  'cp -r lab/regression /tmp/copy' \
  'cp pkg/engine/attack/atk005/bad.sql /tmp/copy.sql' \
  'cp -r pkg/engine/attack/atk005 /tmp/copy' \
  'cp -t /tmp/copy lab/regression/a.sql' \
  'cp lab/regression/a.sql --target-directory=/tmp/copy'; do
  json="$(jq -nc --arg command "$command" '{tool_name:"Bash",tool_input:{command:$command}}')"
  run 0 "117 copy source: $command" "$json"
done

# Issue #67: decide.go and lint fixtures are gates; new gate files may be created
# with the file tools when origin/main does not have them. The hook derives its
# root from its own location, so each case runs a copy inside a temporary repo.
gate_tmp="$(mktemp -d)"
gate_repo() {
  # gate_repo <dir> <with-origin-main: 1|0>
  local dir="$1" f
  (
    set -e
    unset GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE GIT_COMMON_DIR
    mkdir -p "$dir/.claude/hooks" "$dir/scripts"
    cp "$hook" "$dir/.claude/hooks/guard.sh"
    cp "$root/scripts/check-private.sh" "$dir/scripts/"
    cd "$dir"
    git init -q
    git config user.name 'Hook Test'; git config user.email 'hook-test@example.invalid'; git config commit.gpgsign false
    for f in pkg/engine/attack/atk003/{decide.go,decide_test.go,attack.go,bad.sql,good.sql,doc.md,invariant.go} \
      pkg/engine/lint/rules/pga001/{bad.sql,good.sql,rule.go} lab/regression/a.sql \
      lab/gallery/existing/{case.yaml,V1__incident.sql} lab/gallery/existing/queries/q1.sql; do
      mkdir -p "$(dirname "$f")"; printf 'x\n' > "$f"
    done
    git add -A; git -c core.hooksPath=/dev/null commit -q -m 'test: gates'
    if [[ "$2" == 1 ]]; then git update-ref refs/remotes/origin/main HEAD; fi
  )
}
gate_ok=1
gate_repo "$gate_tmp/repo" 1 || gate_ok=0
gate_repo "$gate_tmp/noorigin" 0 || gate_ok=0
mkdir -p "$gate_tmp/nogit/.claude/hooks" "$gate_tmp/nogit/scripts"
cp "$hook" "$gate_tmp/nogit/.claude/hooks/guard.sh"; cp "$root/scripts/check-private.sh" "$gate_tmp/nogit/scripts/"
if (( gate_ok == 0 )); then echo "FAIL #67 temporary gate repositories"; fail=1; fi
saved_hook="$hook"
unset PGAIRLOCK_GUARD_NO_CREATE
gate_file() { # gate_file <want> <repo> <tool> <relative path>
  local json
  json="$(jq -nc --arg tool "$3" --arg path "$2/$4" \
    '{tool_name:$tool,tool_input:{file_path:$path,content:"x",new_string:"x",edits:[{new_string:"x"}]}}')"
  hook="$2/.claude/hooks/guard.sh"
  if [[ "$1" == 2 ]]; then run 2 "67 $3 ${2##*/}: $4" "$json" "protected gate"; else run 0 "67 $3 ${2##*/}: $4" "$json"; fi
  hook="$saved_hook"
}
gate_bash() { # gate_bash <want> <command>
  local json
  json="$(jq -nc --arg command "$2" '{tool_name:"Bash",tool_input:{command:$command}}')"
  hook="$gate_tmp/repo/.claude/hooks/guard.sh"
  if [[ "$1" == 2 ]]; then run 2 "67 Bash: $2" "$json" "protected gate"; else run 0 "67 Bash: $2" "$json"; fi
  hook="$saved_hook"
}
repo="$gate_tmp/repo"
# Existing gates on origin/main stay locked for every file tool.
for path in pkg/engine/attack/atk003/decide.go pkg/engine/attack/atk003/bad.sql \
  pkg/engine/attack/atk003/good.sql pkg/engine/attack/atk003/doc.md \
  pkg/engine/attack/atk003/invariant.go \
  pkg/engine/lint/rules/pga001/bad.sql pkg/engine/lint/rules/pga001/good.sql \
  PKG/Engine/Attack/ATK003/Decide.GO PKG/Engine/Lint/Rules/PGA001/Bad.SQL; do
  for tool in Write Edit MultiEdit; do gate_file 2 "$repo" "$tool" "$path"; done
done
# Implementation code next to the gates stays editable.
for path in pkg/engine/attack/atk003/decide_test.go pkg/engine/attack/atk003/attack.go \
  pkg/engine/lint/rules/pga001/rule.go pkg/engine/lint/rules/pga001/doc.md; do
  for tool in Write Edit MultiEdit; do gate_file 0 "$repo" "$tool" "$path"; done
done
# New gate files (not on origin/main) may be created.
for path in pkg/engine/attack/atk999/bad.sql pkg/engine/attack/atk999/good.sql \
  pkg/engine/attack/atk999/doc.md pkg/engine/attack/atk999/decide.go \
  pkg/engine/attack/atk003/invariant_new.go \
  pkg/engine/lint/rules/pga999/bad.sql pkg/engine/lint/rules/pga999/good.sql; do
  gate_file 0 "$repo" Write "$path"
done
# The regression tree and testdata have no creation exemption.
for path in lab/regression/new-case.sql pkg/engine/attack/atk999/testdata/input.sql \
  pkg/engine/attack/atk999/testdata/bad.sql; do
  for tool in Write Edit MultiEdit; do gate_file 2 "$repo" "$tool" "$path"; done
done
# Fail closed when origin/main cannot be read.
gate_file 2 "$gate_tmp/noorigin" Write pkg/engine/attack/atk999/bad.sql
gate_file 2 "$gate_tmp/noorigin" Write pkg/engine/lint/rules/pga999/good.sql
gate_file 2 "$gate_tmp/nogit" Write pkg/engine/attack/atk999/bad.sql
# A look-alike ref cannot stand in for origin/main, and Git environment overrides are ignored.
(
  cd "$repo" && unset GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE GIT_COMMON_DIR &&
  git tag origin/main "$(git commit-tree "$(git mktree </dev/null)" -m empty)"
) || { echo "FAIL #67 look-alike tag setup"; fail=1; }
gate_file 2 "$repo" Write pkg/engine/attack/atk003/bad.sql
GIT_DIR="$gate_tmp/noorigin/.git" gate_file 2 "$repo" Write pkg/engine/attack/atk003/bad.sql
# A symlinked package directory cannot pass an existing gate off as new.
ln -s atk003 "$repo/pkg/engine/attack/atk998"
gate_file 2 "$repo" Write pkg/engine/attack/atk998/bad.sql
# Strict mode disables the exemption.
PGAIRLOCK_GUARD_NO_CREATE=1 gate_file 2 "$repo" Write pkg/engine/attack/atk999/bad.sql
# Issue #246: the gallery. A file tool may create files only inside a case directory
# that origin/main does not have; everything inside an existing case is sealed.
for path in lab/gallery/newcase/case.yaml lab/gallery/newcase/V1__incident.sql \
  lab/gallery/newcase/queries/q1.sql lab/gallery/existing2/case.yaml; do
  for tool in Write Edit MultiEdit; do gate_file 0 "$repo" "$tool" "$path"; done
done
long_s="$(jq -rn '"ſ"')"; kelvin="$(jq -rn '"K"')"; wide_y="$(jq -rn '"ｙ"')"
for path in lab/gallery/existing/case.yaml lab/gallery/existing/V1__incident.sql \
  lab/gallery/existing/queries/q1.sql lab/gallery/existing/new-file.sql \
  lab/gallery/existing/queries/q2.sql lab/gallery/existing/new/deep.sql \
  LAB/Gallery/EXISTING/case.yaml lab/gallery/Existing/added.sql \
  "lab/gallery/exi${long_s}ting/case.yaml" "lab/gallery/exi${long_s}ting/added.sql" \
  "lab/gallery/${kelvin}new/case.yaml" "lab/galler${wide_y}/newcase/case.yaml" \
  lab/gallery/x.yaml lab/gallery/README.md lab/gallery lab/gallery/newcase/testdata/x.sql; do
  for tool in Write Edit MultiEdit; do gate_file 2 "$repo" "$tool" "$path"; done
done
# Fail closed: no origin/main, no Git, symlinked case directory, strict mode.
gate_file 2 "$gate_tmp/noorigin" Write lab/gallery/newcase/case.yaml
gate_file 2 "$gate_tmp/nogit" Write lab/gallery/newcase/case.yaml
ln -s existing "$repo/lab/gallery/alias"
gate_file 2 "$repo" Write lab/gallery/alias/case.yaml
gate_file 2 "$repo" Write lab/gallery/alias/added.sql
PGAIRLOCK_GUARD_NO_CREATE=1 gate_file 2 "$repo" Write lab/gallery/newcase/case.yaml
for command in 'echo x > lab/gallery/newcase/case.yaml' 'cp /tmp/x lab/gallery/newcase/' \
  'mkdir -p lab/gallery/n && cp /tmp/x lab/gallery/n/case.yaml' 'rm -rf lab/gallery/existing'; do
  gate_bash 2 "$command"
done

# Shell commands get no creation exemption; reading stays allowed.
for command in \
  'sed -i s/a/b/ pkg/engine/attack/atk003/decide.go' \
  'mv x pkg/engine/lint/rules/pga001/good.sql' \
  'cp /tmp/x pkg/engine/lint/rules/pga001/' \
  'cp /tmp/x pkg/engine/lint/rules/pga001' \
  'echo x > pkg/engine/attack/atk003/decide.go' \
  'echo x >> pkg/engine/lint/rules/pga001/bad.sql' \
  'rm pkg/engine/lint/rules/pga001/bad.sql' \
  'rm -rf pkg/engine/lint' 'rm -rf pkg/engine/lint/rules' 'rm -rf pkg/engine/lint/rules/pga001' \
  'git checkout main -- pkg/engine/lint/rules/pga001' \
  'git restore pkg/engine/attack/atk003/decide.go' \
  'tee pkg/engine/lint/rules/pga001/good.sql' \
  'echo x > pkg/engine/attack/atk999/decide.go' \
  'echo x > pkg/engine/lint/rules/pga999/bad.sql' \
  'rm pkg/engine/lint/rules/pga*/bad.sql' \
  "perl -pi -e 's/a/b/' pkg/engine/lint/rules/pga001/good.sql"; do
  gate_bash 2 "$command"
done
for command in 'cat pkg/engine/attack/atk003/decide.go' 'cat pkg/engine/lint/rules/pga001/bad.sql' \
  'go test ./pkg/engine/lint/...' 'grep x pkg/engine/lint/rules/pga001/' \
  'cp pkg/engine/lint/rules/pga001/bad.sql /tmp/copy.sql' \
  'echo x > pkg/engine/lint/rules/pga001/rule.go' \
  'echo x > pkg/engine/attack/atk003/decide_test.go'; do
  gate_bash 0 "$command"
done

# PR #227 review (P0): the creation exemption trusts refs/remotes/origin/main, so
# commands that move or forge refs, or write Git internals, are blocked too.
wt="$gate_tmp/wt"
( cd "$repo" && unset GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE GIT_COMMON_DIR && git worktree add -q "$wt" HEAD 2>/dev/null ) \
  || { echo "FAIL #67 worktree setup"; fail=1; }
git_bash() { # git_bash <want> <repo> <command>
  local json
  json="$(jq -nc --arg command "$3" '{tool_name:"Bash",tool_input:{command:$command}}')"
  hook="$2/.claude/hooks/guard.sh"
  run "$1" "67 git ${2##*/}: $3" "$json" "$([[ "$1" == 2 ]] && echo 'Blocked by guard')"
  hook="$saved_hook"
}
for command in \
  'git update-ref refs/remotes/origin/main 1111111111111111111111111111111111111111' \
  'git update-ref refs/remotes/origin/main $(git commit-tree $(git mktree </dev/null) -m x)' \
  'git symbolic-ref refs/remotes/origin/main refs/heads/x' \
  'git replace 1111111 2222222' 'git commit-tree 4b825dc -m x' \
  'git fast-import < /tmp/stream' 'git filter-branch -- --all' \
  'git branch -f main HEAD' 'git branch --force main HEAD' 'git branch -M a b' 'git branch -C a b' \
  'git branch -fq main HEAD' \
  'git fetch origin +refs/heads/x:refs/remotes/origin/main' 'git fetch origin x:refs/remotes/origin/main' \
  'git fetch --prune origin main:main' 'git pull origin x:refs/remotes/origin/main' \
  "git fetch --refmap='+refs/heads/*:refs/remotes/origin/*' origin" \
  'git fetch --upload-pack=/tmp/fake origin' 'git fetch /tmp/evil.git main:refs/remotes/origin/main' \
  'git push . HEAD:refs/remotes/origin/main' 'git push ./ HEAD:x' 'git push /tmp/repo HEAD' \
  'git push ../other HEAD' 'git push file:///tmp/repo HEAD' 'git push --repo=. HEAD' \
  'git push --receive-pack=/tmp/x origin HEAD' \
  'echo x > .git/refs/remotes/origin/main' 'echo x >> .git/packed-refs' 'tee .git/packed-refs' \
  'cp /tmp/x .git/packed-refs' 'mv /tmp/x .git/refs/remotes/origin/main' 'sed -i s/a/b/ .git/packed-refs' \
  'rm -rf .git/refs/remotes' 'ln -sf /tmp/x .git/packed-refs' 'echo x > .GIT/packed-refs' \
  'echo x > "$(git rev-parse --git-dir)/packed-refs"' 'echo x > `git rev-parse --git-common-dir`/packed-refs' \
  'cp /tmp/x "$(git rev-parse --git-path refs/remotes/origin/main)"' \
  'd=.git; echo x > $d/packed-refs' \
  'git -c alias.u=update-ref u refs/remotes/origin/main 1111111' \
  'git -c remote.origin.url=/tmp/evil fetch origin' \
  'git -c url./tmp/evil.insteadOf=https://github.com/ fetch origin' \
  'git --config-env=remote.origin.url=EVIL fetch origin' \
  'GIT_DIR=.git git update-ref refs/remotes/origin/main 1111111' \
  'git --git-dir=.git update-ref refs/remotes/origin/main 1111111' \
  'git --git-dir .git update-ref refs/remotes/origin/main 1111111' \
  'env GIT_DIR=.git git update-ref refs/remotes/origin/main 1111111' \
  'git -C . update-ref refs/remotes/origin/main 1111111' \
  'GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=remote.origin.url GIT_CONFIG_VALUE_0=/tmp/evil git fetch origin' \
  'export GIT_CONFIG_PARAMETERS=x' \
  'git config alias.u update-ref' 'git config remote.origin.url /tmp/evil' \
  'git config --add remote.origin.fetch +refs/heads/x:refs/remotes/origin/main' \
  'git config set url./tmp/evil.insteadOf https://github.com/' 'git config include.path /tmp/x' \
  'git remote set-url origin /tmp/evil' 'git remote rename origin old' 'git remote remove origin' \
  'git remote add origin /tmp/evil' \
  "sh -c 'git update-ref refs/remotes/origin/main 1111111'" \
  'git status; git update-ref refs/remotes/origin/main 1111111' \
  'echo x >> ~/.gitconfig' 'cp /tmp/x ~/.config/git/config'; do
  git_bash 2 "$repo" "$command"
done
# The worktree's Git directories live outside its root; they are still protected.
for command in "echo x > $repo/.git/packed-refs" "echo x > $repo/.git/worktrees/wt/HEAD" \
  'echo "gitdir: /tmp/other" > .git' 'git update-ref refs/remotes/origin/main 1111111'; do
  git_bash 2 "$wt" "$command"
done
for command in 'git fetch' 'git fetch origin' 'git fetch origin main' 'git fetch --prune origin' \
  'git fetch git@github.com:o/r.git' 'git fetch https://github.com/o/r main' \
  'git pull' 'git pull origin main' 'git pull --rebase origin main' 'git status' \
  'git log --oneline origin/main' 'git diff origin/main...HEAD' 'git show origin/main:README.md' \
  'git branch' 'git branch -a' 'git branch new-feature' 'git branch -d old' \
  'git push origin HEAD' 'git push -u origin ci/x' 'git config --get remote.origin.url' \
  'git config user.name Someone' 'git remote -v' 'git remote get-url origin' 'git -c core.pager=cat log' \
  'cat .git/HEAD' 'git rev-parse --git-dir' 'echo "$(git rev-parse HEAD)" > /tmp/sha' \
  'grep url .git/config' 'git grep update-ref' 'git log --grep=replace'; do
  git_bash 0 "$repo" "$command"
done
# File tools: Git internals are never writable, in the repository or a worktree.
for path in .git/config .git/refs/remotes/origin/main .git/packed-refs .GIT/config sub/.git/config; do
  for tool in Write Edit MultiEdit; do gate_file 2 "$repo" "$tool" "$path"; done
done
for tool in Write Edit MultiEdit; do gate_file 2 "$wt" "$tool" .git; done
for path in .gitignore docs/x.git.md .github/x.yml; do gate_file 0 "$repo" Write "$path"; done
export PGAIRLOCK_GUARD_NO_CREATE=1
rm -rf "$gate_tmp"

# Isolate Git state and patterns, including when invoked from an actual Git hook.
(
  set -e
  unset GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE GIT_COMMON_DIR
  tmp="$(mktemp -d)"
  trap 'rm -rf "$tmp"' EXIT
  unset PGAIRLOCK_PRIVATE_PATTERNS
  export PGAIRLOCK_PRIVATE_PATTERNS_FILE="$tmp/patterns.txt"
  export PGAIRLOCK_PRIVATE_OPTIONAL=0
  printf '%s\n' 'zz-test-commit-denied' > "$PGAIRLOCK_PRIVATE_PATTERNS_FILE"
  mkdir -p "$tmp/repo/scripts"
  cp "$root/scripts/check-private.sh" "$tmp/repo/scripts/"
  cd "$tmp/repo"
  git init -q
  git config user.name 'Hook Test'
  git config user.email 'hook-test@example.invalid'
  git config commit.gpgsign false
  git config core.hooksPath "$root/.githooks"
  printf '%s\n' 'zz-test-commit-denied' > blocked.txt
  git add blocked.txt
  if git commit -m 'test: denied reference' > "$tmp/output" 2>&1; then
    echo "FAIL pre-commit accepted denylisted reference"; exit 1
  fi
  # A scanner/setup failure is not evidence that the private-reference gate worked.
  if ! grep -Fq 'private-check: denylisted reference in: blocked.txt' "$tmp/output"; then
    echo "FAIL pre-commit refused for an unexpected reason"; cat "$tmp/output"; exit 1
  fi
  if git rev-parse --verify HEAD >/dev/null 2>&1; then
    echo "FAIL refused commit created HEAD"; exit 1
  fi
  echo "ok   pre-commit blocks denylisted reference"
  printf '%s\n' 'not a conventional message' > "$tmp/message"
  if bash "$root/.githooks/commit-msg" "$tmp/message" > "$tmp/output" 2>&1; then
    echo "FAIL commit-msg accepted non-Conventional message"; exit 1
  fi
  grep -Fq 'commit-msg: use Conventional Commits' "$tmp/output"
  echo "ok   commit-msg refuses non-Conventional message"
  printf '%s\n' 'test(harness): accept conventional message' > "$tmp/message"
  bash "$root/.githooks/commit-msg" "$tmp/message"
  echo "ok   commit-msg accepts Conventional message"
)
git_tests_status=$?
if (( git_tests_status != 0 )); then echo "FAIL Git hook tests (exit $git_tests_status)"; fail=1; fi

# pre-push: a failing unit test blocks the push, a passing one and the documented bypass let it through.
if command -v go >/dev/null; then
(
  set -e
  unset GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE GIT_COMMON_DIR
  tmp="$(mktemp -d)"
  trap 'rm -rf "$tmp"' EXIT
  git init -q --bare "$tmp/remote.git"
  mkdir "$tmp/repo"; cd "$tmp/repo"
  git init -q
  git config user.name 'Hook Test'; git config user.email 'hook-test@example.invalid'; git config commit.gpgsign false
  git remote add origin "$tmp/remote.git"
  printf 'module example.invalid/prepush\n\ngo 1.22\n' > go.mod
  printf 'package p\n\nfunc One() int { return 2 }\n' > p.go
  printf 'package p\n\nimport "testing"\n\nfunc TestOne(t *testing.T) {\n\tif One() != 1 {\n\t\tt.Fatal("want 1")\n\t}\n}\n' > p_test.go
  git add -A; git -c core.hooksPath=/dev/null commit -q -m 'test: red'
  git config core.hooksPath "$root/.githooks"
  export GOFLAGS=-mod=mod GOTOOLCHAIN=local
  if git push -q origin HEAD:refs/heads/main > "$tmp/output" 2>&1; then
    echo "FAIL pre-push accepted a failing unit test"; exit 1
  fi
  grep -Fq "pre-push: 'go test -short ./...' failed" "$tmp/output" || { echo "FAIL pre-push refused for an unexpected reason"; cat "$tmp/output"; exit 1; }
  ! git --git-dir="$tmp/remote.git" rev-parse --verify -q refs/heads/main >/dev/null || { echo "FAIL refused push reached the remote"; exit 1; }
  echo "ok   pre-push blocks a failing unit test"
  PGAIRLOCK_SKIP_PREPUSH=1 git push -q origin HEAD:refs/heads/bypass > "$tmp/output" 2>&1
  grep -Fq 'pre-push: skipped' "$tmp/output"
  echo "ok   pre-push bypass is explicit"
  printf 'package p\n\nfunc One() int { return 1 }\n' > p.go
  git add -A; git -c core.hooksPath=/dev/null commit -q -m 'fix: green'
  git push -q origin HEAD:refs/heads/main 2>/dev/null
  echo "ok   pre-push accepts passing build and tests"
)
prepush_status=$?
if (( prepush_status != 0 )); then echo "FAIL pre-push tests (exit $prepush_status)"; fail=1; fi
else
  echo "skip pre-push tests (go not installed)"
fi

# Registration check: the hook must be wired in .claude/settings.json for these tools.
for t in Write Edit MultiEdit Bash; do
  if jq -e --arg t "$t" '.hooks.PreToolUse[] | select(.matcher | test($t)) | .hooks[] | select(.command | test("guard.sh"))' "$root/.claude/settings.json" >/dev/null; then echo "ok   registered for $t"; else echo "FAIL not registered for $t"; fail=1; fi
done
exit $fail
