//go:build integration

package rehearse_test

import (
	"context"
	"slices"
	"testing"

	"github.com/pgairlock/pgairlock/lab/golden"
	"github.com/pgairlock/pgairlock/pkg/engine/rehearse"
	"github.com/pgairlock/pgairlock/pkg/proof"
)

const (
	fkReferencing = "public.customer_interactions"
	fkReferenced  = "public.customers"
)

// rehearseFK runs one rehearsal of sql with its own change id.
func rehearseFK(t *testing.T, changeID, name, sql string) proof.Proof {
	t.Helper()
	opts := golden.TestOptions
	a := admin(t, opts)
	res, err := rehearse.Run(context.Background(), rehearse.Options{
		Admin: a, Roles: roles(t, a), Template: opts.Database, ChangeID: changeID, FixtureSeed: int64(opts.Seed),
		Forward: rehearse.File{Name: name, SQL: sql},
	})
	if err != nil {
		t.Fatal(err)
	}
	p := res.Proof
	if got := proof.ComputeVerdict(p); got != p.Verdict {
		t.Fatalf("stored verdict %s, computed %s", p.Verdict, got)
	}
	t.Logf("%s: verdict %s\n%s", name, p.Verdict, reasonsOf(p))
	return p
}

// performanceProbes returns, per "<probe>:<subject>", whether the performance
// trial holds a measured probe_stall_ms observation.
func performanceProbes(p proof.Proof) map[string]bool {
	ids := map[string]bool{}
	for _, tr := range p.Trials {
		if tr.Kind == proof.TrialPerformance {
			for _, id := range tr.ObservationIDs {
				ids[id] = true
			}
		}
	}
	out := map[string]bool{}
	for _, o := range p.Observations {
		if ids[o.ID] && o.Type == "probe_stall_ms" && o.Value != nil && o.Error == "" {
			out[string(o.Probe)+":"+o.Subject] = true
		}
	}
	return out
}

// requireBothTables asserts the statement at index i names both tables as
// subjects, both tables were probed for reads and writes during the
// migration, and every stall invariant in kinds exists, is required and has
// evidence for both tables.
func requireBothTables(t *testing.T, p proof.Proof, i int, kinds ...string) {
	t.Helper()
	if i >= len(p.Change.Statements) {
		t.Fatalf("statement %d missing: %+v", i, p.Change.Statements)
	}
	st := p.Change.Statements[i]
	for _, tbl := range []string{fkReferencing, fkReferenced} {
		if !slices.Contains(st.Subjects, tbl) {
			t.Errorf("statement %d (%s) subjects %v, want %s", i, st.Operation, st.Subjects, tbl)
		}
	}
	probes := performanceProbes(p)
	for _, tbl := range []string{fkReferencing, fkReferenced} {
		for _, kind := range []proof.Probe{proof.ProbeRead, proof.ProbeWrite} {
			if !probes[string(kind)+":"+tbl] {
				t.Errorf("no measured %s probe series for %s in the performance trial (have %v)", kind, tbl, probes)
			}
		}
		for _, k := range kinds {
			inv := invariant(p, k+"."+tbl)
			if inv.ID == "" || !inv.Required {
				t.Errorf("invariant %s.%s missing or not required: %+v", k, tbl, inv)
				continue
			}
			if inv.Status == proof.StatusUnobserved || len(inv.Evidence) == 0 {
				t.Errorf("invariant %s.%s has no probe evidence: %+v", k, tbl, inv)
			}
		}
	}
}

// T18.3: ADD FOREIGN KEY takes SHARE ROW EXCLUSIVE on the referencing and the
// referenced table, so both are probed and both carry a write-stall budget.
// SHARE ROW EXCLUSIVE does not conflict with ACCESS SHARE: reads are probed
// but no read budget is required.
func TestRehearse_AddForeignKeyProbesBothTables(t *testing.T) {
	sql := "ALTER TABLE customer_interactions ADD CONSTRAINT t183_ci_customer_fk FOREIGN KEY (customer_id) REFERENCES customers(id);\n"
	p := rehearseFK(t, "CR-T183-FK", "V2__fk.sql", sql)
	if p.Change.Statements[0].Operation != "add_fk" {
		t.Fatalf("operation %q, want add_fk", p.Change.Statements[0].Operation)
	}
	requireBothTables(t, p, 0, "write_stall_budget")
	for _, tbl := range []string{fkReferencing, fkReferenced} {
		if inv := invariant(p, "read_stall_budget."+tbl); inv.ID != "" {
			t.Errorf("ADD FOREIGN KEY must not require a read budget on %s: %+v", tbl, inv)
		}
	}
}

// The safe pattern: ADD ... NOT VALID, then VALIDATE CONSTRAINT. The VALIDATE
// resolves the earlier constraint's referenced table, so both tables keep
// their subjects, probes and read and write budgets.
func TestRehearse_ForeignKeyNotValidThenValidateProbesBothTables(t *testing.T) {
	sql := "ALTER TABLE customer_interactions ADD CONSTRAINT t183_ci_customer_nv FOREIGN KEY (customer_id) REFERENCES customers(id) NOT VALID;\n" +
		"ALTER TABLE customer_interactions VALIDATE CONSTRAINT t183_ci_customer_nv;\n"
	p := rehearseFK(t, "CR-T183-NV", "V2__fk_nv.sql", sql)
	if len(p.Change.Statements) != 2 {
		t.Fatalf("statements %+v, want 2", p.Change.Statements)
	}
	if op := p.Change.Statements[1].Operation; op != "validate_constraint" {
		t.Fatalf("second operation %q, want validate_constraint", op)
	}
	requireBothTables(t, p, 0, "write_stall_budget")
	requireBothTables(t, p, 1, "read_stall_budget", "write_stall_budget")
}
