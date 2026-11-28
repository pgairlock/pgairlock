// Command spike runs the measurement spike: migration scenarios on fresh
// clones of the lab template, observed by read and write probes.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/pgairlock/pgairlock/lab/golden"
	"github.com/pgairlock/pgairlock/pkg/engine/clone"
	"github.com/pgairlock/pgairlock/pkg/engine/probe"
)

// ProbeResult is the summary of one probe in one run.
type ProbeResult struct {
	Probe      string  `json:"probe"` // kind:table
	Samples    int     `json:"samples"`
	Errors     int     `json:"errors"`
	LowerBound bool    `json:"lower_bound"`
	MaxStallMs float64 `json:"max_stall_ms"`
	P95Ms      float64 `json:"p95_ms"`
	Gaps       int     `json:"gaps"`
	MaxGapMs   float64 `json:"max_gap_ms"`
	FirstError string  `json:"first_error,omitempty"`
}

// RunResult is one scenario run on one fresh clone.
type RunResult struct {
	Scenario string        `json:"scenario"`
	Run      int           `json:"run"`
	Clone    string        `json:"clone"`
	CloneMs  float64       `json:"clone_ms"`
	WallMs   float64       `json:"wall_ms"`
	Steps    []Step        `json:"steps"`
	Sync     *Sync         `json:"sync,omitempty"`
	Probes   []ProbeResult `json:"probes"`
	Error    string        `json:"error,omitempty"`
	// Complete is false when any expected probe is missing, has too few
	// samples, errors, timed out, has sampling gaps, or the run failed.
	Complete bool     `json:"complete"`
	Issues   []string `json:"issues,omitempty"`
}

// Report is the JSON output.
type Report struct {
	StartedAt     time.Time   `json:"started_at"`
	ServerVersion string      `json:"server_version"`
	Template      string      `json:"template"`
	Rows          int64       `json:"customer_interactions_rows_estimate"`
	IntervalMs    float64     `json:"probe_interval_ms"`
	BaselineMs    float64     `json:"baseline_ms"`
	TailMs        float64     `json:"tail_ms"`
	HoldMs        float64     `json:"hold_ms"`
	MinSamples    int         `json:"min_samples_per_probe"`
	Runs          []RunResult `json:"runs"`
}

var targets = []probe.Target{
	{Kind: probe.Read, Table: "customer_interactions", Key: golden.SentinelID},
	{Kind: probe.Write, Table: "customer_interactions", Key: golden.SentinelID, Column: "kind"},
	{Kind: probe.Read, Table: "customers", Key: golden.SentinelID},
	{Kind: probe.Write, Table: "customers", Key: golden.SentinelID, Column: "name"},
}

// expectedProbes lists the probe names every run must report.
func expectedProbes() []string {
	out := make([]string, 0, len(targets))
	for _, t := range targets {
		out = append(out, t.String())
	}
	return out
}

// options of one spike invocation.
type options struct {
	template       string
	runs           int
	only           []string
	hold           time.Duration
	baseline, tail time.Duration
	out, raw       string
	prefix         string // clone name prefix after clone.Prefix (default "spike_")
}

func main() {
	dsn := flag.String("dsn", golden.DefaultDSN, "admin DSN (maintenance database postgres on 127.0.0.1/localhost, lab port only)")
	labPort := flag.Int("lab-port", 0, "allowed lab port (default $PGAIRLOCK_LAB_PORT or 55432)")
	var o options
	flag.StringVar(&o.template, "template", "pgairlock_golden", "lab template database")
	flag.IntVar(&o.runs, "runs", 3, "runs per scenario, each on a fresh clone")
	only := flag.String("scenarios", "", "comma-separated scenario IDs (default: all)")
	flag.DurationVar(&o.hold, "hold", 5*time.Second, "convoy hold time of session H")
	flag.DurationVar(&o.baseline, "baseline", 500*time.Millisecond, "probe time before the migration")
	flag.DurationVar(&o.tail, "tail", 500*time.Millisecond, "probe time after the migration")
	flag.StringVar(&o.out, "out", "spike-results.json", "JSON results file")
	flag.StringVar(&o.raw, "raw", "", "optional directory for raw per-sample JSON")
	flag.Parse()
	if *only != "" {
		o.only = strings.Split(*only, ",")
	}

	ctx := context.Background()
	admin, err := golden.ConnectLab(ctx, *dsn, *labPort)
	if err == nil {
		defer admin.Close(ctx)
		err = run(ctx, admin, o)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "spike:", err)
		os.Exit(1)
	}
}

// selected validates the options and returns the scenarios to run, in catalog
// order: runs must be positive, every requested id must exist, and the
// selection must not be empty.
func (o options) selected() ([]scenario, error) {
	if o.runs <= 0 {
		return nil, fmt.Errorf("-runs must be > 0, got %d", o.runs)
	}
	if o.only == nil {
		return scenarios, nil
	}
	known := map[string]bool{}
	for _, s := range scenarios {
		known[s.ID] = true
	}
	for _, id := range o.only {
		if !known[id] {
			return nil, fmt.Errorf("unknown scenario %q in -scenarios", id)
		}
	}
	var out []scenario
	for _, s := range scenarios {
		if slices.Contains(o.only, s.ID) {
			out = append(out, s)
		}
	}
	if len(out) == 0 {
		return nil, errors.New("no scenario selected")
	}
	return out, nil
}

// minSamples is the fewest samples a probe must take in a run: a quarter of
// what the baseline and tail windows alone would give at the probe interval.
func minSamples(baseline, tail time.Duration) int {
	return max(1, int((baseline+tail)/probe.DefaultInterval)/4)
}

func run(ctx context.Context, admin *pgx.Conn, o options) error {
	selected, err := o.selected()
	if err != nil {
		return err
	}
	rep := Report{StartedAt: time.Now().UTC(), Template: o.template, IntervalMs: ms(probe.DefaultInterval),
		BaselineMs: ms(o.baseline), TailMs: ms(o.tail), HoldMs: ms(o.hold), MinSamples: minSamples(o.baseline, o.tail)}
	if err := admin.QueryRow(ctx, "SHOW server_version").Scan(&rep.ServerVersion); err != nil {
		return err
	}
	prefix := clone.Prefix + "spike_"
	if o.prefix != "" {
		prefix = clone.Prefix + o.prefix
	}
	// Leftover clones (e.g. from a killed run) are not recorded as ours, so the
	// spike never drops them: it reports them and stops before measuring.
	if left, err := clone.Leftovers(ctx, admin, prefix); err != nil {
		return err
	} else if len(left) > 0 {
		return fmt.Errorf("leftover databases with prefix %s: %v; check and drop them by hand (DROP DATABASE <name>), then retry", prefix, left)
	}
	for _, sc := range selected {
		for i := 1; i <= o.runs; i++ {
			rr, series := runOne(ctx, admin, o.template, prefix, sc, i, env{hold: o.hold}, o.baseline, o.tail, &rep)
			rep.Runs = append(rep.Runs, rr)
			fmt.Fprintf(os.Stderr, "spike: %s run %d: %s\n", sc.ID, i, oneLine(rr))
			if o.raw != "" && series != nil {
				if err := writeJSON(filepath.Join(o.raw, fmt.Sprintf("%s-run%d.json", sc.ID, i)), series); err != nil {
					return err
				}
			}
		}
	}
	if err := writeJSON(o.out, rep); err != nil {
		return err
	}
	fmt.Print(markdown(rep))
	var bad []string
	for _, r := range rep.Runs {
		if !r.Complete {
			bad = append(bad, fmt.Sprintf("%s run %d", r.Scenario, r.Run))
		}
	}
	if len(bad) > 0 {
		return fmt.Errorf("%d incomplete runs (%s); results written to %s", len(bad), strings.Join(bad, ", "), o.out)
	}
	return nil
}

func runOne(ctx context.Context, admin *pgx.Conn, template, prefix string, sc scenario, i int, e env, baseline, tail time.Duration, rep *Report) (rr RunResult, series []probe.Series) {
	wall := time.Now()
	name := fmt.Sprintf("%s%s_%d", prefix, strings.ToLower(sc.ID), i)
	rr = RunResult{Scenario: sc.ID, Run: i, Clone: name}
	// Named results: the deferred validation must see the final rr that is returned.
	defer func() { validate(&rr, &sc.Expect, expectedProbes(), minSamples(baseline, tail)) }()
	c, err := clone.CreateFromTemplate(ctx, admin, template, name)
	if err != nil {
		rr.Error = err.Error()
		return rr, nil
	}
	// Runs before the validation above: a failed drop is a run error.
	defer func() {
		if err := clone.Drop(ctx, admin, name); err != nil {
			rr.Error = joinErr(rr.Error, "drop clone: "+err.Error())
		}
	}()
	rr.CloneMs = ms(c.Duration)

	e.cfg = admin.Config().Copy()
	e.cfg.Database = name
	e.observer = admin
	if rep.Rows == 0 {
		if err := readRows(ctx, e.cfg, &rep.Rows); err != nil {
			rr.Error = joinErr(rr.Error, "read row estimate: "+err.Error())
		}
	}

	r, err := probe.Start(ctx, e.cfg, targets, probe.DefaultInterval, probe.DefaultStatementTimeout)
	if err != nil {
		rr.Error = err.Error()
		return rr, nil
	}
	time.Sleep(baseline) // baseline window for the probes, not synchronization
	steps, sync, err := sc.Run(ctx, e)
	time.Sleep(tail)
	series = r.Stop()
	rr.Steps, rr.Sync = steps, sync
	if err != nil {
		rr.Error = err.Error()
	}
	for _, s := range series {
		st := probe.Summarize(s.Samples, probe.DefaultInterval)
		pr := ProbeResult{Probe: s.Target.String(), Samples: st.Count, Errors: st.Errors, LowerBound: st.LowerBound,
			MaxStallMs: ms(st.MaxStall), P95Ms: ms(st.P95), Gaps: len(st.Gaps), MaxGapMs: ms(st.MaxGap)}
		for _, smp := range s.Samples {
			if smp.Err != nil {
				pr.FirstError = smp.Err.Error()
				break
			}
		}
		rr.Probes = append(rr.Probes, pr)
	}
	rr.WallMs = ms(time.Since(wall)) // before the deferred drop; drop time is not included
	return rr, series
}

func joinErr(a, b string) string {
	if a == "" {
		return b
	}
	return a + "; " + b
}

// readRows reads the planner row estimate of customer_interactions from the clone.
func readRows(ctx context.Context, cfg *pgx.ConnConfig, rows *int64) error {
	cc, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return err
	}
	defer cc.Close(ctx)
	return cc.QueryRow(ctx, `SELECT reltuples::bigint FROM pg_class WHERE relname = 'customer_interactions'`).Scan(rows)
}

// validate sets Complete and Issues: a run is complete only if it has no run
// error, its steps, outcome and synchronization match the scenario's
// expectation (when exp is non-nil), and every expected probe is present with
// enough samples, no errors, no timeout and no sampling gaps.
func validate(rr *RunResult, exp *Expect, expected []string, min int) {
	rr.Issues = nil
	if rr.Error != "" {
		rr.Issues = append(rr.Issues, "run error: "+rr.Error)
	}
	if exp != nil {
		rr.Issues = append(rr.Issues, checkExpect(*rr, *exp)...)
	}
	got := map[string]ProbeResult{}
	for _, p := range rr.Probes {
		got[p.Probe] = p
	}
	for _, name := range expected {
		p, ok := got[name]
		switch {
		case !ok:
			rr.Issues = append(rr.Issues, name+": missing")
			continue
		case p.Samples < min:
			rr.Issues = append(rr.Issues, fmt.Sprintf("%s: %d samples, want >= %d", name, p.Samples, min))
		}
		if p.Errors > 0 {
			rr.Issues = append(rr.Issues, fmt.Sprintf("%s: %d errors", name, p.Errors))
		}
		if p.LowerBound {
			rr.Issues = append(rr.Issues, name+": statement_timeout hit, stall is a lower bound")
		}
		if p.Gaps > 0 {
			rr.Issues = append(rr.Issues, fmt.Sprintf("%s: %d sampling gaps", name, p.Gaps))
		}
	}
	rr.Complete = len(rr.Issues) == 0
}

// checkExpect compares the executed steps and synchronization with the scenario's expectation.
func checkExpect(rr RunResult, exp Expect) []string {
	var issues []string
	if len(rr.Steps) != exp.Steps {
		issues = append(issues, fmt.Sprintf("%d steps executed, want %d", len(rr.Steps), exp.Steps))
	}
	for i, s := range rr.Steps {
		last := i == len(rr.Steps)-1 && len(rr.Steps) == exp.Steps
		switch {
		case last && exp.FinalSQLState != "" && s.SQLState != exp.FinalSQLState:
			issues = append(issues, fmt.Sprintf("final step: want SQLSTATE %s, got %q %s", exp.FinalSQLState, s.SQLState, s.Error))
		case last && exp.FinalSQLState != "":
			// expected failure
		case s.Error != "":
			issues = append(issues, fmt.Sprintf("step %d: unexpected error SQLSTATE %s: %s", i+1, s.SQLState, s.Error))
		}
	}
	if exp.LockWait && (rr.Sync == nil || !rr.Sync.LockWaitObserved) {
		issues = append(issues, "no lock wait observed: the conflict did not materialize")
	}
	return issues
}

func oneLine(rr RunResult) string {
	var b strings.Builder
	if rr.Error != "" {
		fmt.Fprintf(&b, "ERROR %s; ", rr.Error)
	}
	fmt.Fprintf(&b, "clone %.0fms", rr.CloneMs)
	for _, s := range rr.Steps {
		res := "ok"
		if s.Error != "" {
			res = s.SQLState
		}
		fmt.Fprintf(&b, "; step %.0fms %s", s.DurationMs, res)
	}
	for _, p := range rr.Probes {
		fmt.Fprintf(&b, "; %s max %.1f", p.Probe, p.MaxStallMs)
	}
	if !rr.Complete {
		fmt.Fprintf(&b, "; INCOMPLETE %v", rr.Issues)
	}
	return b.String()
}

func writeJSON(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o644)
}
