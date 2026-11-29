#!/usr/bin/env bash
# PreToolUse guard for coding agents (Claude Code hook protocol: JSON on stdin; exit 2 = block, stderr goes back to the agent).
# 1) Blocks writes containing denylisted internal references (scripts/check-private.sh --stdin).
# 2) Blocks edits to the attack oracle (invariants and fixtures) and the regression tree.
set -uo pipefail
root="$(cd "$(dirname "$0")/../.." && pwd)"
input="$(cat)"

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
attack_oracle='pkg/engine/attack/([^/]+/)*(invariant[^/]*|bad\.sql|good\.sql|doc\.md|testdata/.*)'
protected="^(lab/regression/.*|$attack_oracle)$"
rel="${path#"$root"/}"
if [[ -n "$path" ]] && grep -Ei -q "$protected" <<<"$rel"; then
  echo "Blocked by guard: $rel is a protected gate (attack oracle or regression tree). Do not change gates to make checks pass; open an issue labelled needs-human." >&2
  exit 2
fi
# Shell matching remains advisory, not a shell interpreter. Check literal operands
# without evaluating expansions or executing commands. Keep the legacy matcher
# below as a backstop, except cp whose source/destination roles are checked here.
if [[ "$tool" == "Bash" ]] && ! python3 - "$root" "$text" <<'PYTHON'
import os
import re
import shlex
import sys

root, command = sys.argv[1:]
root = root.lower()

def protected(value):
    # Normalize literal absolute/relative operands, including //, /./ and /../.
    path = os.path.normpath(os.path.join(root, value)).lower()
    if path == root or root.startswith(path.rstrip("/") + "/"):
        return True
    if not path.startswith(root + "/"):
        return False
    rel = path[len(root) + 1:]
    if rel in {"lab", "pkg", "pkg/engine", "pkg/engine/attack"}:
        return True
    if rel == "lab/regression" or rel.startswith("lab/regression/"):
        return True
    if rel.startswith(("lab/", "pkg/engine/")) and any(c in rel for c in "*?["):
        return True
    if rel.startswith("pkg/engine/attack/"):
        parts = rel.split("/")
        if ("testdata" in parts or parts[-1].startswith("invariant")
                or parts[-1] in {"bad.sql", "good.sql", "doc.md"}):
            return True
        # Existing directories (including dotted names), explicit directory syntax,
        # and extensionless directory operands at any depth can contain an oracle.
        return (value.endswith("/") or os.path.isdir(path)
                or "." not in parts[-1])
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
            words = words[1:]
        elif name in {"sudo", "env", "command", "exec", "nohup", "nice"}:
            words = words[1:]
            while words and (words[0].startswith("-") or "=" in words[0]):
                option = words.pop(0)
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
    if name == "git":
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
  echo "Blocked by guard: shell command touches a protected gate path." >&2
  exit 2
fi
# Legacy shell matching: cd-relative writes and dynamic expansions remain heuristic.
# Strip literal absolute repo prefixes, then require a path-token boundary.
# Bare regression tree targets must match too (rm/checkout need no trailing slash).
shell_text="${text//"$root"\//}"
boundary="[[:space:]\"']"
segment="[^/[:space:]\"'|;&]+/"
oracle="pkg/engine/attack/($segment)*(invariant[^/[:space:]\"'|;&]*|bad\.sql|good\.sql|doc\.md|testdata(/[^[:space:]\"'|;&]*)?)"
# Directory operands can replace/remove the oracle without naming a protected file.
end="($|$boundary|[|;&])"
part="[^/[:space:]\"'|;&]+"
token="[^[:space:]\"'|;&]*"
directories="(lab(/regression)?/?|pkg/engine(/attack(/$part)?)?/?)"
globs="(lab/|pkg/engine/)$token[*?[]$token"
shell_protected="(lab/regression(/$token)?|$oracle|$directories|$globs)$end"
# Anchor command names, so e.g. grep rm <path> is still a read-only command.
mutation="(^|[|;&])[[:space:]]*(tee|sed[[:space:]]+-i|mv|rm|git[[:space:]]+(checkout|restore))[[:space:]]"
if [[ "$tool" == "Bash" ]] && grep -Ei -q "($mutation([^|;&]*$boundary)?[\"']*|>>?$boundary*)(\\./)?$shell_protected" <<<"$shell_text"; then
  echo "Blocked by guard: shell command touches a protected gate path." >&2
  exit 2
fi
exit 0
