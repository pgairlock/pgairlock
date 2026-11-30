# pgairlock lint and diff, offline (no database). Regenerate with docs/demo/record.sh lint-diff
# (see docs/demo/README.md). Every line on screen is real command output.

Output docs/assets/lint-diff.gif

Require pgairlock

Set Shell "bash"
Set FontSize 15
Set Width 1280
Set Height 760
Set Padding 16
Set TypingSpeed 25ms
Set Theme "Builtin Dark"
Set WindowBar Colorful

Hide
Type "export PS1='$ ' && cd docs/demo && clear" Enter
Sleep 500ms
Show

# 1. Lint two risky migrations: every finding comes with a fix line.
Type "cat V9__customer_tier.sql" Enter
Sleep 1s
Type "pgairlock lint V7__customer_idx.sql V9__customer_tier.sql" Enter
Sleep 7s
Type "clear" Enter

# 2. Diff two schema dumps: derived DDL, its plan (operation, lock) and lint findings.
Type "pgairlock diff old.sql new.sql" Enter
Sleep 8s
