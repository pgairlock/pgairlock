package pga006

import (
	"testing"

	"github.com/pgairlock/pgairlock/pkg/engine/plan"
	"github.com/pgairlock/pgairlock/pkg/engine/script"
)

// Review of #283: a SET LOCAL ends with its transaction. A later transaction
// segment, or the next call after an implicit multi-statement batch, starts
// without it, so a blocking ALTER there needs its own lock_timeout.
func TestScriptTransactionBoundaryEndsSetLocal(t *testing.T) {
	const alter = "ALTER TABLE public.customers ADD COLUMN x int;\n"
	mig := func(line int, sql string) script.Batch {
		return script.Parse(script.IssuerMigration, "V1.ts", "V1", line, sql)
	}
	for name, sc := range map[string]script.Script{
		"next transaction segment": {Segments: []script.Segment{
			{Tx: true, Batches: []script.Batch{mig(1, "SET LOCAL lock_timeout = '100ms';\n"+alter)}},
			{Tx: true, Batches: []script.Batch{mig(10, alter)}},
		}},
		"next call after an implicit batch": {Segments: []script.Segment{
			{Batches: []script.Batch{mig(1, "SET LOCAL lock_timeout = '100ms';\n"+alter), mig(10, alter)}},
		}},
	} {
		f := rule{}.Check(plan.BuildScript(sc, plan.Options{PublicSearchPath: true}))
		if len(f) != 1 || f[0].Statement != 3 {
			t.Errorf("%s: %+v, want one finding on statement 3", name, f)
		}
	}
	// Within one transaction segment the SET LOCAL still protects every batch.
	same := script.Script{Segments: []script.Segment{{Tx: true, Batches: []script.Batch{
		mig(1, "SET LOCAL lock_timeout = '100ms';\n"+alter), mig(10, alter),
	}}}}
	if f := (rule{}).Check(plan.BuildScript(same, plan.Options{PublicSearchPath: true})); len(f) != 0 {
		t.Errorf("same segment: %+v, want none", f)
	}
}

// Review of #283: an explicit BEGIN that spans calls keeps the transaction (and
// its SET LOCAL) open; the tool's savepoints of a declared segment are no-ops.
func TestScriptExplicitTransactionAndToolSavepoints(t *testing.T) {
	mig := func(line int, sql string) script.Batch {
		return script.Parse(script.IssuerMigration, "V1.ts", "V1", line, sql)
	}
	tool := func(sql string) script.Batch { return script.Parse(script.IssuerTool, "", "", 1, sql) }
	spanning := script.Script{Segments: []script.Segment{{Batches: []script.Batch{
		mig(1, "BEGIN;\nSET lock_timeout = '100ms';\nSET LOCAL lock_timeout = '0';\n"),
		mig(10, "ALTER TABLE public.customers ADD COLUMN note text;\nCOMMIT;\n"),
	}}}}
	if f := (rule{}).Check(plan.BuildScript(spanning, plan.Options{PublicSearchPath: true})); len(f) != 1 || f[0].Statement != 4 {
		t.Errorf("explicit BEGIN across calls: %+v, want one finding on statement 4 (SET LOCAL 0 still in force)", f)
	}
	savepoints := script.Script{Segments: []script.Segment{{Tx: true, Savepoints: script.SavepointsPerMigration, Batches: []script.Batch{
		tool("SAVEPOINT trx_1"), mig(1, "SET LOCAL lock_timeout = '100ms';\nALTER TABLE public.customers ADD COLUMN note text;\n"), tool("RELEASE SAVEPOINT trx_1"),
	}}}}
	if f := (rule{}).Check(plan.BuildScript(savepoints, plan.Options{PublicSearchPath: true})); len(f) != 0 {
		t.Errorf("tool savepoints: %+v, want none", f)
	}
}
