package rehearse

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/pgairlock/pgairlock/pkg/engine/attack"
	_ "github.com/pgairlock/pgairlock/pkg/engine/attack/catalog" // register catalog attacks
	"github.com/pgairlock/pgairlock/pkg/engine/clone"
	"github.com/pgairlock/pgairlock/pkg/engine/lint"
	_ "github.com/pgairlock/pgairlock/pkg/engine/lint/rules" // register lint rules
	"github.com/pgairlock/pgairlock/pkg/engine/load"
	"github.com/pgairlock/pgairlock/pkg/engine/pgcancel"
	"github.com/pgairlock/pgairlock/pkg/engine/plan"
	"github.com/pgairlock/pgairlock/pkg/engine/probe"
	"github.com/pgairlock/pgairlock/pkg/engine/script"
	"github.com/pgairlock/pgairlock/pkg/engine/source"
	"github.com/pgairlock/pgairlock/pkg/engine/workload"
	"github.com/pgairlock/pgairlock/pkg/proof"
)

// EngineVersion is recorded in the manifest.
//
// 0.2.0-dev: stall budgets are judged on lock waits (evaluation lock_wait/v1,
// spec 2026-12-01-lock-attributed-stalls); approvals of older proofs go stale.
const EngineVersion = "0.2.0-dev"

// DefaultBudgetMS is the default read and write stall budget per table (spike: 200 ms).
const DefaultBudgetMS = 200

// ErrLeftovers: databases with this change's clone prefix exist before the
// run. Nothing records them as ours, so the run stops instead of dropping them.
var ErrLeftovers = errors.New("rehearse: leftover clone databases")

// File is a migration file.
type File struct {
	Name string
	SQL  string
}

// Credential is a lab role and its password.
type Credential struct {
	User     string `json:"user"`
	Password string `json:"password"`
}

// Roles are the least-privilege lab roles: Rehearse owns the clone and runs
// migrations, attacks and the correctness trial; Probe runs the probes.
type Roles struct {
	Rehearse Credential
	Probe    Credential
}

// Options configures one rehearsal.
type Options struct {
	Roles       *Roles    // required: user SQL never runs as the admin
	Admin       *pgx.Conn // maintenance database of the lab server (postgres); holds the clone lease
	Template    string    // lab template (datistemplate, no connections)
	ChangeID    string    // CR-<n>
	Forward     File
	Undo        *File
	BudgetMS    int64 // read and write stall budget per table
	FixtureSeed int64 // seed the template was generated with (recorded)
	Warmup      time.Duration
	Settle      time.Duration
	HoldMS      int // ATK-005a reader hold
	Probe       probe.Options
	OldQueries  []attack.Query
	// Budgets overrides BudgetMS per invariant id.
	Budgets map[string]int64
	// Lease tunes the clone lease (TTL, takeover wait; tests). Server, holder
	// and connections are set by the engine.
	Lease func(*clone.Config)
	// StatementLog, when set, receives the SQL text of every statement the
	// engine sends to clones through its own connections (tests use it to
	// assert that no identifier breaks out of its quotes).
	StatementLog func(sql string)
	// Manifest, when set, is the manifest this rehearsal must run under
	// (from Manifest, possibly with budgets overlaid by the state store). Its
	// files and golden schema must match; its sha is the proof's manifest_sha.
	Manifest *proof.Manifest
	// Source, when set, is an execution script read from a migration tool's
	// layout (pkg/engine/source). It is rehearsed instead of Forward (which
	// stays empty; no undo) and written as manifest and proof v2, with its
	// facts as required invariants (sourceFacts).
	Source *source.Result
	// Transformations are the change request's declared expected data
	// transformations (part of the manifest).
	Transformations []proof.Transformation
	// Workload, when set, is the declared synthetic workload (from
	// workload.Load). Its sha and parameters are recorded in the manifest and
	// the performance trial, and the performance trial replays it (pkg/engine/load)
	// as the probe role from the warm-up through the migration. The replay is
	// observations only: stall budgets stay defined over the probe series.
	// Nil records the probes-only workload.
	Workload *workload.Config
	// Replay bounds the workload replay (statement_timeout, caps on workers,
	// rate and samples); zero values take the load package defaults.
	Replay load.Options
	// Adversary, when set, lets a model add attack runs after the catalog attacks (off by default).
	Adversary *AdversaryOptions
}

// ErrNoRoles is returned when the least-privilege lab roles are not configured.
var ErrNoRoles = errors.New("rehearse: lab roles not configured: migrations never run as the admin (run lab init)")

func (o *Options) checkRoles() error {
	if o.Roles == nil || o.Roles.Rehearse.User == "" || o.Roles.Probe.User == "" {
		return ErrNoRoles
	}
	if o.Admin != nil && (o.Roles.Rehearse.User == o.Admin.Config().User || o.Roles.Probe.User == o.Admin.Config().User) {
		return errors.New("rehearse: the lab roles must differ from the admin role")
	}
	return nil
}

func (o *Options) defaults() {
	if o.BudgetMS <= 0 {
		o.BudgetMS = DefaultBudgetMS
	}
	if o.Warmup <= 0 {
		o.Warmup = 500 * time.Millisecond
	}
	if o.Settle <= 0 {
		o.Settle = 500 * time.Millisecond
	}
	if o.Probe.Interval <= 0 {
		o.Probe.Interval = probe.DefaultInterval
	}
	if o.ChangeID == "" {
		o.ChangeID = "CR-1"
	}
}

// Result is the rehearsal outcome.
type Result struct {
	Proof    proof.Proof
	Manifest proof.Manifest
	Plan     plan.Plan
}

// book numbers observations O-1, O-2, … in the order they are recorded.
type book struct{ obs []proof.Observation }

func (b *book) add(o proof.Observation) string {
	o.ID = fmt.Sprintf("O-%d", len(b.obs)+1)
	b.obs = append(b.obs, o)
	return o.ID
}

func (b *book) since(n int) []string {
	var ids []string
	for _, o := range b.obs[n:] {
		ids = append(ids, o.ID)
	}
	return ids
}

// Run rehearses the forward file: a performance trial, a correctness trial
// and every required catalog attack, each on its own fresh clone, one clone at
// a time. The verdict is computed by proof.ComputeVerdict.
func Run(ctx context.Context, o Options) (Result, error) {
	o.defaults()
	if err := o.checkRoles(); err != nil {
		return Result{}, err
	}
	if err := proof.ValidateTransformations(o.Transformations); err != nil {
		return Result{}, fmt.Errorf("rehearse: %w", err)
	}
	r := &run{o: o, b: &book{}}
	prefix := clone.Prefix + strings.ToLower(strings.ReplaceAll(o.ChangeID, "-", "")) + "_"
	r.prefix = prefix
	if err := o.Admin.QueryRow(ctx, "SELECT current_setting($1)::int", "server_version_num").Scan(&r.serverVersion); err != nil {
		return Result{}, err
	}
	var (
		pl      plan.Plan
		undo    *plan.Plan
		p       proof.Proof
		env     attack.Env
		planned planned
		// required invariants of the migration source's facts
		factInvariants []proof.Invariant
	)
	// Every clone operation, trial and attack runs as a step of one lease:
	// validated under the fencing token, heartbeating while it runs.
	err := clone.WithLease(ctx, r.leaseConfig(), func(ctx context.Context, l *clone.Lease) error {
		r.lease = l
		if err := r.checkLeftovers(ctx); err != nil {
			return err
		}
		// Unqualified names mean public.<name> only if the migration session's
		// current_schemas(false) is exactly {public}; otherwise they stay unknown.
		popts, err := r.searchPath(ctx)
		if err != nil {
			return err
		}
		if pl, undo, err = o.buildPlan(popts); err != nil {
			return err
		}
		r.plan = pl
		// A bound manifest must describe this script before anything runs.
		if o.Manifest != nil {
			if err := checkScript(*o.Manifest, o.Source); err != nil {
				return err
			}
		}

		p = proof.Proof{Schema: proof.SchemaProofV1, Label: proof.Label, Evaluation: proof.EvalLockWaitV1,
			Change: proof.Change{Class: pl.ChangeClass(undo), ID: o.ChangeID, Files: []proof.ChangeFile{{Name: pl.File.Name, Transactional: pl.File.Transactional, SHA: pl.File.SHA}}}}
		if o.Source != nil {
			src, segs, sha, err := DescribeScript(*o.Source)
			if err != nil {
				return err
			}
			p.Schema, p.Change.Files = proof.SchemaProofV2, nil
			p.Change.Source, p.Change.Segments, p.Change.ScriptSHA = &src, segs, sha
		}
		for _, s := range pl.Statements {
			if len(s.Subjects) > 0 {
				p.Change.Statements = append(p.Change.Statements, s.Proof())
			}
			if s.Unknown {
				why := "statement " + fmt.Sprint(s.N) + " is not modeled by the plan (" + string(s.Kind) + ")"
				if s.Err != "" {
					why = fmt.Sprintf("statement %d does not parse: %s", s.N, s.Err)
				}
				subject, what := pl.File.Name, fmt.Sprintf("statement %d (line %d)", s.N, s.Line)
				if o.Source != nil { // a script names where the statement was written (M-AC5)
					subject, what = s.File, fmt.Sprintf("statement %d (%s:%d)", s.N, s.File, s.Line)
				}
				r.b.add(proof.Observation{Type: "plan_unknown_statement", Subject: subject, ScheduledAt: attack.Ts(time.Now()),
					StartedAt: attack.Ts(time.Now()), SHA: attack.SHA(s.SQL), Error: why})
				p.NotChecked = append(p.NotChecked, proof.NotChecked{What: what, Why: why})
			}
		}
		factInvariants = r.sourceFacts()

		env = r.env(undo, true)
		planned = planAttacks(pl, env)
		perf, err := r.performance(ctx)
		if err != nil {
			return err
		}
		corr, err := r.correctness(ctx)
		if err != nil {
			return err
		}
		p.Trials = []proof.Trial{perf, corr}
		if o.Manifest != nil {
			if err := checkBinding(*o.Manifest, o.Source, pl, undo, r.goldenSHA, o.Transformations, o.Workload); err != nil {
				return err
			}
		}
		for _, pa := range planned.runs {
			res, err := r.runAttack(ctx, env, pa)
			if err != nil {
				return err
			}
			p.Attacks = append(p.Attacks, res)
		}
		// The adversary's runs are lease steps too (runAttack makes their clones).
		if o.adversaryRuns() {
			if err := r.runAdversary(ctx, &p, env); err != nil {
				return fmt.Errorf("rehearse: adversary: %w", err)
			}
		}
		return nil
	})
	if err != nil {
		return Result{}, err
	}
	for _, id := range planned.missing {
		p.NotChecked = append(p.NotChecked, proof.NotChecked{What: id, Why: "required by the plan but not implemented in this engine version; the proof cannot be green"})
	}

	p.Invariants = append(r.invariants(p.Attacks), factInvariants...)
	if o.Source != nil {
		p.NotChecked = append(p.NotChecked, proof.NotChecked{What: o.Source.Source.Tool + " history table writes",
			Why: "pgairlock does not write the tool's schema history table; one row in a small table, it does not change the outcome of a migration (informational)"})
	}
	p.Observations = r.b.obs
	if !r.replayed {
		p.NotChecked = append(p.NotChecked, proof.NotChecked{What: "application workload replay (not run in v0.1)", Why: "the measured workload is the read and write probe series the stall budgets are defined over; informational, it does not change the verdict"})
	}
	p.NotChecked = append(p.NotChecked,
		proof.NotChecked{What: "declared column_dropped transformations", Why: "column_dropped declarations are not supported yet; every dropped column breaks data_preserved"},
		proof.NotChecked{What: "stall causes other than heavyweight-lock waits", Why: "stall budgets judge the probe backends' observed heavyweight-lock waits (evaluation lock_wait/v1); LWLock waits, buffer pins, I/O, CPU, client and network delay show only in probe_stall_ms, and lock waits shorter than the sampler resolution are not seen"},
	)
	p.AINotes = []proof.AINote{}
	if p.Runs == nil {
		p.Runs = []proof.Run{}
	}
	if nc := workloadNotChecked(o.Workload, o.Probe.Interval, r.replayed); nc != nil {
		p.NotChecked = append(p.NotChecked, *nc)
	}
	if nc := o.adversaryNotChecked(); nc != nil {
		p.NotChecked = append(p.NotChecked, *nc)
	}
	p.NotChecked = append(p.NotChecked, r.notChecked...)
	p.NotChecked = append(p.NotChecked, declaredNotChecked(o.Transformations, pl.Subjects())...)

	m := buildManifest(o, pl, undo, r.goldenSHA, r.serverVersion, planned)
	if o.Manifest != nil {
		m = *o.Manifest
	}
	sha, err := m.ManifestSHA()
	if err != nil {
		return Result{}, err
	}
	p.ManifestSHA = sha
	p.Warnings = append(append([]proof.Warning{}, r.warnings...), proof.StallWarnings(p)...)
	if o.Source != nil {
		for _, w := range o.Source.Source.Warnings { // read from the source, not measured: no observation to cite
			p.Warnings = append(p.Warnings, proof.Warning{What: w, Evidence: []string{}})
		}
	}
	p.Verdict = proof.ComputeVerdict(p)
	if p.ProofDigest, err = proof.Digest(p); err != nil {
		return Result{}, err
	}
	return Result{Proof: p, Manifest: m, Plan: pl}, nil
}

// workloadStats is the measured synthetic workload of a performance trial.
// In v0.1 the workload is the read and write probe series (the stall budgets
// are defined over them); application workload replay is not run.
type workloadStats struct {
	OfferedQPS, CompletedQPS float64
}

// probeWorkload measures the probe workload: offered QPS is the schedule (one
// probe per series per interval), completed QPS the successful samples over
// the span the series cover (earliest scheduled to latest finished).
func probeWorkload(series []probe.Series, interval time.Duration) workloadStats {
	var w workloadStats
	if len(series) == 0 || interval <= 0 {
		return w
	}
	w.OfferedQPS = float64(len(series)) * float64(time.Second) / float64(interval)
	var first, last time.Time
	ok := 0
	for _, s := range series {
		for _, smp := range s.Samples {
			if first.IsZero() || smp.ScheduledAt.Before(first) {
				first = smp.ScheduledAt
			}
			if end := smp.StartedAt.Add(smp.Duration); end.After(last) {
				last = end
			}
			if smp.Err == nil && !smp.LowerBound {
				ok++
			}
		}
	}
	if span := last.Sub(first); span > 0 {
		w.CompletedQPS = float64(ok) / span.Seconds()
	}
	return w
}

func (w workloadStats) offered() *proof.Number {
	n := proof.NumberFromFloat(w.OfferedQPS)
	return &n
}

func (w workloadStats) completed() *proof.Number {
	n := proof.NumberFromFloat(w.CompletedQPS)
	return &n
}

// env builds the attack environment. withRun wires the clone and migration hooks.
func (r *run) env(undo *plan.Plan, withRun bool) attack.Env {
	env := attack.Env{Plan: r.plan, BudgetMS: r.o.BudgetMS, Budgets: r.budgets(), Probe: r.o.Probe, Observer: r.o.Admin,
		Add: r.b.add, OldQueries: r.o.OldQueries, Undo: undo}
	if r.o.HoldMS > 0 {
		env.Params = proof.AttackParams{"hold_ms": float64(r.o.HoldMS)}
	}
	if withRun {
		env.Migrate = func(ctx context.Context, c *pgx.Conn) attack.Migration { return migrate(ctx, c, r.plan) }
		env.NewClone = func(ctx context.Context, purpose string) (*pgx.ConnConfig, func() error, error) {
			cfg, drop, _, err := r.newClone(ctx, purpose)
			return cfg, drop, err
		}
		env.ProbeConfig = r.probeConfig
		env.Twin = r.twin
		env.CompareData = r.compareData
		if undo != nil {
			env.MigrateUndo = func(ctx context.Context, c *pgx.Conn) attack.Migration { return migrate(ctx, c, *undo) }
		}
		env.Warn = func(what string, ev []string) {
			r.warnings = append(r.warnings, proof.Warning{What: what, Evidence: ev})
		}
		env.NotChecked = func(what, why string) { r.notChecked = append(r.notChecked, proof.NotChecked{What: what, Why: why}) }
	}
	return env
}

// budgets merges the manifest's budgets (when bound) with explicit overrides.
func (r *run) budgets() map[string]int64 {
	out := map[string]int64{}
	if r.o.Manifest != nil {
		for k, v := range r.o.Manifest.Budgets {
			out[k] = v
		}
	}
	for k, v := range r.o.Budgets {
		out[k] = v
	}
	return out
}

func (r *run) budget(id string) int64 {
	if v, ok := r.budgets()[id]; ok {
		return v
	}
	return r.o.BudgetMS
}

type plannedRun struct {
	attack  attack.Attack
	subject string
}

type planned struct {
	runs    []plannedRun
	refs    []proof.ComponentRef
	params  map[string]proof.AttackParams
	missing []string
}

// planAttacks lists the required catalog attacks with the parameters they will use.
func planAttacks(pl plan.Plan, env attack.Env) planned {
	out := planned{params: map[string]proof.AttackParams{}, refs: []proof.ComponentRef{}}
	for _, id := range requiredAttacks(pl) {
		a, ok := attack.Get(id)
		if !ok {
			out.missing = append(out.missing, id)
			continue
		}
		for _, subject := range a.Subjects(pl) {
			out.runs = append(out.runs, plannedRun{attack: a, subject: subject})
			key := id
			if subject != "" {
				key += "." + subject
			}
			out.params[key] = a.Params(env, subject)
		}
		out.refs = append(out.refs, proof.ComponentRef{ID: id, Version: "1"})
	}
	return out
}

// budgetInvariants lists the stall-budget invariant ids the plan requires.
func budgetInvariants(pl plan.Plan) []string {
	var out []string
	for _, s := range pl.Statements {
		for _, req := range s.Requires {
			if req != plan.ReadStall && req != plan.WriteStall {
				continue
			}
			for _, t := range s.Subjects {
				if id := req + "." + t; !slices.Contains(out, id) {
					out = append(out, id)
				}
			}
		}
	}
	return out
}

func buildManifest(o Options, pl plan.Plan, undo *plan.Plan, golden string, serverVersion int, pa planned) proof.Manifest {
	r := &run{o: o}
	m := proof.Manifest{Schema: proof.SchemaManifestV1, GoldenSchemaSHA: golden, FixtureSeed: o.FixtureSeed,
		WorkloadSHA: workloadSHA(o.Workload), Workload: declaredWorkload(o.Workload), Attacks: pa.refs, AttackRegistry: RegistryInputs().AttackRegistry, AttackParams: pa.params, Budgets: map[string]int64{},
		ServerVersionNum: serverVersion, EngineVersion: EngineVersion, Rules: []proof.ComponentRef{},
		Files: []proof.ManifestFile{{Name: pl.File.Name, Role: proof.RoleForward, Transactional: pl.File.Transactional, SHA: pl.File.SHA}}}
	for _, rule := range lint.Rules() {
		m.Rules = append(m.Rules, proof.ComponentRef{ID: rule.ID(), Version: rule.Version()})
	}
	if undo != nil {
		m.Files = append(m.Files, proof.ManifestFile{Name: undo.File.Name, Role: proof.RoleUndo, Transactional: undo.File.Transactional, SHA: undo.File.SHA})
	}
	for _, id := range budgetInvariants(pl) {
		m.Budgets[id] = r.budget(id)
	}
	// The adversary decides which extra attacks run, so its configuration is an input:
	// turning it on or switching models changes the manifest (and makes older proofs stale).
	if o.Adversary != nil {
		m.Attacks = append(m.Attacks, proof.ComponentRef{ID: "adversary", Version: o.Adversary.Label})
	}
	if len(o.Transformations) > 0 {
		m.ExpectedTransformations = proof.SortTransformations(o.Transformations)
	}
	if o.Workload != nil {
		m.QPS, m.Concurrency = o.Workload.OfferedQPS, o.Workload.Concurrency
	}
	if o.Source != nil {
		// DescribeScript cannot fail here: buildPlan already described the script.
		src, segs, sha, _ := DescribeScript(*o.Source)
		m.Schema, m.Files = proof.SchemaManifestV2, nil
		m.Source, m.Segments, m.ScriptSHA = &src, segs, sha
	}
	return m
}

// workloadSHA identifies the workload in the manifest and the performance
// trial: the declared workload's sha, or the probes-only workload.
func workloadSHA(wl *workload.Config) string {
	if wl == nil {
		return probesOnlyWorkload
	}
	return "sha256:" + wl.Sha()
}

// declaredWorkload is the recorded parameters of a declared workload (nil without one).
func declaredWorkload(wl *workload.Config) *proof.Workload {
	if wl == nil {
		return nil
	}
	w := &proof.Workload{Seed: wl.Seed, OfferedQPS: wl.OfferedQPS, Concurrency: wl.Concurrency, Mix: []proof.WorkloadQuery{}}
	for _, q := range wl.Mix {
		w.Mix = append(w.Mix, proof.WorkloadQuery{Name: q.Name, Weight: q.Weight})
	}
	return w
}

// workloadNotChecked says what a declared workload's replay did and did not
// check, or that it was recorded but not replayed.
func workloadNotChecked(wl *workload.Config, interval time.Duration, replayed bool) *proof.NotChecked {
	if wl == nil {
		return nil
	}
	if replayed {
		return &proof.NotChecked{What: "declared workload " + workloadSHA(wl) + " (replayed synthetically)",
			Why: fmt.Sprintf("the declared mix (seed %d, %d offered qps, concurrency %d, %d queries) was replayed open-loop on the clone as the probe role, one statement per query, during a baseline and the migration window; its results are workload_* observations only and do not change the verdict (stall budgets stay defined over the read and write probes, every %s). Not checked: production data shapes and volume, real concurrency and burst patterns, multi-statement transactions, connection pooling, and queries outside the declared mix",
				wl.Seed, wl.OfferedQPS, wl.Concurrency, len(wl.Mix), interval)}
	}
	return &proof.NotChecked{What: "declared workload " + workloadSHA(wl) + " (recorded, not replayed)",
		Why: fmt.Sprintf("the declared workload (seed %d, %d offered qps, concurrency %d, %d queries in the mix) is recorded in the manifest and the performance trial but not replayed: only the read and write probes ran, every %s; informational, it does not change the verdict",
			wl.Seed, wl.OfferedQPS, wl.Concurrency, len(wl.Mix), interval)}
}

// declaredNotChecked lists what the declarations leave unchecked: each
// column_changed column, and every declaration on a table the plan does not touch.
func declaredNotChecked(ts []proof.Transformation, subjects []string) []proof.NotChecked {
	var out []proof.NotChecked
	for _, t := range proof.SortTransformations(ts) {
		switch {
		case !slices.Contains(subjects, t.Table):
			out = append(out, proof.NotChecked{What: "declared " + t.Kind + " on " + t.Table, Why: "the plan does not touch this table; the declaration was not applied"})
		case t.Kind == proof.RowCountDelta:
			out = append(out, proof.NotChecked{What: "data of " + t.Table, Why: "declared row_count_delta: data_preserved is not compared for this table, so it cannot hold"})
		case t.Kind == proof.ColumnChanged:
			out = append(out, proof.NotChecked{What: "column " + t.Table + "." + t.Column, Why: "declared column_changed: excluded from data_preserved; every other column must match"})
		}
	}
	return out
}

// declaredDelta returns the declared row_count_delta of table, if any.
func declaredDelta(ts []proof.Transformation, table string) *int64 {
	for _, t := range ts {
		if t.Kind == proof.RowCountDelta && t.Table == table {
			return t.Delta
		}
	}
	return nil
}

// changedColumns drops the compared columns of table declared column_changed.
// A declaration names the column as it was before the migration (its identity),
// so it excludes exactly one identity, and never a column the migration loses:
// a dropped column stays broken unless declared column_dropped.
func changedColumns(ts []proof.Transformation, table string, maps []colMap) []colMap {
	return slices.DeleteFunc(maps, func(c colMap) bool {
		return c.State != colLost && slices.ContainsFunc(ts, func(t proof.Transformation) bool {
			return t.Kind == proof.ColumnChanged && t.Table == table && t.Column == c.Before
		})
	})
}

// checkBinding refuses a bound manifest whose files (or, for a migration
// source src, whose script: checkScript) or golden schema differ from what is rehearsed.
func checkBinding(m proof.Manifest, src *source.Result, pl plan.Plan, undo *plan.Plan, golden string, decl []proof.Transformation, wl *workload.Config) error {
	if err := checkScript(m, src); err != nil {
		return err
	}
	if src != nil {
		return checkInputs(m, golden, decl, wl)
	}
	want := []proof.ManifestFile{{Name: pl.File.Name, Role: proof.RoleForward, Transactional: pl.File.Transactional, SHA: pl.File.SHA}}
	if undo != nil {
		want = append(want, proof.ManifestFile{Name: undo.File.Name, Role: proof.RoleUndo, Transactional: undo.File.Transactional, SHA: undo.File.SHA})
	}
	if !slices.Equal(m.Files, want) {
		return fmt.Errorf("rehearse: manifest files %v do not match the rehearsed files %v", m.Files, want)
	}
	return checkInputs(m, golden, decl, wl)
}

// checkInputs refuses a bound manifest whose golden schema, declarations or workload differ.
func checkInputs(m proof.Manifest, golden string, decl []proof.Transformation, wl *workload.Config) error {
	if m.GoldenSchemaSHA != golden {
		return fmt.Errorf("rehearse: golden schema changed since the manifest was computed (%s, now %s)", m.GoldenSchemaSHA, golden)
	}
	if len(m.ExpectedTransformations)+len(decl) > 0 && !reflect.DeepEqual(proof.SortTransformations(m.ExpectedTransformations), proof.SortTransformations(decl)) {
		return errors.New("rehearse: manifest declared transformations do not match the rehearsed declarations")
	}
	if m.WorkloadSHA != workloadSHA(wl) || !reflect.DeepEqual(m.Workload, declaredWorkload(wl)) {
		return fmt.Errorf("rehearse: manifest workload %s does not match the rehearsed workload %s", m.WorkloadSHA, workloadSHA(wl))
	}
	return nil
}

// Manifest computes the manifest a rehearsal of o will run under, without
// rehearsing: files, golden schema hash (from a short-lived clone), fixture
// seed, workload, lint rule versions, attacks with their parameters, budgets per invariant,
// server and engine version.
func Manifest(ctx context.Context, o Options) (proof.Manifest, error) {
	o.defaults()
	if err := o.checkRoles(); err != nil {
		return proof.Manifest{}, err
	}
	o.Manifest = nil
	r := &run{o: o, b: &book{}, prefix: clone.Prefix + strings.ToLower(strings.ReplaceAll(o.ChangeID, "-", "")) + "_"}
	if err := o.Admin.QueryRow(ctx, "SELECT current_setting($1)::int", "server_version_num").Scan(&r.serverVersion); err != nil {
		return proof.Manifest{}, err
	}
	var (
		pl   plan.Plan
		undo *plan.Plan
	)
	err := clone.WithLease(ctx, r.leaseConfig(), func(ctx context.Context, l *clone.Lease) error {
		r.lease = l
		if err := r.checkLeftovers(ctx); err != nil {
			return err
		}
		// The same plan as Run: unqualified names resolve only on a confirmed {public} search path.
		popts, err := r.searchPath(ctx)
		if err != nil {
			return err
		}
		if pl, undo, err = o.buildPlan(popts); err != nil {
			return err
		}
		r.plan = pl
		cfg, drop, _, err := r.newClone(ctx, "manifest")
		if err != nil {
			return fmt.Errorf("rehearse: manifest clone: %w", err)
		}
		err = r.step(ctx, func(ctx context.Context) error {
			c, err := pgx.ConnectConfig(ctx, cfg)
			if err != nil {
				return err
			}
			defer c.Close(ctx)
			r.goldenSHA = schemaSHA(ctx, c)
			return nil
		})
		return errors.Join(err, drop())
	})
	if err != nil {
		return proof.Manifest{}, err
	}
	return buildManifest(o, pl, undo, r.goldenSHA, r.serverVersion, planAttacks(pl, r.env(undo, false))), nil
}

// probesOnlyWorkload identifies the v0.1 workload (the probe series) in the manifest and trial.
var probesOnlyWorkload = attack.SHA("pgairlock.workload/probes-only")

// WorkloadKindProbes is the subject of the workload_kind observation of a
// probes-only performance trial.
const WorkloadKindProbes = "probes"

type run struct {
	o             Options
	plan          plan.Plan
	b             *book
	prefix        string
	n             int
	serverVersion int
	goldenSHA     string
	perfProbes    map[string]attack.ProbeIDs // kind:table
	warnings      []proof.Warning
	unverified    map[string]string // table → unverified_column_change observation
	notChecked    []proof.NotChecked
	replayed      bool                 // the performance trial replayed the declared workload
	counts        map[string][]string  // table → row_count before/after ids (+ declared delta)
	sums          map[string][2]string // table → checksum before/after ids
	countOK       map[string]bool
	countMeasured map[string]bool
	sumMeasured   map[string]bool
	sumOK         map[string]bool
	lease         *clone.Lease
	ddl           string // touched tables, for the adversary's input
}

// leaseConfig is the clone lease of this lab server for this run.
func (r *run) leaseConfig() clone.Config {
	cfg := labLease(r.o.Admin, fmt.Sprintf("rehearse-%s-%d", strings.ToLower(r.o.ChangeID), time.Now().UnixNano()))
	if r.o.Lease != nil {
		r.o.Lease(&cfg)
	}
	return cfg
}

// labLease is the clone lease of admin's lab server (one row per host:port).
func labLease(admin *pgx.Conn, holder string) clone.Config {
	ac := admin.Config()
	return clone.Config{
		Server: fmt.Sprintf("%s:%d", ac.Host, ac.Port),
		Holder: holder,
		// A cancelled lease step (lost heartbeat, SIGINT) cancels the lab
		// statement on the server and keeps the lab connection usable.
		Connect: func(ctx context.Context) (*pgx.Conn, error) {
			return pgx.ConnectConfig(ctx, pgcancel.Server(admin.Config().Copy()))
		},
	}
}

// SweepWait bounds how long the startup sweep waits for the lease (it
// checks for a stale holder after SweepWait and gives up after twice that).
const SweepWait = 5 * time.Second

// Sweep is the startup sweep of admin's lab server: it takes the lab's clone
// lease, whose takeover drops the clone recorded by a crashed or expired
// holder and any recorded pending_drop (only a name with the clone prefix
// whose OID still matches the record), and releases it. Databases the lease
// table does not record are never dropped. A live holder is never fenced
// out: when the lease stays busy, Sweep returns clone.ErrLeaseTimeout and
// that holder's successor sweeps instead. tune may adjust the lease (tests).
func Sweep(ctx context.Context, admin *pgx.Conn, tune func(*clone.Config)) error {
	cfg := labLease(admin, fmt.Sprintf("sweep-%d", time.Now().UnixNano()))
	cfg.TakeoverWait = SweepWait
	cfg.WaitTimeout = 2 * SweepWait
	if tune != nil {
		tune(&cfg)
	}
	return clone.Sweep(ctx, cfg)
}

// step runs fn as one lease step (validated, heartbeating while it runs).
func (r *run) step(ctx context.Context, fn func(ctx context.Context) error) error {
	return r.lease.Step(ctx, func(ctx context.Context, _ *pgx.Conn) error { return fn(ctx) })
}

// runAttack creates the attack's clone(s) under the lease, runs the attack as
// one lease step (an attack can take longer than the takeover wait; the
// heartbeat keeps the lease), then drops the clone(s).
func (r *run) runAttack(ctx context.Context, base attack.Env, pa plannedRun) (proof.Attack, error) {
	env := base
	purpose := strings.ToLower(strings.ReplaceAll(pa.attack.ID(), "-", ""))
	if pa.attack.ID() == "ATK-004" {
		ref, work, d, err := r.twin(ctx, purpose)
		if err != nil {
			return proof.Attack{}, err
		}
		drop, used := d, false
		env.Twin = func(context.Context, string) (*pgx.ConnConfig, *pgx.ConnConfig, func() error, error) {
			if used {
				return nil, nil, nil, errors.New("rehearse: an attack gets one pair of clones")
			}
			used = true
			return ref, work, func() error { return nil }, nil
		}
		defer func() { _ = drop() }()
	} else {
		cfg, d, _, err := r.newClone(ctx, purpose)
		if err != nil {
			return proof.Attack{}, err
		}
		drop, used := d, false
		env.NewClone = func(context.Context, string) (*pgx.ConnConfig, func() error, error) {
			if used {
				return nil, nil, errors.New("rehearse: an attack gets one clone")
			}
			used = true
			return cfg, func() error { return nil }, nil
		}
		defer func() { _ = drop() }()
	}
	var res proof.Attack
	err := r.step(ctx, func(ctx context.Context) error {
		res = pa.attack.Run(ctx, env, pa.subject)
		return nil
	})
	return res, err
}

// newClone creates the next clone of the rehearsal, records clone_created_ms,
// hands the clone to the least-privilege roles (prepareClone) and returns a
// config that connects as the rehearse role. The admin connection only
// creates, prepares and drops the clone.
func (r *run) newClone(ctx context.Context, purpose string) (*pgx.ConnConfig, func() error, string, error) {
	r.n++
	name := fmt.Sprintf("%s%s_%d", r.prefix, purpose, r.n)
	c, err := r.lease.CreateClone(ctx, r.o.Template, name)
	if err != nil {
		return nil, nil, "", err
	}
	drop := r.recordedDrop(name, func() error { return r.lease.DropClone(context.Background(), name) })
	now := time.Now()
	r.b.add(proof.Observation{Type: "clone_created_ms", Subject: name, Value: attack.Num(float64(c.Duration.Microseconds()) / 1000),
		ScheduledAt: attack.Ts(now), StartedAt: attack.Ts(now), SHA: attack.SHA([]any{name, c.OID})})
	if err := r.lease.Step(ctx, func(ctx context.Context, lab *pgx.Conn) error {
		return prepareClone(ctx, lab, name, *r.o.Roles, r.o.sessionSchema(), r.plan.Subjects(), r.o.StatementLog)
	}); err != nil {
		return nil, nil, "", errors.Join(fmt.Errorf("rehearse: prepare clone %s: %w", name, err), drop())
	}
	return r.sessionConfig(name), drop, name, nil
}

// recordedDrop wraps the drop of clone name: a failed drop is recorded as a
// clone_drop_failed observation and a proof warning (issue #101), so the run
// reports it instead of leaving it for the next run's leftover check. The
// error is still returned; callers that ignore it lose nothing. Clones are
// dropped one at a time, like they are created.
func (r *run) recordedDrop(name string, drop func() error) func() error {
	return func() error {
		err := drop()
		if err != nil {
			now := attack.Ts(time.Now())
			id := r.b.add(proof.Observation{Type: "clone_drop_failed", Subject: name, ScheduledAt: now, StartedAt: now,
				SHA: attack.SHA([]any{name, err.Error()}), Error: err.Error()})
			r.warnings = append(r.warnings, proof.Warning{What: "clone " + name + " was not dropped: " + err.Error() +
				"; the next run reports it as a leftover", Evidence: []string{id}})
		}
		return err
	}
}

// sessionConfig connects to database name as the rehearse role. Trials and
// attacks derive every clone session from it (probes too, see probe.StartWith).
// A cancelled call cancels its statement on the server (pgcancel.Server):
// with the pgx default the call returns at once while a migration statement
// queued for a lock can still commit on the clone afterwards.
func (r *run) sessionConfig(name string) *pgx.ConnConfig {
	cfg := pgcancel.Server(r.o.Admin.Config().Copy())
	cfg.Database = name
	cfg.User, cfg.Password = r.o.Roles.Rehearse.User, r.o.Roles.Rehearse.Password
	return r.traced(cfg)
}

// twin creates a pristine reference clone and a work copy of it (CREATE
// DATABASE … TEMPLATE <reference>, under the same lease), both prepared for the
// least-privilege roles. drop removes the work copy, then the reference.
func (r *run) twin(ctx context.Context, purpose string) (*pgx.ConnConfig, *pgx.ConnConfig, func() error, error) {
	ref, dropRef, name, err := r.newClone(ctx, purpose)
	if err != nil {
		return nil, nil, nil, err
	}
	workName := name + "_w"
	dropWork := r.recordedDrop(workName, func() error {
		return r.lease.Step(context.Background(), func(ctx context.Context, lab *pgx.Conn) error {
			_, err := lab.Exec(ctx, "DROP DATABASE IF EXISTS "+pgx.Identifier{workName}.Sanitize()+" WITH (FORCE)")
			return err
		})
	})
	drop := func() error { return errors.Join(dropWork(), dropRef()) }
	// The work copy is made from the reference inside a lease step; the
	// reference is the clone recorded under the lease.
	if err := r.lease.Step(ctx, func(ctx context.Context, lab *pgx.Conn) error {
		if _, err := lab.Exec(ctx, clone.CreateDatabaseSQL(lab, workName, name)); err != nil {
			return fmt.Errorf("rehearse: twin %s: %w", workName, err)
		}
		return prepareClone(ctx, lab, workName, *r.o.Roles, r.o.sessionSchema(), r.plan.Subjects(), r.o.StatementLog)
	}); err != nil {
		return nil, nil, nil, errors.Join(err, drop())
	}
	work := ref.Copy()
	work.Database = workName
	return ref, work, drop, nil
}

// compareData compares row counts, checksums and column order of tables in ref and work.
func (r *run) compareData(ctx context.Context, refCfg, workCfg *pgx.ConnConfig, tables []string) []attack.TableData {
	var out []attack.TableData
	rc, err1 := pgx.ConnectConfig(ctx, refCfg)
	wc, err2 := pgx.ConnectConfig(ctx, workCfg)
	if err := errors.Join(err1, err2); err != nil {
		for _, t := range tables {
			out = append(out, attack.TableData{Table: t, Err: err})
		}
		if rc != nil {
			_ = rc.Close(ctx)
		}
		if wc != nil {
			_ = wc.Close(ctx)
		}
		return out
	}
	defer rc.Close(ctx)
	defer wc.Close(ctx)
	for _, t := range tables {
		d := attack.TableData{Table: t}
		refCols, pk, err := columns(ctx, rc, t)
		var workCols []string
		if err == nil {
			workCols, _, err = columns(ctx, wc, t)
		}
		if err == nil {
			cmp := intersect(refCols, workCols)
			d.RowsRef, d.SHARef, err = checksum(ctx, rc, ident(t), cmp, pk)
			if err == nil {
				d.RowsWork, d.SHAWork, err = checksum(ctx, wc, ident(t), cmp, pk)
			}
		}
		if err == nil {
			ro, e1 := physicalOrder(ctx, rc, t)
			wo, e2 := physicalOrder(ctx, wc, t)
			err = errors.Join(e1, e2)
			d.ColumnOrderDiffers = err == nil && !slices.Equal(ro, wo)
		}
		d.Err = err
		out = append(out, d)
	}
	return out
}

// existing keeps the tables that exist on the clone.
func existing(ctx context.Context, c *pgx.Conn, tables []string) []string {
	var out []string
	for _, t := range tables {
		var ok bool
		if err := c.QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL`, ident(t)).Scan(&ok); err == nil && ok {
			out = append(out, t)
		}
	}
	return out
}

// physicalOrder returns the live columns of table in attnum order.
func physicalOrder(ctx context.Context, c *pgx.Conn, table string) ([]string, error) {
	rows, err := c.Query(ctx, `SELECT attname FROM pg_attribute WHERE attrelid = $1::regclass AND attnum > 0 AND NOT attisdropped ORDER BY attnum`, ident(table))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// probeConfig returns cfg with the probe role's credentials.
func (r *run) probeConfig(cfg *pgx.ConnConfig) *pgx.ConnConfig {
	c := cfg.Copy()
	c.User, c.Password = r.o.Roles.Probe.User, r.o.Roles.Probe.Password
	return c
}

func (r *run) performance(ctx context.Context) (proof.Trial, error) {
	start := len(r.b.obs)
	cfg, drop, name, err := r.newClone(ctx, "perf")
	if err != nil {
		return proof.Trial{}, fmt.Errorf("rehearse: performance clone: %w", err)
	}
	defer func() { _ = drop() }()
	var t proof.Trial
	err = r.step(ctx, func(ctx context.Context) error {
		var e error
		t, e = r.performanceOn(ctx, cfg, name, start)
		return e
	})
	return t, err
}

// performanceOn is the performance trial on a prepared clone, inside one lease step.
func (r *run) performanceOn(ctx context.Context, cfg *pgx.ConnConfig, name string, start int) (proof.Trial, error) {
	var ws workloadStats // measured from the probe series below
	t := proof.Trial{Kind: proof.TrialPerformance, Clone: name, WorkloadSHA: workloadSHA(r.o.Workload), Workload: declaredWorkload(r.o.Workload), OfferedQPS: ws.offered(), CompletedQPS: ws.completed()}

	c, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return t, err
	}
	defer c.Close(ctx)
	r.goldenSHA = schemaSHA(ctx, c)

	subjects := existing(ctx, c, r.plan.Subjects()) // probes need the table and its sentinel row before the migration
	var pr *probe.Runner
	if len(subjects) > 0 {
		if pr, err = probe.StartWith(ctx, r.probeConfig(cfg), attack.Targets(subjects, probe.Read, probe.Write), r.o.Probe); err != nil {
			return t, fmt.Errorf("rehearse: probes: %w", err)
		}
	}
	// The lock sampler starts before the first judged sample (the warm-up
	// comes first) and stops after pr.Stop, when every sample has finished.
	var ls *attack.LockSampler
	warmStart := time.Now()
	if pr != nil {
		ls = attack.StartLockSampler(ctx, r.o.Admin.Config(), pr)
	}
	stopProbes := func() ([]probe.Series, attack.LockPolls) {
		series := pr.Stop()
		return series, ls.Stop()
	}
	var rp *load.Replayer
	if r.o.Workload != nil {
		if rp, err = r.startReplay(ctx, c, cfg); err != nil {
			if pr != nil {
				stopProbes()
			}
			return t, err
		}
	}
	if pr != nil || rp != nil {
		time.Sleep(r.o.Warmup) // warm-up window of the probes, baseline of the replay
	}
	if rp != nil {
		rp.Mark()
	}
	migStart := time.Now()
	m := migrate(ctx, c, r.plan)
	migEnd := time.Now()
	var replay load.Result
	if rp != nil {
		replay = rp.Stop() // the replay covers the migration window, not the settle
	}
	r.recordMigration(&t, m)
	r.perfProbes = map[string]attack.ProbeIDs{}
	var series []probe.Series
	if pr != nil {
		time.Sleep(r.o.Settle) // settle window of the probes
		var lp attack.LockPolls
		series, lp = stopProbes()
		for _, s := range series { // each series must cover the whole migration
			req := plan.ReadStall
			if s.Target.Kind == probe.Write {
				req = plan.WriteStall
			}
			budget := time.Duration(r.budget(req+"."+s.Target.Table)) * time.Millisecond
			tol := probe.CoverageTolerance(r.o.Probe.Interval, budget)
			r.perfProbes[string(s.Target.Kind)+":"+s.Target.Table] = attack.RecordProbeLocks(r.b.add, s, r.o.Probe.Interval, tol, budget, migStart, migEnd, lp)
		}
		recordLabNoise(r.b.add, series, warmStart, migStart)
	}
	// The v0.1 workload is the probe series: record its kind and measured rates.
	ws = probeWorkload(series, r.o.Probe.Interval)
	t.OfferedQPS, t.CompletedQPS = ws.offered(), ws.completed()
	now := attack.Ts(time.Now())
	sha := attack.SHA(series)
	r.b.add(proof.Observation{Type: "workload_kind", Subject: WorkloadKindProbes, Value: attack.Num(float64(len(series))), ScheduledAt: now, StartedAt: now, SHA: sha})
	r.b.add(proof.Observation{Type: "probe_offered_qps", Subject: WorkloadKindProbes, Value: attack.Num(ws.OfferedQPS), ScheduledAt: now, StartedAt: now, SHA: sha})
	r.b.add(proof.Observation{Type: "probe_completed_qps", Subject: WorkloadKindProbes, Value: attack.Num(ws.CompletedQPS), ScheduledAt: now, StartedAt: now, SHA: sha})
	if rp != nil {
		r.replayed = true
		r.recordReplay(&t, replay)
	}
	t.ObservationIDs = r.b.since(start)
	return t, nil
}

func (r *run) recordMigration(t *proof.Trial, m attack.Migration) {
	now := time.Now()
	// The outcome observations migration_completed is verified against (pkg/proof).
	last := m.Executed
	if !m.Completed {
		last = m.Statement
	}
	for _, o := range []struct {
		typ, subject string
		v            int
	}{
		{proof.ObsMigrationPlanned, r.plan.File.Name, m.Planned},
		{proof.ObsMigrationExecuted, r.plan.File.Name, m.Executed},
		{proof.ObsMigrationSQLState, m.SQLState, last},
	} {
		r.b.add(proof.Observation{Type: o.typ, Subject: o.subject, Value: attack.Num(float64(o.v)),
			ScheduledAt: attack.Ts(now), StartedAt: attack.Ts(now), SHA: attack.SHA([]any{o.typ, o.subject, o.v, r.plan.File.SHA})})
	}
	if m.Completed {
		t.MigrationCompleted = true
		r.b.add(proof.Observation{Type: "migration_ms", Subject: r.plan.File.Name, Value: attack.Num(float64(m.Duration.Microseconds()) / 1000),
			ScheduledAt: attack.Ts(now), StartedAt: attack.Ts(now), SHA: r.plan.File.SHA})
		return
	}
	t.MigrationError = fmt.Sprintf("statement %d failed: SQLSTATE %s: %s", m.Statement, m.SQLState, m.Error)
	if st := r.o.Source; st != nil && m.Statement > 0 && m.Statement <= len(st.Script.Statements()) {
		// A script names where the failing statement was written (M-AC5).
		o := st.Script.Statements()[m.Statement-1].Origin
		t.MigrationError = fmt.Sprintf("statement %d (migration %s, %s:%d) failed: SQLSTATE %s: %s", m.Statement, o.Migration, o.Path, o.Line, m.SQLState, m.Error)
	}
	r.b.add(proof.Observation{Type: "migration_failed", Subject: r.plan.File.Name, Value: attack.Num(float64(m.Statement)),
		ScheduledAt: attack.Ts(now), StartedAt: attack.Ts(now), SHA: r.plan.File.SHA, Error: t.MigrationError})
}

func (r *run) correctness(ctx context.Context) (proof.Trial, error) {
	start := len(r.b.obs)
	cfg, drop, name, err := r.newClone(ctx, "corr")
	if err != nil {
		return proof.Trial{}, fmt.Errorf("rehearse: correctness clone: %w", err)
	}
	defer func() { _ = drop() }()
	var t proof.Trial
	err = r.step(ctx, func(ctx context.Context) error {
		var e error
		t, e = r.correctnessOn(ctx, cfg, name, start)
		return e
	})
	return t, err
}

// correctnessOn is the correctness trial on a prepared clone, inside one lease step.
func (r *run) correctnessOn(ctx context.Context, cfg *pgx.ConnConfig, name string, start int) (proof.Trial, error) {
	seed := r.o.FixtureSeed
	t := proof.Trial{Kind: proof.TrialCorrectness, Clone: name, FixtureSeed: &seed}
	snap, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return t, err
	}
	defer snap.Close(ctx)
	mc, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return t, err
	}
	defer mc.Close(ctx)

	r.counts, r.sums, r.countOK, r.sumOK = map[string][]string{}, map[string][2]string{}, map[string]bool{}, map[string]bool{}
	r.countMeasured, r.sumMeasured = map[string]bool{}, map[string]bool{}
	type before struct {
		snapTable string
		cols, pk  []string
		count     int64
		err       error
	}
	bs := map[string]*before{}
	subjects := r.plan.Subjects()
	if r.o.adversaryRuns() {
		r.captureDDL(ctx, snap) // before the migration: the schema the change starts from
	}
	// A table the file creates does not exist before it: nothing of it is
	// measured before the migration (every query would fail with 42P01).
	created := r.plan.NewTables()
	for i, tbl := range subjects {
		b := &before{snapTable: fmt.Sprintf("pgairlock_snap_%d", i)}
		bs[tbl] = b
		if slices.Contains(created, tbl) {
			continue
		}
		if _, b.pk, b.err = columns(ctx, snap, tbl); b.err == nil {
			b.cols, b.err = physicalOrder(ctx, snap, tbl) // identity = attnum order before the migration
		}
		if b.err == nil {
			_, b.err = snap.Exec(ctx, "CREATE TEMP TABLE "+b.snapTable+" AS SELECT * FROM "+ident(tbl))
		}
		if b.err == nil {
			b.err = snap.QueryRow(ctx, "SELECT count(*) FROM "+b.snapTable).Scan(&b.count)
		}
	}
	m := migrate(ctx, mc, r.plan)
	r.recordMigration(&t, m)
	for _, tbl := range subjects {
		b := bs[tbl]
		now := attack.Ts(time.Now())
		var afterCount int64
		afterCols, aerr := physicalOrder(ctx, mc, tbl)
		if aerr == nil {
			aerr = mc.QueryRow(ctx, "SELECT count(*) FROM "+ident(tbl)).Scan(&afterCount)
		}
		if slices.Contains(created, tbl) {
			// Only the after count: rows_preserved and data_preserved have no
			// before side, so they stay unobserved (amber), with no failed query.
			r.counts[tbl] = []string{r.b.add(obsOrErr("row_count_after", tbl, float64(afterCount), attack.SHA(afterCount), now, aerr))}
			continue
		}
		cnt := []string{
			r.b.add(obsOrErr("row_count_before", tbl, float64(b.count), attack.SHA(b.count), now, b.err)),
			r.b.add(obsOrErr("row_count_after", tbl, float64(afterCount), attack.SHA(afterCount), now, aerr)),
		}
		var delta int64
		if d := declaredDelta(r.o.Transformations, tbl); d != nil {
			delta = *d
			typ, v := proof.ObsDeclaredRowsAdded, delta
			if delta < 0 {
				typ, v = proof.ObsDeclaredRowsRemoved, -delta
			}
			cnt = append(cnt, r.b.add(obsOrErr(typ, tbl, float64(v), attack.SHA(delta), now, nil)))
		}
		r.counts[tbl], r.countOK[tbl] = cnt, b.err == nil && aerr == nil && b.count+delta == afterCount
		r.countMeasured[tbl] = b.err == nil && aerr == nil
		if declaredDelta(r.o.Transformations, tbl) != nil {
			// The declared delta changes this table's data: data_preserved is not
			// compared (no checksum, so unobserved and amber; listed in not_checked).
			continue
		}

		var shaB, shaA string
		var nB, nA int64
		var errB, errA error = b.err, aerr
		var maps []colMap
		if errB == nil && errA == nil {
			maps = changedColumns(r.o.Transformations, tbl, mapColumns(r.plan, tbl, b.cols, afterCols))
			beforeExprs, afterExprs, beforeOrder, afterOrder := identityExprs(maps, b.pk)
			nB, shaB, errB = checksumExprs(ctx, snap, b.snapTable, beforeExprs, beforeOrder)
			nA, shaA, errA = checksumExprs(ctx, mc, ident(tbl), afterExprs, afterOrder)
		}
		sum := [2]string{}
		sum[0] = r.b.add(obsOrErr("table_checksum_before", tbl, float64(nB), shaB, now, errB))
		sum[1] = r.b.add(obsOrErr("table_checksum_after", tbl, float64(nA), shaA, now, errA))
		equal := errB == nil && errA == nil && shaB == shaA
		r.sums[tbl], r.sumOK[tbl] = sum, equal
		r.sumMeasured[tbl] = errB == nil && errA == nil
		if r.unverified == nil {
			r.unverified = map[string]string{}
		}
		// A recreated column with restored values is never held without a
		// declaration: unverified_column_change makes data_preserved amber.
		if equal {
			var rec []string
			for _, c := range maps {
				if c.State == colRecreated {
					rec = append(rec, c.Before)
				}
			}
			if len(rec) > 0 {
				r.unverified[tbl] = r.b.add(proof.Observation{Type: "unverified_column_change", Subject: tbl, ScheduledAt: now, StartedAt: now,
					SHA: attack.SHA(rec), Error: "column(s) " + strings.Join(rec, ", ") + " dropped and recreated with the same values; not verified without a declared transformation"})
			}
		}
	}
	t.ObservationIDs = r.b.since(start)
	return t, nil
}

func obsOrErr(typ, subject string, v float64, sha, ts string, err error) proof.Observation {
	o := proof.Observation{Type: typ, Subject: subject, ScheduledAt: ts, StartedAt: ts, SHA: sha}
	if err != nil {
		o.Error, o.SHA = err.Error(), attack.SHA(err.Error())
		return o
	}
	if !strings.HasPrefix(o.SHA, "sha256:") {
		o.SHA = attack.SHA(sha)
	}
	o.Value = attack.Num(v)
	return o
}

// invariants derives required invariants from the plan's requirements.
func (r *run) invariants(attacks []proof.Attack) []proof.Invariant {
	var out []proof.Invariant
	seen := map[string]bool{}
	add := func(inv proof.Invariant) {
		if !seen[inv.ID] {
			seen[inv.ID] = true
			out = append(out, inv)
		}
	}
	for _, s := range r.plan.Statements {
		for _, req := range s.Requires {
			for _, tbl := range s.Subjects {
				id := req + "." + tbl
				switch req {
				case plan.ReadStall, plan.WriteStall:
					kind := "read"
					if req == plan.WriteStall {
						kind = "write"
					}
					ids, ok := r.perfProbes[kind+":"+tbl]
					budget := r.budget(id)
					inv := proof.Invariant{ID: id, Required: true, BudgetMS: &budget, Status: proof.StatusUnobserved}
					if ok { // judged on the lock wait (lock_wait/v1), never on total latency
						inv.Evidence, inv.Status = ids.Evidence(), ids.LockStatus()
					}
					add(inv)
				case plan.RowsPreserved:
					c := r.counts[tbl]
					add(status(id, c[:], r.countMeasured[tbl], r.countOK[tbl]))
				case plan.DataPreserved:
					c := r.sums[tbl]
					inv := status(id, c[:], r.sumMeasured[tbl], r.sumOK[tbl])
					if u, ok := r.unverified[tbl]; ok {
						inv.Status, inv.Evidence = proof.StatusUnobserved, append(inv.Evidence, u)
					}
					add(inv)
				}
			}
		}
	}
	obs := map[string]proof.Observation{}
	for _, o := range r.b.obs {
		obs[o.ID] = o
	}
	for _, a := range attacks {
		if a.ID == "ATK-004" {
			// Per touched table: rollback_restores_data.<table> over the attack's checksum pair.
			byTable := map[string][]string{}
			var tables []string
			for _, id := range a.Evidence {
				o := obs[id]
				if o.Type == proof.ObsRollbackChecksumReference || o.Type == proof.ObsRollbackChecksumRestored {
					if _, ok := byTable[o.Subject]; !ok {
						tables = append(tables, o.Subject)
					}
					byTable[o.Subject] = append(byTable[o.Subject], id)
				}
			}
			for _, t := range tables {
				ev := byTable[t]
				inv := proof.Invariant{ID: "rollback_restores_data." + t, Required: true, Evidence: ev, Status: proof.StatusUnobserved}
				if len(ev) == 2 && obs[ev[0]].Error == "" && obs[ev[1]].Error == "" {
					inv.Status = proof.StatusBroken
					if obs[ev[0]].SHA == obs[ev[1]].SHA {
						inv.Status = proof.StatusHeld
					}
				}
				add(inv)
			}
		}
		if a.ID != "ATK-001" && a.ID != "ATK-003" && a.ID != "ATK-004" {
			continue
		}
		if a.ID == "ATK-004" && len(a.Evidence) == 0 {
			continue // inconclusive before measuring: the attack itself makes the proof amber
		}
		inv := proof.Invariant{ID: a.Invariant, Required: true, Evidence: slices.Clone(a.Evidence), Status: proof.StatusUnobserved}
		switch a.Status {
		case proof.AttackHeld:
			inv.Status = proof.StatusHeld
		case proof.AttackBroke:
			inv.Status = proof.StatusBroken
		}
		add(inv)
	}
	return out
}

// status: held when both measurements succeeded and agree, broken when they
// succeeded and differ, unobserved when either failed or is missing.
func status(id string, ev []string, measured, ok bool) proof.Invariant {
	inv := proof.Invariant{ID: id, Required: true, Status: proof.StatusBroken}
	for _, e := range ev {
		if e != "" {
			inv.Evidence = append(inv.Evidence, e)
		}
	}
	if ok {
		inv.Status = proof.StatusHeld
	}
	if !measured || len(inv.Evidence) < 2 { // a failed query observed nothing
		inv.Status = proof.StatusUnobserved
	}
	return inv
}

func requiredAttacks(p plan.Plan) []string {
	var out []string
	for _, s := range p.Statements {
		for _, req := range s.Requires {
			if strings.HasPrefix(req, "ATK-") && !slices.Contains(out, req) {
				out = append(out, req)
			}
		}
	}
	slices.Sort(out)
	return out
}

// migrate executes the plan's script exactly as authored: segments in order,
// each batch as exactly one simple-protocol call, a transaction segment
// between the BEGIN and COMMIT the tool sends. For a single file that is a
// transactional file as one batch between BEGIN and COMMIT, a no-transaction
// file statement by statement in autocommit. Nothing is injected.
func migrate(ctx context.Context, c *pgx.Conn, p plan.Plan) attack.Migration {
	start := time.Now()
	planned := len(p.Statements)
	fail := func(n, executed int, b *script.Batch, base int, err error) attack.Migration {
		m := attack.Migration{Statement: n, Error: err.Error(), Duration: time.Since(start), Planned: planned, Executed: executed,
			SQLState: "XX000"} // not a server error (e.g. a lost connection): internal_error
		var pe *pgconn.PgError
		if errors.As(err, &pe) {
			m.SQLState, m.Error = pe.Code, pe.Message
			// The server's error position names the statement exactly; the caller's
			// count of completed results is only the fallback (review of #283).
			if pe.Position > 0 && b != nil {
				if at := statementAt(*b, base, int(pe.Position)-1); at > 0 {
					m.Statement = at
				}
			}
		}
		if m.Statement == 0 {
			// No position: attribute the failure when only one statement touches a table.
			var only []int
			for _, s := range p.Statements {
				if len(s.Subjects) > 0 {
					only = append(only, s.N)
				}
			}
			if len(only) == 1 {
				m.Statement = only[0]
			}
		}
		if m.Statement > 0 && m.Statement <= len(p.Statements) {
			s := p.Statements[m.Statement-1]
			m.Origin = fmt.Sprintf("%s:%d", s.File, s.Line)
		}
		return m
	}
	if err := p.Script.Validate(); err != nil {
		return fail(0, 0, nil, 0, err)
	}
	if len(p.Script.Statements()) != planned { // never run something other than what was planned
		return fail(0, 0, nil, 0, fmt.Errorf("rehearse: the script has %d statements, the plan %d", len(p.Script.Statements()), planned))
	}
	executed, base := 0, 0 // statements completed; statements of the script before the batch
	for _, seg := range p.Script.Segments {
		if seg.Tx {
			if _, err := c.PgConn().Exec(ctx, "BEGIN").ReadAll(); err != nil {
				return fail(0, executed, nil, 0, err)
			}
		}
		for _, b := range seg.Batches {
			// One simple-protocol call: the server returns one result per completed statement.
			results, err := c.PgConn().Exec(ctx, b.SQL).ReadAll()
			if err != nil {
				if !seg.Tx {
					// The server returned one result per statement before the
					// failing one; the call completed nothing (a batch of several
					// statements is one implicit transaction and rolls back).
					return fail(base+min(len(results), len(b.Statements)-1)+1, executed, &b, base, err)
				}
				_, _ = c.PgConn().Exec(context.Background(), "ROLLBACK").ReadAll()
				// The server position wins in fail; without one, the batch and the
				// results it completed name the statement (review of #283).
				return fail(base+min(len(results), len(b.Statements)-1)+1, executed+len(results), &b, base, err)
			}
			// In a transaction segment the server's results count, as for a
			// transactional file; outside one every statement of the call completed.
			if seg.Tx {
				executed += len(results)
			} else {
				executed += len(b.Statements)
			}
			base += len(b.Statements)
		}
		if seg.Tx {
			if _, err := c.PgConn().Exec(ctx, "COMMIT").ReadAll(); err != nil {
				return fail(0, executed, nil, 0, err)
			}
		}
	}
	return attack.Migration{Completed: true, Duration: time.Since(start), Planned: planned, Executed: executed, SQLState: proof.SQLStateSuccess}
}

// statementAt maps a byte offset in the batch text to the script position of
// the statement containing it (base: statements of the script before the batch).
func statementAt(b script.Batch, base, off int) int {
	if off < 0 || off > len(b.SQL) {
		return 0
	}
	line := strings.Count(b.SQL[:off], "\n") + 1
	for i, s := range b.Statements {
		if line >= s.Line && line <= s.EndLine {
			return base + i + 1
		}
	}
	return 0
}

func ident(table string) string { return attack.QuoteTable(table) }

// checkLeftovers runs under the lease, after its takeover dropped any clone a
// previous holder recorded (by name and OID). Databases with this change's
// prefix that are still there were never recorded as ours: report them and
// stop, never drop them (clone.Leftovers is report-only).
//
// clone.Leftovers takes the clone advisory lock this lease already holds, so
// the same report-only listing runs on the lease's lab connection.
func (r *run) checkLeftovers(ctx context.Context) error {
	var left []string
	err := r.lease.Step(ctx, func(ctx context.Context, lab *pgx.Conn) error {
		rows, err := lab.Query(ctx, `SELECT datname FROM pg_database
			WHERE left(datname, length($1)) = $1 AND NOT datistemplate ORDER BY datname`, r.prefix)
		if err != nil {
			return err
		}
		left, err = pgx.CollectRows(rows, pgx.RowTo[string])
		return err
	})
	if err != nil {
		return fmt.Errorf("rehearse: leftovers: %w", err)
	}
	if len(left) > 0 {
		return fmt.Errorf("%w with prefix %s: %v; check and drop them by hand (DROP DATABASE <name>), then retry", ErrLeftovers, r.prefix, left)
	}
	return nil
}

// searchPath checks, on a short-lived clone as the migration session sees
// it, whether current_schemas(false) is exactly {public}. Only then do
// unqualified names in the plan resolve to public (plan.Options). The result
// is recorded as a search_path_schemas observation.
func (r *run) searchPath(ctx context.Context) (plan.Options, error) {
	cfg, drop, _, err := r.newClone(ctx, "path")
	if err != nil {
		return plan.Options{}, fmt.Errorf("rehearse: search path clone: %w", err)
	}
	var schemas []string
	// Every index of the clone before the file runs, with its table: the plan
	// models DROP INDEX of an existing index on its real table, and only a name
	// confirmed absent here may resolve to a table the file creates it on.
	indexes := map[string]string{}
	// Every constraint of the clone before the file runs (#248), keyed as
	// plan.Options.Constraints expects: a foreign key maps to its referenced
	// table, any other kind to "". The plan then models DROP CONSTRAINT of an
	// existing constraint, including the referenced table a foreign key locks.
	constraints := map[string]string{}
	c, err := pgx.ConnectConfig(ctx, cfg)
	if err == nil {
		err = c.QueryRow(ctx, "SELECT current_schemas(false)::text[]").Scan(&schemas)
		if err == nil {
			var rows pgx.Rows
			rows, err = c.Query(ctx, `SELECT n.nspname || '.' || ci.relname, tn.nspname || '.' || ct.relname
				FROM pg_index i
				JOIN pg_class ci ON ci.oid = i.indexrelid JOIN pg_namespace n ON n.oid = ci.relnamespace
				JOIN pg_class ct ON ct.oid = i.indrelid JOIN pg_namespace tn ON tn.oid = ct.relnamespace
				WHERE n.nspname NOT IN ('pg_catalog', 'information_schema') AND n.nspname NOT LIKE 'pg\_toast%'`)
			if err == nil {
				var name, table string
				_, err = pgx.ForEachRow(rows, []any{&name, &table}, func() error { indexes[name] = table; return nil })
			}
		}
		if err == nil {
			var rows pgx.Rows
			rows, err = c.Query(ctx, `SELECT tn.nspname || '.' || t.relname || '.' || k.conname,
					COALESCE(rn.nspname || '.' || r.relname, '')
				FROM pg_constraint k
				JOIN pg_class t ON t.oid = k.conrelid JOIN pg_namespace tn ON tn.oid = t.relnamespace
				LEFT JOIN pg_class r ON r.oid = k.confrelid AND k.contype = 'f'
				LEFT JOIN pg_namespace rn ON rn.oid = r.relnamespace
				WHERE k.conrelid <> 0 AND tn.nspname NOT IN ('pg_catalog', 'information_schema') AND tn.nspname NOT LIKE 'pg\_toast%'`)
			if err == nil {
				var key, ref string
				_, err = pgx.ForEachRow(rows, []any{&key, &ref}, func() error { constraints[key] = ref; return nil })
			}
		}
		_ = c.Close(ctx)
	}
	if derr := drop(); err == nil {
		err = derr
	}
	if err != nil {
		return plan.Options{}, fmt.Errorf("rehearse: search path: %w", err)
	}
	now := attack.Ts(time.Now())
	r.b.add(proof.Observation{Type: "search_path_schemas", Subject: "{" + strings.Join(schemas, ",") + "}",
		Value: attack.Num(float64(len(schemas))), ScheduledAt: now, StartedAt: now, SHA: attack.SHA(schemas)})
	return plan.Options{PublicSearchPath: len(schemas) == 1 && schemas[0] == "public", Indexes: indexes, IndexesComplete: true, Constraints: constraints}, nil
}
