package attack

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/pgairlock/pgairlock/pkg/engine/plan"
	"github.com/pgairlock/pgairlock/pkg/engine/probe"
	"github.com/pgairlock/pgairlock/pkg/proof"
)

// Migration is the outcome of executing the forward file once, as authored.
type Migration struct {
	Completed bool
	Statement int    // failing statement (0 if unknown or none)
	Origin    string // path:line where the failing statement was written ("" if unknown or none)
	SQLState  string // of the failure; "00000" on success
	Error     string
	Duration  time.Duration
	Planned   int // statements the engine planned to send
	Executed  int // statements that completed
}

// Env is what the rehearsal gives an attack. Every attack gets its own clone.
type Env struct {
	Plan     plan.Plan
	BudgetMS int64 // default budget
	// Budgets overrides the budget per invariant id (e.g. read_stall_budget.public.t).
	Budgets map[string]int64
	Probe   probe.Options
	// NewClone creates a fresh clone for this attack and returns its config
	// (as the least-privilege rehearse role) and a drop function.
	NewClone func(ctx context.Context, purpose string) (*pgx.ConnConfig, func() error, error)
	// ProbeConfig returns cfg with the probe role's credentials.
	ProbeConfig func(cfg *pgx.ConnConfig) *pgx.ConnConfig
	// Observer is a connection outside the clone, for pg_stat_activity.
	Observer *pgx.Conn
	// Migrate executes the forward file as authored on conn.
	Migrate func(ctx context.Context, conn *pgx.Conn) Migration
	// Add records an observation and returns its id (O-n).
	Add func(proof.Observation) string
	// Params overrides catalog defaults (validated by the attack).
	Params proof.AttackParams
	// OldQueries is the previous-version query catalog (lab/queries/v1) for ATK-001.
	OldQueries []Query
	// Undo is the down migration (U file) for ATK-004, if any.
	Undo *plan.Plan
	// Twin creates two identical fresh clones from the template (a pristine
	// reference and a work copy), both as the rehearse role, and one drop function.
	Twin func(ctx context.Context, purpose string) (ref, work *pgx.ConnConfig, drop func() error, err error)
	// MigrateUndo executes the undo file as authored on conn.
	MigrateUndo func(ctx context.Context, conn *pgx.Conn) Migration
	// CompareData computes row counts and checksums (rehearsal spec definition,
	// columns present in both) of tables in ref and work.
	CompareData func(ctx context.Context, ref, work *pgx.ConnConfig, tables []string) []TableData
	// Warn records a proof warning; NotChecked records something outside the model.
	Warn       func(what string, evidence []string)
	NotChecked func(what, why string)
}

// TableData is the data comparison of one table between two clones.
type TableData struct {
	Table              string
	RowsRef, RowsWork  int64
	SHARef, SHAWork    string
	ColumnOrderDiffers bool
	Err                error
}

// Query is one previous-version application query.
type Query struct {
	ID  string
	SQL string
}

// Budget returns the budget for an invariant id.
func (e Env) Budget(invariant string) int64 {
	if v, ok := e.Budgets[invariant]; ok {
		return v
	}
	return e.BudgetMS
}

// Fixtures are an attack's documentation and its bad and good migrations.
type Fixtures struct {
	Doc, Bad, Good string
}

// Attack is a registered attack template.
type Attack interface {
	ID() string
	// Subjects returns the tables of the plan the attack runs on (empty: not applicable).
	Subjects(p plan.Plan) []string
	// Params returns the parameters a run on subject uses (catalog defaults,
	// with env.Params overrides); they are recorded in the manifest before the run.
	Params(env Env, subject string) proof.AttackParams
	// Invariant is the registered invariant id a run on subject checks; Run
	// records exactly this id. An attack without one cannot decide a status.
	Invariant(subject string) string
	Run(ctx context.Context, env Env, subject string) proof.Attack
	Fixtures() Fixtures
}

var (
	mu       sync.Mutex
	registry = map[string]Attack{}
)

// Register adds an attack; a duplicate id panics at init.
func Register(a Attack) {
	mu.Lock()
	defer mu.Unlock()
	if _, dup := registry[a.ID()]; dup {
		panic("attack: duplicate " + a.ID())
	}
	registry[a.ID()] = a
}

// Get returns a registered attack.
func Get(id string) (Attack, bool) {
	mu.Lock()
	defer mu.Unlock()
	a, ok := registry[id]
	return a, ok
}

// All returns registered attacks sorted by id.
func All() []Attack {
	mu.Lock()
	defer mu.Unlock()
	out := make([]Attack, 0, len(registry))
	for _, a := range registry {
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID() < out[j].ID() })
	return out
}

// Ts formats a time for observations.
func Ts(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

// SHA returns sha256:<hex> of v's JSON.
func SHA(v any) string {
	b, _ := json.Marshal(v)
	s := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(s[:])
}

func num(v float64) *proof.Number { n := proof.NumberFromFloat(v); return &n }

// Num returns an observation value.
func Num(v float64) *proof.Number { return num(v) }

// ProbeIDs are the observation ids recorded for one probe series.
type ProbeIDs struct {
	Stall  string // probe_stall_ms
	Extra  []string
	Max    float64
	Lower  bool
	Errors int
	Gaps   int
	// LockWait is the series' probe_lock_wait_ms (lock_wait/v1), Lock its
	// judgement against the budget and LockLowerMS its proven lower bound.
	LockWait    string
	Lock        probe.LockVerdict
	LockLowerMS float64
}

// Evidence returns the stall id, the lock-wait id if any, and error and gap ids.
func (p ProbeIDs) Evidence() []string {
	ev := []string{p.Stall}
	if p.LockWait != "" {
		ev = append(ev, p.LockWait)
	}
	return append(ev, p.Extra...)
}

// RecordProbe turns one probe series into observations: probe_stall_ms (the
// max stall of the series, stall = finished_at − scheduled_at), probe_error
// (count, with error text) and probe_gap (count) when non-zero. Errors and
// gaps carry an error field, so they can never make an invariant held.
func RecordProbe(add func(proof.Observation) string, s probe.Series, interval time.Duration) ProbeIDs {
	var out ProbeIDs
	var worst probe.Sample
	var worstStall time.Duration
	var firstErr string
	for _, smp := range s.Samples {
		stall := smp.StartedAt.Sub(smp.ScheduledAt) + smp.Duration
		if stall > worstStall {
			worstStall, worst = stall, smp
		}
		if smp.LowerBound {
			out.Lower = true
		}
		if smp.Err != nil {
			out.Errors++
			if firstErr == "" {
				firstErr = smp.Err.Error()
			}
		}
	}
	st := probe.Summarize(s.Samples, interval)
	out.Gaps = len(st.Gaps)
	out.Max = float64(worstStall.Microseconds()) / 1000
	sha := SHA(s.Samples)
	pk := proof.Probe(s.Target.Kind)
	if len(s.Samples) == 0 {
		out.Stall = add(proof.Observation{Type: "probe_stall_ms", Probe: pk, Subject: s.Target.Table, SHA: sha,
			ScheduledAt: Ts(time.Now()), StartedAt: Ts(time.Now()), Error: "no samples recorded"})
		out.Gaps = 1 // an empty series covers nothing
		return out
	}
	out.Stall = add(proof.Observation{Type: "probe_stall_ms", Probe: pk, Subject: s.Target.Table, Value: num(out.Max),
		LowerBound: out.Lower, ScheduledAt: Ts(worst.ScheduledAt), StartedAt: Ts(worst.StartedAt), SHA: sha})
	first := s.Samples[0]
	if out.Errors > 0 {
		out.Extra = append(out.Extra, add(proof.Observation{Type: "probe_error", Probe: pk, Subject: s.Target.Table,
			Value: num(float64(out.Errors)), ScheduledAt: Ts(first.ScheduledAt), StartedAt: Ts(first.StartedAt), SHA: sha, Error: firstErr}))
	}
	if out.Gaps > 0 {
		out.Extra = append(out.Extra, add(proof.Observation{Type: "probe_gap", Probe: pk, Subject: s.Target.Table,
			Value: num(float64(out.Gaps)), ScheduledAt: Ts(first.ScheduledAt), StartedAt: Ts(first.StartedAt), SHA: sha,
			Error: "sampling gaps: the probe did not cover every slot"}))
	}
	return out
}

// QuoteTable quotes a plan subject ("<schema>.<name>", as the parser
// qualified it) as a SQL identifier. Every migration-controlled table name in
// engine SQL goes through it, also where it is passed as a regclass parameter.
func QuoteTable(table string) string {
	return pgx.Identifier(strings.SplitN(table, ".", 2)).Sanitize()
}

// Targets returns a read and a write probe on the sentinel row of each table.
func Targets(tables []string, kinds ...probe.Kind) []probe.Target {
	var out []probe.Target
	for _, t := range tables {
		for _, k := range kinds {
			out = append(out, probe.Target{Kind: k, Table: t, Key: 0, Column: "id"})
		}
	}
	return out
}

// RecordProbeIn is RecordProbe for a series that must cover the window
// [start, end] (the migration): a hole longer than tolerance (see
// probe.CoverageTolerance) is a gap, recorded as an errored probe_gap observation.
//
// Stall and lateness are judged on the samples whose [scheduled_at,
// finished_at] intersects the window widened by tolerance (so the neighbours
// that cover a window shorter than the interval count), like ATK-005b's
// in-window split. Before and after the window the migration holds no lock,
// so a late or slow sample there (a client or host hiccup during warm-up or
// settle) can neither hide nor cause a stall of the migration; counting it
// flipped identical rehearsals between held, unobserved and broken under
// load. A probe error or a timed-out sample anywhere in the series still counts.
func RecordProbeIn(add func(proof.Observation) string, s probe.Series, interval, tolerance time.Duration, start, end time.Time) ProbeIDs {
	judged := judgedIn(s, tolerance, start, end)
	out := RecordProbe(add, judged, interval)
	if len(judged.Samples) == 0 {
		return out // already a gap
	}
	if hole := probe.Uncovered(s.Samples, start, end, tolerance); hole != "" {
		out.Gaps++
		out.Extra = append(out.Extra, add(proof.Observation{Type: "probe_gap", Probe: proof.Probe(s.Target.Kind), Subject: s.Target.Table,
			Value: num(1), ScheduledAt: Ts(start), StartedAt: Ts(start), SHA: SHA([]any{s.Samples, start, end}),
			Error: "the probe did not cover the migration window: " + hole}))
	}
	return out
}

// judgedIn returns the samples RecordProbeIn judges: those whose
// [scheduled_at, finished_at] intersects [start, end] widened by tolerance,
// and every errored or timed-out sample.
func judgedIn(s probe.Series, tolerance time.Duration, start, end time.Time) probe.Series {
	judged := probe.Series{Target: s.Target}
	for _, smp := range s.Samples {
		inWindow := !smp.ScheduledAt.After(end.Add(tolerance)) && !smp.StartedAt.Add(smp.Duration).Before(start.Add(-tolerance))
		if inWindow || smp.Err != nil || smp.LowerBound {
			judged.Samples = append(judged.Samples, smp)
		}
	}
	return judged
}
