package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/pgairlock/pgairlock/internal/engineadapter"
	"github.com/pgairlock/pgairlock/pkg/engine/attack"
	"github.com/pgairlock/pgairlock/pkg/engine/lint"
	_ "github.com/pgairlock/pgairlock/pkg/engine/lint/rules" // register lint rules
	"github.com/pgairlock/pgairlock/pkg/engine/parse"
	"github.com/pgairlock/pgairlock/pkg/engine/plan"
	"github.com/pgairlock/pgairlock/pkg/engine/rehearse"
	"github.com/pgairlock/pgairlock/pkg/proof"
)

// Variant names.
const (
	VarIncident = "incident"
	VarFixed    = "fixed"
)

// Run is one rehearsal of one variant of a case.
type Run struct {
	Case     string
	Variant  string // incident | fixed
	N        int    // 1-based run number (pass^3 for timing expectations)
	Template string
	BudgetMS int64
	Forward  rehearse.File
	Undo     *rehearse.File
	Queries  []attack.Query
}

// Rehearser rehearses one run and returns its proof.
type Rehearser func(ctx context.Context, r Run) (proof.Proof, error)

// Sink receives every proof (test artifacts); may be nil.
type Sink func(r Run, p proof.Proof)

// passK is how many fresh-clone rehearsals a timing-based expectation needs:
// every one must satisfy it (pass^3, as in the attacks spec).
const passK = 3

// Check lints and rehearses both variants of a reproducible case and returns
// every unmet expectation, each naming the case, the variant and what is missing.
func Check(ctx context.Context, c *Case, reh Rehearser, sink Sink) []error {
	if !c.Reproducible {
		return nil
	}
	var errs []error
	for _, v := range []struct {
		name string
		v    *Variant
	}{{VarIncident, c.Incident}, {VarFixed, c.Fixed}} {
		errs = append(errs, checkVariant(ctx, c, v.name, v.v, reh, sink)...)
	}
	return errs
}

func checkVariant(ctx context.Context, c *Case, name string, v *Variant, reh Rehearser, sink Sink) []error {
	errf := func(format string, a ...any) error {
		return fmt.Errorf("case %s, %s (%s): %s", c.ID, name, v.File, fmt.Sprintf(format, a...))
	}
	run := Run{Case: c.ID, Variant: name, Template: c.Template.Name, BudgetMS: c.BudgetMS}
	var err error
	if run.Forward, err = readFile(c.Dir, v.File); err != nil {
		return []error{errf("%v", err)}
	}
	if v.Undo != nil {
		u, err := readFile(c.Dir, *v.Undo)
		if err != nil {
			return []error{errf("%v", err)}
		}
		run.Undo = &u
	}
	if v.Queries != nil {
		if run.Queries, err = engineadapter.LoadQueries(filepath.Join(c.Dir, "queries")); err != nil {
			return []error{errf("queries: %v", err)}
		}
	}
	var errs []error
	reported := lintCodes(run.Forward)
	for _, code := range v.Expect.Lint {
		if !slices.Contains(reported, code) {
			errs = append(errs, errf("lint rule %s is no longer reported (reported: %v)", code, reported))
		}
	}
	runs := 1
	if v.Expect.timing() {
		runs = passK
	}
	for i := 1; i <= runs; i++ {
		run.N = i
		p, err := reh(ctx, run)
		if err != nil {
			errs = append(errs, errf("run %d/%d: rehearsal failed: %v", i, runs, err))
			continue
		}
		if sink != nil {
			sink(run, p)
		}
		for _, e := range checkProof(c, v.Expect, p) {
			errs = append(errs, errf("run %d/%d: %v", i, runs, e))
		}
	}
	return errs
}

func readFile(dir, name string) (rehearse.File, error) {
	b, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		return rehearse.File{}, err
	}
	return rehearse.File{Name: name, SQL: string(b)}, nil
}

// lintCodes returns the active (not ignored) rule codes reported for f.
func lintCodes(f rehearse.File) []string {
	var out []string
	for _, fd := range lint.Active(lint.Run(plan.Build(parse.ParseFile(f.Name, f.SQL)), lint.Rules())) {
		if !slices.Contains(out, fd.Rule) {
			out = append(out, fd.Rule)
		}
	}
	return out
}

// checkProof asserts the verdict and every expected break with its evidence.
// Absolute numbers are not asserted; min_margin is.
func checkProof(c *Case, want Expect, p proof.Proof) []error {
	var errs []error
	if p.Verdict != want.Verdict {
		_, reasons := proof.Evaluate(p)
		errs = append(errs, fmt.Errorf("verdict %s, want %s (reasons: %s)", p.Verdict, want.Verdict, strings.Join(reasons, "; ")))
	}
	for _, b := range want.Broke {
		if err := checkBroke(c, b, p); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", b.Attack, err))
		}
	}
	return errs
}

// checkBroke accepts the expectation when any instance of the attack (one per
// subject, e.g. per indexed table) broke with the required evidence (review
// of #293); otherwise it reports why each instance did not.
func checkBroke(c *Case, b Broke, p proof.Proof) error {
	obs := map[string]proof.Observation{}
	for _, o := range p.Observations {
		obs[o.ID] = o
	}
	var why []string
	for _, a := range p.Attacks {
		if a.ID != b.Attack {
			continue
		}
		err := instanceBroke(c, b, a, p, obs)
		if err == nil {
			return nil
		}
		why = append(why, err.Error())
	}
	if len(why) == 0 {
		return fmt.Errorf("attack did not run")
	}
	return errors.New(strings.Join(why, "; "))
}

func instanceBroke(c *Case, b Broke, a proof.Attack, p proof.Proof, obs map[string]proof.Observation) error {
	if a.Status != proof.AttackBroke {
		return fmt.Errorf("attack is %s, want broke (%s)", a.Status, a.Report)
	}
	switch b.Evidence.Kind {
	case EvWriteStall, EvReadStall:
		return stallEvidence(c, b.Evidence, a, p, obs)
	case EvSQLState:
		return sqlStateEvidence(b.Evidence, a, p, obs)
	}
	return fmt.Errorf("unknown evidence kind %q", b.Evidence.Kind)
}

// stallEvidence: the attack or its invariant cites a probe_lock_wait_ms of the
// expected probe kind on the expected table whose proven lower bound is at
// least min_margin × the case budget (lock_wait/v1 proofs only).
func stallEvidence(c *Case, ev Evidence, a proof.Attack, p proof.Proof, obs map[string]proof.Observation) error {
	if p.Evaluation != proof.EvalLockWaitV1 {
		return fmt.Errorf("proof evaluation %q, want %s: a stall is evidence only as a lock wait", p.Evaluation, proof.EvalLockWaitV1)
	}
	kind := proof.ProbeWrite
	if ev.Kind == EvReadStall {
		kind = proof.ProbeRead
	}
	cited := slices.Clone(a.Evidence)
	for _, inv := range p.Invariants {
		if inv.ID == a.Invariant {
			cited = append(cited, inv.Evidence...)
		}
	}
	need := ev.MinMargin * float64(c.BudgetMS)
	best, seen := -1.0, []string{}
	for _, id := range cited {
		o, ok := obs[id]
		if !ok || o.Type != proof.ObsProbeLockWait || o.LowerBoundMS == nil {
			continue
		}
		lo, err := strconv.ParseFloat(o.LowerBoundMS.String(), 64)
		if err != nil {
			continue
		}
		seen = append(seen, fmt.Sprintf("%s %s %s ≥ %s ms", id, o.Probe, o.Subject, o.LowerBoundMS))
		if o.Probe == kind && o.Subject == ev.Table {
			best = max(best, lo)
		}
	}
	switch {
	case best < 0:
		return fmt.Errorf("no cited %s lock wait on %s (cited lock waits: %v)", kind, ev.Table, seen)
	case best < need:
		return fmt.Errorf("%s lock wait on %s ≥ %.1f ms is below min_margin %.2f × budget %d ms = %.1f ms", kind, ev.Table, best, ev.MinMargin, c.BudgetMS, need)
	}
	return nil
}

// sqlStateEvidence: with a query, the attack report names that query failing
// with the SQLSTATE (ATK-001 reports "<query>: <sqlstate> <message>");
// without one, the migration's final SQLSTATE or an error of an observation
// the attack cites.
func sqlStateEvidence(ev Evidence, a proof.Attack, p proof.Proof, obs map[string]proof.Observation) error {
	if ev.Query != "" {
		if strings.Contains(a.Report, ev.Query+": "+ev.SQLState) {
			return nil
		}
		return fmt.Errorf("query %s did not fail with SQLSTATE %s (report: %s)", ev.Query, ev.SQLState, a.Report)
	}
	for _, id := range a.Evidence {
		if o, ok := obs[id]; ok && strings.Contains(o.Error, "SQLSTATE "+ev.SQLState) {
			return nil
		}
	}
	var states []string
	for _, o := range p.Observations {
		if o.Type == proof.ObsMigrationSQLState {
			if o.Subject == ev.SQLState {
				return nil
			}
			states = append(states, o.Subject)
		}
	}
	return fmt.Errorf("no SQLSTATE %s in the migration or the attack's evidence (migration SQLSTATEs: %v)", ev.SQLState, states)
}
