package rehearse

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/pgairlock/pgairlock/pkg/engine/attack"
	"github.com/pgairlock/pgairlock/pkg/engine/load"
	"github.com/pgairlock/pgairlock/pkg/proof"
)

// ReplaySubject is the subject of the replay-wide workload observations.
const ReplaySubject = "replay"

// startReplay lets the probe role run the declared mix's DML on the
// workload's hot tables of this clone (and advance their sequences) (it is not an owner, so DDL in a
// workload file fails with 42501), then starts the replay as that role.
// c is the clone owner's session.
func (r *run) startReplay(ctx context.Context, c *pgx.Conn, cfg *pgx.ConnConfig) (*load.Replayer, error) {
	prb := pgx.Identifier{r.o.Roles.Probe.User}.Sanitize()
	for _, t := range r.o.Workload.HotTables {
		var exists bool
		if err := c.QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL`, ident(t)).Scan(&exists); err != nil {
			return nil, fmt.Errorf("rehearse: workload table %s: %w", t, err)
		}
		if !exists {
			continue // the mix's queries on it fail and are counted by SQLSTATE
		}
		if _, err := c.Exec(ctx, "GRANT SELECT, INSERT, UPDATE, DELETE ON "+ident(t)+" TO "+prb); err != nil {
			return nil, fmt.Errorf("rehearse: grant workload on %s: %w", t, err)
		}
		if err := grantSequences(ctx, c, ident(t), prb); err != nil {
			return nil, fmt.Errorf("rehearse: grant workload sequences of %s: %w", t, err)
		}
	}
	rp, err := load.Start(ctx, r.probeConfig(cfg), *r.o.Workload, r.o.Replay)
	if err != nil {
		return nil, fmt.Errorf("rehearse: workload replay: %w", err)
	}
	return rp, nil
}

// tableSequences lists, quoted, the sequences an INSERT into the table may
// advance: those owned by its columns (serial/bigserial, deptype a; identity,
// deptype i) and those its column defaults reference (nextval('seq')).
const tableSequences = `
SELECT DISTINCT format('%I.%I', n.nspname, s.relname)
FROM pg_depend d
JOIN pg_class s ON s.oid = d.objid AND s.relkind = 'S'
JOIN pg_namespace n ON n.oid = s.relnamespace
WHERE d.classid = 'pg_class'::regclass AND d.refclassid = 'pg_class'::regclass
  AND d.refobjid = $1::regclass AND d.deptype IN ('a', 'i')
UNION
SELECT DISTINCT format('%I.%I', n.nspname, s.relname)
FROM pg_attrdef ad
JOIN pg_depend d ON d.classid = 'pg_attrdef'::regclass AND d.objid = ad.oid AND d.refclassid = 'pg_class'::regclass
JOIN pg_class s ON s.oid = d.refobjid AND s.relkind = 'S'
JOIN pg_namespace n ON n.oid = s.relnamespace
WHERE ad.adrelid = $1::regclass
ORDER BY 1`

// grantSequences lets role (quoted) call nextval/currval on the sequences
// of table (quoted), so a replayed INSERT that leaves a serial or defaulted
// column to its default is not refused with 42501. USAGE and SELECT only:
// setval (UPDATE) stays denied.
func grantSequences(ctx context.Context, c *pgx.Conn, table, role string) error {
	rows, err := c.Query(ctx, tableSequences, table)
	if err != nil {
		return err
	}
	seqs, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, seq := range seqs {
		if _, err := c.Exec(ctx, "GRANT USAGE, SELECT ON SEQUENCE "+seq+" TO "+role); err != nil {
			return err
		}
	}
	return nil
}

// recordReplay records the replay as observations of the performance trial
// (never with an error field: replay results do not change the verdict) and
// sets the trial's offered and completed QPS to the replay's.
//
// Subjects: "replay" for the replay as a whole; <query>@<phase> per query
// and phase (baseline: before the migration, migration: its window); and
// <query>@<phase>:<SQLSTATE> for each error code. Counts cover every query.
// Latencies are measured from each query's scheduled time and are only
// present when a query finished and at least one of its latencies was kept;
// workload_latency_samples says how many finished queries they cover when
// the sample cap left some out (0: percentiles omitted, named in the warning).
func (r *run) recordReplay(t *proof.Trial, res load.Result) {
	stats := res.Stats
	sha := attack.SHA(stats)
	completed := res.CompletedQPS()
	at := func(tm time.Time) string { return attack.Ts(tm) }
	add := func(typ, subject string, v float64, start time.Time) string {
		return r.b.add(proof.Observation{Type: typ, Subject: subject, Value: attack.Num(v), ScheduledAt: at(start), StartedAt: at(start), SHA: sha})
	}
	offeredID := add("workload_offered_qps", ReplaySubject, float64(res.QPS), res.Start)
	completedID := add("workload_completed_qps", ReplaySubject, completed, res.Start)
	add("workload_concurrency", ReplaySubject, float64(res.Concurrency), res.Start)
	add("workload_statement_timeout_ms", ReplaySubject, float64(r.replayTimeout().Milliseconds()), res.Start)
	var sampledEvidence, unsampled []string // unsampled: finished, but no latency kept
	if res.Unrecorded > 0 {
		sampledEvidence = append(sampledEvidence, add("workload_unrecorded", ReplaySubject, float64(res.Unrecorded), res.Start))
	}
	for _, s := range stats {
		start := res.Start
		if s.Phase == load.Migration {
			start = res.Mark
		}
		subject := s.Query + "@" + string(s.Phase)
		add("workload_queries", subject, float64(s.Finished), start)
		add("workload_dropped", subject, float64(s.Dropped), start)
		add("workload_errors", subject, float64(s.Finished-s.Succeeded), start)
		codes := make([]string, 0, len(s.Errors))
		for code := range s.Errors {
			codes = append(codes, code)
		}
		slices.Sort(codes)
		for _, code := range codes {
			add("workload_errors", subject+":"+code, float64(s.Errors[code]), start)
		}
		if s.Finished > 0 {
			if s.Sampled { // percentiles over this many of the finished queries
				id := add("workload_latency_samples", subject, float64(s.LatencySamples), start)
				if s.LatencySamples == 0 {
					// The cap ran out before this query/phase kept a latency:
					// its percentiles are unknown, not 0 ms, so none is recorded.
					unsampled = append(unsampled, subject)
					sampledEvidence = append(sampledEvidence, id)
					continue
				}
			}
			for _, l := range []struct {
				typ string
				d   time.Duration
			}{{"workload_latency_p50_ms", s.P50}, {"workload_latency_p95_ms", s.P95}, {"workload_latency_p99_ms", s.P99}} {
				add(l.typ, subject, float64(l.d.Microseconds())/1000, start)
			}
		}
	}
	if res.Unrecorded > 0 {
		what := fmt.Sprintf("workload replay: latency percentiles are sampled: %d finished queries past the sample cap are counted but not in the percentiles", res.Unrecorded)
		if len(unsampled) > 0 {
			what += fmt.Sprintf("; no latency was kept for %s, so its percentiles are omitted", strings.Join(unsampled, ", "))
		}
		r.warnings = append(r.warnings, proof.Warning{What: what, Evidence: sampledEvidence})
	}
	t.OfferedQPS, t.CompletedQPS = numPtr(float64(res.QPS)), numPtr(completed)
	if declared := r.o.Workload.OfferedQPS; res.QPS < declared || res.Concurrency < r.o.Workload.Concurrency {
		r.warnings = append(r.warnings, proof.Warning{What: fmt.Sprintf("workload replay capped: %d qps on %d connections (declared %d qps, concurrency %d)", res.QPS, res.Concurrency, declared, r.o.Workload.Concurrency), Evidence: []string{offeredID}})
	}
	// Under-delivery is a warning, never a color change (rehearsal spec, Workload).
	if completed < 0.95*float64(res.QPS) {
		r.warnings = append(r.warnings, proof.Warning{What: fmt.Sprintf("workload replay under-delivered: %.1f of %d offered qps completed", completed, res.QPS), Evidence: []string{offeredID, completedID}})
	}
}

func (r *run) replayTimeout() time.Duration {
	if r.o.Replay.Timeout > 0 {
		return r.o.Replay.Timeout
	}
	return load.DefaultTimeout
}

func numPtr(v float64) *proof.Number {
	n := proof.NumberFromFloat(v)
	return &n
}
