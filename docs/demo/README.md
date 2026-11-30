# Terminal demo

`docs/assets/demo.gif` and `docs/assets/demo.mp4` are recorded from `demo.tape` with [VHS](https://github.com/charmbracelet/vhs). Nothing is scripted or faked: every number on screen comes from a rehearsal that runs during the recording.

The demo shows:
1. `pgairlock lint` on a plain `CREATE INDEX` on `customer_interactions` (`V7__customer_idx.sql`);
2. `pgairlock rehearse` of that migration on clones of the lab template, which is red: the measured write stall exceeds the 200 ms budget;
3. `pgairlock prove --format md` showing the measured value next to the budget;
4. the fixed migration (`V8__customer_idx.sql`: `-- pgairlock:no-transaction`, `lock_timeout`, `CREATE INDEX CONCURRENTLY`), which rehearses green.

## Regenerate

Requirements: Docker and Go.

```sh
docs/demo/record.sh
```

The script:
- builds `pgairlock` for the Docker host architecture into `docs/demo/.bin/` (ignored by git);
- starts a separate lab Postgres 17 container, `pgairlock-demo-lab`, on `127.0.0.1:55433`, so it never touches your main lab;
- runs `pgairlock lab init --rows 5000000` (template `pgairlock_golden`, seed 42, plus the least-privilege lab roles);
- runs VHS (`ghcr.io/charmbracelet/vhs:v0.12.1`) in a container that shares the lab container's network namespace, so `pgairlock` reaches the lab on `127.0.0.1:5432` as the lab-only check requires.

Set `DEMO_ROWS` to change the table size. With fewer rows a plain index build can finish within the budget and the first rehearsal may not be red; the 5M-row template keeps the build well above 200 ms. Remove the lab with `docker rm -f pgairlock-demo-lab`.

After recording, update the caption in the root `README.md` with the numbers from `docs/demo/red.json` and `docs/demo/green.json` (written by the recording, ignored by git) and the date.

## Lint and diff demo

`docs/assets/lint-diff.gif` is recorded from `lint-diff.tape`. It needs no database: VHS runs with `--network none`. It shows:
1. `pgairlock lint` on `V7__customer_idx.sql` and `V9__customer_tier.sql` (`ADD COLUMN … NOT NULL`, `ADD CONSTRAINT … UNIQUE`), each finding with its `fix:` line;
2. `pgairlock diff old.sql new.sql`: the DDL derived from two schema dumps, with each statement's operation, lock and lint findings, and the one difference it does not derive.

```sh
docs/demo/record.sh lint-diff
```
