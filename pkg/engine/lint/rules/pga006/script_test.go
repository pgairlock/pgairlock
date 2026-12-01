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
