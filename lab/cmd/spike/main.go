// Command spike runs the measurement spike: migration scenarios on fresh
// clones of the lab template, observed by read and write probes.
package main

import (
	"context"
	"encoding/json"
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
	Runs          []RunResult `json:"runs"`
}

var targets = []probe.Target{
	{Kind: probe.Read, Table: "customer_interactions", Key: golden.SentinelID},
	{Kind: probe.Write, Table: "customer_interactions", Key: golden.SentinelID, Column: "kind"},
	{Kind: probe.Read, Table: "customers", Key: golden.SentinelID},
	{Kind: probe.Write, Table: "customers", Key: golden.SentinelID, Column: "name"},
}

func main() {
	dsn := flag.String("dsn", golden.DefaultDSN, "admin DSN (maintenance database postgres, loopback only)")
	template := flag.String("template", "pgairlock_golden", "lab template database")
	runs := flag.Int("runs", 3, "runs per scenario, each on a fresh clone")
	only := flag.String("scenarios", "", "comma-separated scenario IDs (default: all)")
	hold := flag.Duration("hold", 5*time.Second, "convoy hold time of session H")
	baseline := flag.Duration("baseline", 500*time.Millisecond, "probe time before the migration")
	tail := flag.Duration("tail", 500*time.Millisecond, "probe time after the migration")
	out := flag.String("out", "spike-results.json", "JSON results file")
	raw := flag.String("raw", "", "optional directory for raw per-sample JSON")
	flag.Parse()

	if err := run(*dsn, *template, *runs, *only, *hold, *baseline, *tail, *out, *raw); err != nil {
		fmt.Fprintln(os.Stderr, "spike:", err)
		os.Exit(1)
	}
}

func run(dsn, template string, runs int, only string, hold, baseline, tail time.Duration, out, raw string) error {
	ctx := context.Background()
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		return err
	}
	if err := golden.CheckLabHost(cfg.Host); err != nil {
		return err
	}
	admin, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return err
	}
	defer admin.Close(ctx)

	rep := Report{StartedAt: time.Now().UTC(), Template: template, IntervalMs: ms(probe.DefaultInterval),
		BaselineMs: ms(baseline), TailMs: ms(tail), HoldMs: ms(hold)}
	if err := admin.QueryRow(ctx, "SHOW server_version").Scan(&rep.ServerVersion); err != nil {
		return err
	}
	prefix := clone.Prefix + "spike_"
	if dropped, err := clone.CleanupStale(ctx, admin, prefix); err != nil {
		return err
	} else if len(dropped) > 0 {
		fmt.Fprintf(os.Stderr, "spike: dropped stale clones %v\n", dropped)
	}

	var want []string
	if only != "" {
		want = strings.Split(only, ",")
	}
	for _, sc := range scenarios {
		if want != nil && !slices.Contains(want, sc.ID) {
			continue
		}
		for i := 1; i <= runs; i++ {
			rr, series := runOne(ctx, admin, template, prefix, sc, i, env{hold: hold}, baseline, tail, &rep)
			rep.Runs = append(rep.Runs, rr)
			fmt.Fprintf(os.Stderr, "spike: %s run %d: %s\n", sc.ID, i, oneLine(rr))
			if raw != "" && series != nil {
				if err := writeJSON(filepath.Join(raw, fmt.Sprintf("%s-run%d.json", sc.ID, i)), series); err != nil {
					return err
				}
			}
		}
	}
	if err := writeJSON(out, rep); err != nil {
		return err
	}
	fmt.Print(markdown(rep))
	return nil
}

func runOne(ctx context.Context, admin *pgx.Conn, template, prefix string, sc scenario, i int, e env, baseline, tail time.Duration, rep *Report) (RunResult, []probe.Series) {
	wall := time.Now()
	name := fmt.Sprintf("%s%s_%d", prefix, strings.ToLower(sc.ID), i)
	rr := RunResult{Scenario: sc.ID, Run: i, Clone: name}
	c, err := clone.CreateFromTemplate(ctx, admin, template, name)
	if err != nil {
		rr.Error = err.Error()
		return rr, nil
	}
	defer func() {
		if err := clone.Drop(ctx, admin, name); err != nil {
			fmt.Fprintf(os.Stderr, "spike: drop %s: %v\n", name, err)
		}
	}()
	rr.CloneMs = ms(c.Duration)

	e.cfg = admin.Config().Copy()
	e.cfg.Database = name
	e.observer = admin
	if rep.Rows == 0 {
		if cc, err := pgx.ConnectConfig(ctx, e.cfg); err == nil {
			_ = cc.QueryRow(ctx, `SELECT reltuples::bigint FROM pg_class WHERE relname = 'customer_interactions'`).Scan(&rep.Rows)
			_ = cc.Close(ctx)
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
	series := r.Stop()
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
