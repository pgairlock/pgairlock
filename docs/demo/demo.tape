# pgairlock terminal demo. Regenerate with docs/demo/record.sh (see docs/demo/README.md).
# Every number on screen is measured live on the lab during the recording.

Output docs/assets/demo.gif
Output docs/assets/demo.mp4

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
Type "export PS1='$ ' && cd docs/demo && rm -f red.json green.json && clear" Enter
Sleep 500ms
Show

# 1. A naive migration: lint flags it.
Type "cat V7__customer_idx.sql" Enter
Sleep 1s
Type "pgairlock lint V7__customer_idx.sql" Enter
Sleep 2.5s

# 2. Rehearse it on a clone of the lab template under load.
Type "pgairlock rehearse --file V7__customer_idx.sql --out red.json" Enter
Wait+Screen@60s /verdict (red|amber|green)/
Sleep 2s

# 3. The proof: measured write stall against the 200 ms budget.
Type "pgairlock prove --proof red.json --format md | sed -n '2,8p'" Enter
Sleep 4s
Type "clear" Enter

# 4. The fix: concurrent build outside a transaction.
Type "cat V8__customer_idx.sql" Enter
Sleep 1.5s
Type "pgairlock rehearse --file V8__customer_idx.sql --out green.json" Enter
Wait+Screen@60s /verdict (red|amber|green)/
Sleep 1.5s
Type "pgairlock prove --proof green.json --format md | grep -E 'GREEN|HELD|Got'" Enter
Sleep 5s
