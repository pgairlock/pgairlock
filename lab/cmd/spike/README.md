# Measurement spike

`lab/cmd/spike` runs the measurement scenarios (S1 plain index vs S2 `CONCURRENTLY`, S3 lock convoy vs S4 `lock_timeout`, …) on fresh clones of a lab template and prints a table plus a JSON report.

```sh
go run ./lab/cmd/spike -template pgairlock_golden_it_1m -runs 3 -out spike-results.json
```

## Tests

| Command | What runs | Where |
|---|---|---|
| `go test ./lab/cmd/spike` | unit tests (aggregation, censoring, options, table) | required `build + unit` |
| `go test -tags integration ./lab/cmd/spike` | behavior on the lab: a failing statement stops the run, a refused clone drop fails the run, an open connection does not block the drop, convoy early return | required `integration (all versions)` (one job per PostgreSQL 14 to 18) |
| `go test -tags integration,spike ./lab/cmd/spike` | the **measurement** assertions (S1 write stall vs the same run's noise floor and vs S2; S3 vs S4 convoy bounds) | informational `spike (informational)` job only |

The measurement tests assert timing separations, so their result depends on runner load: on a noisy shared runner the noise floor of an untouched table can reach hundreds of milliseconds. They are therefore not part of the required checks. The informational CI job runs them with `continue-on-error` and uploads the test log and the spike table as artifacts. Run them locally against a quiet lab:

```sh
PGAIRLOCK_TEST_DSN='postgres://postgres:lab@127.0.0.1:55432/postgres?sslmode=disable' \
  go test -tags integration,spike -count=1 -v ./lab/cmd/spike
```
