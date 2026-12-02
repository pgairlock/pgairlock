#!/usr/bin/env bash
# PreToolUse guard for coding agents (Claude Code hook protocol: JSON on stdin; exit 2 = block, stderr goes back to the agent).
# 1) Blocks writes containing denylisted internal references (scripts/check-private.sh --stdin).
# 2) Blocks edits to the gates: the attack oracle (invariants, decisions, fixtures),
#    lint rule fixtures, the regression tree and the failure gallery. A file tool may
#    create a new gate file that origin/main does not have (#67), or files in a gallery
#    case directory that origin/main does not have (#246); shell commands never may.
set -uo pipefail
root="$(cd "$(dirname "$0")/../.." && pwd)"
input="$(cat)"
# Fold Unicode look-alikes before matching gates (#226): case-insensitive APFS opens
# U+212A (Kelvin sign) as "k" and U+017F (long s) as "s". NFKC + casefold also folds
# compatibility forms such as fullwidth letters (stricter than APFS, never looser).
# Arguments that are not valid UTF-8 round-trip through surrogateescape. Callers must fail closed (#273 review).
# Input goes through stdin, not argv: a large command must not hit the per-argument size limit (#273 review).
fold() { printf '%s' "$1" | python3 -c 'import sys, unicodedata as u; sys.stdin.reconfigure(errors="surrogateescape"); sys.stdout.reconfigure(errors="surrogateescape"); print(u.normalize("NFKC", u.normalize("NFKC", sys.stdin.read()).casefold()))'; }
fold_or_block() { fold "$1" || { echo "Blocked by guard: cannot normalize the path or command for the gate check." >&2; exit 2; }; }

tool="$(jq -r '.tool_name // ""' <<<"$input")"
case "$tool" in
  Write)            text="$(jq -r '.tool_input.content // ""' <<<"$input")";    path="$(jq -r '.tool_input.file_path // ""' <<<"$input")" ;;
  Edit)             text="$(jq -r '.tool_input.new_string // ""' <<<"$input")"; path="$(jq -r '.tool_input.file_path // ""' <<<"$input")" ;;
  MultiEdit)        text="$(jq -r '[.tool_input.edits[]?.new_string] | join("\n")' <<<"$input")"; path="$(jq -r '.tool_input.file_path // ""' <<<"$input")" ;;
  Bash)             text="$(jq -r '.tool_input.command // ""' <<<"$input")";    path="" ;;
  *) exit 0 ;;
esac

# Normalize file-tool paths lexically before checking scope and protected gates.
if [[ -n "$path" ]]; then
  if ! path="$(python3 - "$root" "$path" <<'PYTHON'
import os
import sys
root = os.path.normpath(sys.argv[1])
path = os.path.normpath(os.path.join(root, sys.argv[2]))
if os.path.commonpath([root.lower(), path.lower()]) != root.lower():
    sys.exit(1)
print(root + path[len(root):])
PYTHON
  )"; then
    echo "Blocked by guard: file-tool path leaves the repository." >&2
    exit 2
  fi
fi

if [[ -n "$text" ]]; then
  if ! printf '%s' "$text" | "$root/scripts/check-private.sh" --stdin; then
    echo "Blocked by guard: the change contains a denylisted internal reference. Keep repository content limited to the project itself." >&2
    exit 2
  fi
fi

# Anchor file paths after removing the repository root; nested lookalikes are editable.
attack_oracle='pkg/engine/attack/([^/]+/)*(invariant[^/]*|bad\.sql|good\.sql|doc\.md|decide\.go|testdata/.*)'
lint_fixtures='pkg/engine/lint/rules/([^/]+/)*(bad\.sql|good\.sql)'
# Keep in sync with scripts/check-gates.sh. lab/gallery/<case>/ is sealed per case directory (#246).
protected="^(lab/regression/.*|lab/gallery(/.*)?|$attack_oracle|$lint_fixtures)$"
rel="${path#"$root"/}"
folded_rel="$(fold_or_block "$rel")" || exit 2
# Git internals (refs, config, a worktree's .git file) decide what origin/main is, and
# so which gate files count as new: never writable through a file tool (PR #227).
if [[ -n "$path" ]] && grep -Eiq '(^|/)\.git(/|$)' <<<"$rel"$'\n'"$folded_rel"; then
  echo "Blocked by guard: $rel is inside Git internals, a protected gate (refs decide which gate files are new). Use git commands that do not move refs; open an issue labelled needs-human if you need this." >&2
  exit 2
fi
if [[ -n "$path" ]] && grep -Ei -q "$protected" <<<"$rel"$'\n'"$folded_rel"; then
  # Creation exemption (#67): allowed only for a gate file that origin/main does not
  # have, or (#246) for any file inside a gallery case directory that origin/main does
  # not have. Regression tree, testdata and files directly under lab/gallery/ never
  # qualify. Any doubt (no repository, no origin/main, symlinked path, Git error) blocks.
  if ! python3 - "$root" "$rel" <<'PYTHON'
import os
import re
import subprocess
import sys

root, rel = sys.argv[1:]
if os.environ.get("PGAIRLOCK_GUARD_NO_CREATE", "") not in ("", "0"):
    sys.exit(1)
# Gate file names are ASCII: a non-ASCII name that folds onto a gate is never "new" (#226).
if not rel.isascii():
    sys.exit(1)
folded = rel.casefold()
parts = folded.split("/")
creatable = (r"pkg/engine/attack/([^/]+/)*(invariant[^/]*|bad\.sql|good\.sql|doc\.md|decide\.go)"
             r"|pkg/engine/lint/rules/([^/]+/)*(bad\.sql|good\.sql)")
# A gallery case is sealed as a whole: the unit that must be new is lab/gallery/<case>/.
gallery = re.fullmatch(r"lab/gallery/([^/]+)/.+", folded)
if "testdata" in parts or not (gallery or re.fullmatch(creatable, folded)):
    sys.exit(1)
# A symlink anywhere in the path could alias an existing gate under a new name.
real_root = os.path.realpath(root)
if os.path.realpath(os.path.join(root, rel)) != os.path.join(real_root, rel):
    sys.exit(1)
# Ignore Git environment overrides and replace refs; name the remote-tracking ref
# in full so a branch or tag called origin/main cannot stand in for it.
env = {k: v for k, v in os.environ.items() if not k.startswith("GIT_")}
env["GIT_NO_REPLACE_OBJECTS"] = "1"
git = ["git", "--no-replace-objects", "-C", root]
try:
    commit = subprocess.run(git + ["rev-parse", "--verify", "--quiet", "refs/remotes/origin/main^{commit}"],
                            env=env, capture_output=True, text=True, check=True).stdout.strip()
    tree = subprocess.run(git + ["ls-tree", "-r", "-z", "--name-only", commit],
                          env=env, capture_output=True, check=True).stdout
except (OSError, subprocess.CalledProcessError):
    sys.exit(1)
if not commit:
    sys.exit(1)
# Compare case-insensitively: on a case-insensitive file system a differently
# cased name would overwrite the existing gate.
names = {name.decode("utf-8", "surrogateescape").casefold() for name in tree.split(b"\0") if name}
if gallery:
    case = "lab/gallery/" + gallery.group(1)
    sys.exit(1 if any(n == case or n.startswith(case + "/") for n in names) else 0)
sys.exit(1 if folded in names else 0)
PYTHON
  then
    echo "Blocked by guard: $rel is a protected gate (attack oracle, lint fixture, regression tree or gallery case). Do not change gates to make checks pass. A new gate file, or a file in a new gallery case directory, that origin/main does not have can be created with the Write tool; changing an existing one, or adding a file to an existing gallery case, needs an issue labelled needs-human." >&2
    exit 2
  fi
fi
# Shell matching remains advisory, not a shell interpreter. Check literal operands
# without evaluating expansions or executing commands. Keep the legacy matcher
# below as a backstop, except cp whose source/destination roles are checked here.
if [[ "$tool" == "Bash" ]] && ! python3 - "$root" "$text" <<'PYTHON'
import os
import re
import shlex
import sys

import subprocess
import unicodedata

def fold(value):
    # Same folding as the shell fold() above (#226).
    return unicodedata.normalize("NFKC", unicodedata.normalize("NFKC", value).casefold())

root, command = sys.argv[1:]
real_root = root
# Check every path both folded and as written (lower-cased, the rule before #226): folding must
# never unprotect a name, e.g. NFKC turns U+2100 into "a/c" (#273 review).
FOLDS = (fold, str.lower)
root = fold(root)

def git_dirs():
    # The repository's own Git directories; a worktree's live outside its root.
    env = {k: v for k, v in os.environ.items() if not k.startswith("GIT_")}
    try:
        out = subprocess.run(["git", "-C", real_root, "rev-parse", "--git-dir", "--git-common-dir"],
                             env=env, capture_output=True, text=True, check=True).stdout
    except (OSError, subprocess.CalledProcessError):
        return []
    dirs = []
    for line in out.splitlines():
        if line:
            full = os.path.join(real_root, line)
            dirs += [f(p) for f in FOLDS for p in (os.path.normpath(full), os.path.realpath(full))]
    return dirs

GIT_DIRS = git_dirs()

def git_internal(value):
    return any(_git_internal(value, f) for f in FOLDS)

def _git_internal(value, f):
    path = f(os.path.normpath(os.path.join(real_root, os.path.expanduser(value))))
    parts = path.split("/")
    if ".git" in parts or parts[-1] == ".gitconfig" or path.endswith("/git/config"):
        return True
    return any(path == d or path.startswith(d.rstrip("/") + "/") for d in GIT_DIRS)

# Config keys that can redirect origin, rewrite fetch refspecs or alias a blocked command.
RISKY_KEY = re.compile(r"(alias|remote|url|include|includeif|fetch|transfer|protocol|uploadpack|extensions)\.", re.I)

def check_git(args):
    # Commands that move or forge refs, or that let origin/main point elsewhere (PR #227).
    i = 0
    while i < len(args):
        arg = args[i]
        if arg in {"-c", "--config-env"} and i + 1 < len(args):
            if RISKY_KEY.match(args[i + 1]):
                raise ValueError("risky config")
            i += 2
        elif arg in {"-C", "--git-dir", "--work-tree", "--namespace", "--super-prefix",
                     "--list-cmds", "--attr-source"} and i + 1 < len(args):
            i += 2
        elif arg.startswith("--config-env=") and RISKY_KEY.match(arg.split("=", 1)[1]):
            raise ValueError("risky config")
        elif arg.startswith("-"):
            i += 1
        else:
            break
    if i >= len(args):
        return
    sub, rest = args[i].lower(), args[i + 1:]
    options = [a for a in rest if a.startswith("-")]
    if sub in {"update-ref", "symbolic-ref", "replace", "commit-tree", "fast-import",
               "filter-branch", "filter-repo"}:
        raise ValueError("ref writer")
    if sub == "branch":
        for a in options:
            if a in {"--force", "-M", "-C"} or (re.fullmatch(r"-[A-Za-z]+", a) and set(a[1:]) & set("fMC")):
                raise ValueError("forced branch")
    elif sub in {"fetch", "pull"}:
        valued = {"--depth", "--deepen", "--shallow-since", "--shallow-exclude", "-j", "--jobs",
                  "-o", "--server-option", "--negotiation-tip", "--filter", "-s", "--strategy",
                  "-X", "--strategy-option", "--recurse-submodules-default", "--submodule-prefix"}
        positional, j = [], 0
        while j < len(rest):
            a = rest[j]
            if a.startswith(("--refmap", "--upload-pack")) or a == "--upload-pack":
                raise ValueError("fetch refmap or upload-pack")
            if a in valued:
                j += 2
                continue
            if not a.startswith("-"):
                positional.append(a)
            j += 1
        if any(":" in a for a in positional[1:]):
            raise ValueError("explicit refspec")
    elif sub == "push":
        if any(a.startswith(("--receive-pack", "--exec")) for a in options):
            raise ValueError("push receive-pack")
        targets = [a.split("=", 1)[1] for a in options if a.startswith("--repo=")]
        positional = [a for a in rest if not a.startswith("-")]
        targets += positional[:1]
        for t in targets:
            if (t in {".", ".."} or t.startswith(("/", "./", "../", "~", "file:"))
                    or os.path.exists(os.path.join(real_root, t))):
                raise ValueError("push to a local repository")
    elif sub == "config":
        reads = {"--get", "--get-all", "--get-regexp", "--get-urlmatch", "-l", "--list", "get",
                 "list", "--get-color", "--get-colorbool"}
        if any(a in reads for a in rest):
            return
        if any(a in {"-e", "--edit"} for a in rest):
            raise ValueError("config edit")
        for a in rest:
            value = a.split("=", 1)[-1] if a.startswith("--") else a
            if RISKY_KEY.match(value) or git_internal(value) and a.startswith(("--file", "-f")):
                raise ValueError("risky config")
        for k, a in enumerate(rest[:-1]):
            if a in {"-f", "--file"} and git_internal(rest[k + 1]):
                raise ValueError("config file in Git internals")
    elif sub == "remote":
        positional = [a for a in rest if not a.startswith("-")]
        if positional and positional[0].lower() in {"add", "rename", "remove", "rm", "set-url",
                                                    "set-branches", "set-head"}:
            raise ValueError("remote change")

# Dynamic operands (expansions, substitutions) that may resolve into Git internals:
# fail closed when a command both writes and mentions Git internals.
DYNAMIC_GIT = re.compile(r"\.git\b|git-dir|git-common-dir|git-path|\bGIT_(DIR|COMMON_DIR|WORK_TREE)\b|refs/|packed-refs", re.I)
WRITES = re.compile(r">|\b(tee|cp|mv|sed|perl|rm|ln|install|rsync|dd|truncate|touch)\b")

def check_env_assignment(word):
    if re.match(r"GIT_CONFIG", word, re.I):
        raise ValueError("Git config from the environment")

def protected(value):
    return any(_protected(value, f) for f in FOLDS)

def _protected(value, f):
    root = f(real_root)
    if git_internal(value):
        return True
    # Normalize literal absolute/relative operands, including //, /./ and /../.
    # Match on the folded path; check existence on the path as written (#273 review).
    on_disk = os.path.normpath(os.path.join(real_root, value))
    path = f(os.path.normpath(os.path.join(real_root, value)))
    if path == root or root.startswith(path.rstrip("/") + "/"):
        return True
    if not path.startswith(root + "/"):
        return False
    rel = path[len(root) + 1:]
    if rel in {"lab", "pkg", "pkg/engine", "pkg/engine/attack",
               "pkg/engine/lint", "pkg/engine/lint/rules"}:
        return True
    if rel in {"lab/regression", "lab/gallery"} or rel.startswith(("lab/regression/", "lab/gallery/")):
        return True
    if rel.startswith(("lab/", "pkg/engine/")) and any(c in rel for c in "*?["):
        return True
    if rel.startswith("pkg/engine/attack/"):
        parts = rel.split("/")
        if ("testdata" in parts or parts[-1].startswith("invariant")
                or parts[-1] in {"bad.sql", "good.sql", "doc.md", "decide.go"}):
            return True
        # Existing directories (including dotted names), explicit directory syntax,
        # and extensionless directory operands at any depth can contain an oracle.
        return (value.endswith("/") or os.path.isdir(on_disk)
                or "." not in parts[-1])
    if rel.startswith("pkg/engine/lint/rules/"):
        # Lint rule fixtures, and directory operands that can contain them.
        if rel.split("/")[-1] in {"bad.sql", "good.sql"}:
            return True
        return (value.endswith("/") or os.path.isdir(on_disk)
                or "." not in rel.split("/")[-1])
    return False

def copy_targets(args):
    # Recognize the bounded cp grammar; unknown options fail closed, never
    # reinterpret an option argument as a safe destination.
    if any("$" in arg or "`" in arg for arg in args):
        raise ValueError("dynamic copy operand")
    operands, targets = [], []
    options = True
    i = 0
    while i < len(args):
        arg = args[i]
        if options and arg == "--":
            options = False
        elif options and arg in {"-t", "--target-directory"}:
            i += 1
            if i == len(args):
                raise ValueError("missing copy target")
            targets.append(args[i])
        elif options and arg.startswith("--target-directory="):
            targets.append(arg.split("=", 1)[1])
        elif options and arg.startswith("-t") and len(arg) > 2:
            targets.append(arg[2:])
        elif options and arg.startswith("-"):
            if not (re.fullmatch(r"-[aAbdfHhiLlnPpRrsTuvXx]+", arg)
                    or arg in {"--recursive", "--archive", "--force",
                               "--no-clobber", "--no-target-directory",
                               "--preserve", "--verbose"}):
                raise ValueError("unknown copy option")
        else:
            operands.append(arg)
        i += 1
    return targets or operands[-1:]

def check_words(words):
    if not words:
        return
    # Redirections are writes regardless of the command, including copy commands.
    clean = []
    i = 0
    while i < len(words):
        if re.fullmatch(r"[<>]+", words[i]) and ">" in words[i]:
            if i + 1 < len(words) and protected(words[i + 1]):
                raise ValueError("redirect")
            i += 2
        else:
            clean.append(words[i])
            i += 1
    words = clean
    # Peel command wrappers; their flags/assignments are not executable names.
    while words:
        name = os.path.basename(words[0]).lower()
        if re.match(r"^[A-Za-z_][A-Za-z_0-9]*=", words[0]):
            check_env_assignment(words[0])
            words = words[1:]
        elif name in {"sudo", "env", "command", "exec", "nohup", "nice"}:
            words = words[1:]
            while words and (words[0].startswith("-") or "=" in words[0]):
                option = words.pop(0)
                check_env_assignment(option)
                if option in {"-u", "-g", "-h", "-p", "-C", "--user",
                              "--group", "--chdir", "--unset"} and words:
                    words.pop(0)
        else:
            break
    if not words:
        return
    name, args = os.path.basename(words[0]).lower(), words[1:]
    if name in {"sh", "bash", "zsh", "dash"}:
        for i, arg in enumerate(args):
            if arg.startswith("-") and "c" in arg and i + 1 < len(args):
                check_shell(args[i + 1])
                return
    if name in {"export", "declare", "typeset", "readonly", "local", "set"}:
        for arg in args:
            check_env_assignment(arg)
    if name == "git":
        check_git(args)
        # Check subcommands even with global options such as -C / -c.
        if "apply" in args:
            raise ValueError("opaque patch")
        if not any(arg in {"rm", "mv", "checkout", "restore"} for arg in args):
            return
    elif name in {"tar", "unzip"}:
        # Archive members may name protected paths without a destination operand.
        # No archive content is trusted or extracted by this hook.
        raise ValueError("opaque archive")
    elif name == "cp":
        args = copy_targets(args)
    elif name == "find":
        if not any(arg in {"-delete", "-exec", "-execdir", "-ok", "-okdir"} for arg in args):
            return
    elif name in {"sed", "perl"}:
        if not any(arg.startswith("-") and "i" in arg for arg in args):
            return
    elif name not in {"rm", "mv", "tee", "rsync", "ln", "install"}:
        return
    # mv/rsync can mutate their sources; conservative checks include all operands.
    for arg in args:
        if protected(arg.split("=", 1)[-1] if arg.startswith("--") else arg):
            raise ValueError("protected operand")

def check_shell(text):
    if re.search(r"[$`]", text) and DYNAMIC_GIT.search(text) and WRITES.search(text):
        raise ValueError("dynamic operand may reach Git internals")
    lexer = shlex.shlex(text, posix=True, punctuation_chars=";&|()<>\n")
    lexer.whitespace_split = True
    lexer.commenters = ""
    # Newlines terminate commands rather than joining them as argument whitespace.
    lexer.whitespace = lexer.whitespace.replace("\n", "")
    words = []
    for token in lexer:
        if token == "\n" or all(c in ";&|()\n" for c in token):
            check_words(words)
            words = []
        else:
            words.append(token)
    check_words(words)

try:
    check_shell(command)
except (ValueError, RecursionError):
    sys.exit(1)
PYTHON
then
  echo "Blocked by guard: shell command touches a protected gate path, Git internals, or moves Git refs. Shell commands may not create or change gates or refs; create a new gate file with the Write tool, and open an issue labelled needs-human to change an existing one." >&2
  exit 2
fi
# Legacy shell matching: cd-relative writes and dynamic expansions remain heuristic.
# Strip literal absolute repo prefixes, then require a path-token boundary.
# Bare regression tree targets must match too (rm/checkout need no trailing slash).
shell_text=""
[[ "$tool" == "Bash" ]] && { shell_text="$(fold_or_block "${text//"$root"\//}")" || exit 2; shell_text="${text//"$root"\//}"$'\n'"$shell_text"; }
boundary="[[:space:]\"']"
segment="[^/[:space:]\"'|;&]+/"
oracle="(pkg/engine/attack/($segment)*(invariant[^/[:space:]\"'|;&]*|bad\.sql|good\.sql|doc\.md|decide\.go|testdata(/[^[:space:]\"'|;&]*)?)|pkg/engine/lint/rules/($segment)*(bad|good)\.sql)"
# Directory operands can replace/remove the oracle without naming a protected file.
end="($|$boundary|[|;&])"
part="[^/[:space:]\"'|;&]+"
token="[^[:space:]\"'|;&]*"
directories="(lab(/regression|/gallery)?/?|pkg/engine(/attack(/$part)?|/lint(/rules(/$part)?)?)?/?)"
globs="(lab/|pkg/engine/)$token[*?[]$token"
shell_protected="(lab/(regression|gallery)(/$token)?|$oracle|$directories|$globs)$end"
# Anchor command names, so e.g. grep rm <path> is still a read-only command.
mutation="(^|[|;&])[[:space:]]*(tee|sed[[:space:]]+-i|mv|rm|git[[:space:]]+(checkout|restore))[[:space:]]"
if [[ "$tool" == "Bash" ]] && grep -Ei -q "($mutation([^|;&]*$boundary)?[\"']*|>>?$boundary*)(\\./)?$shell_protected" <<<"$shell_text"; then
  echo "Blocked by guard: shell command touches a protected gate path. Shell commands may not create or change gates; create a new gate file with the Write tool, and open an issue labelled needs-human to change an existing one." >&2
  exit 2
fi
exit 0
