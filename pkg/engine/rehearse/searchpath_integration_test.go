//go:build integration

package rehearse_test

import (
	"context"
	"testing"

	"github.com/pgairlock/pgairlock/lab/golden"
	"github.com/pgairlock/pgairlock/pkg/engine/rehearse"
	"github.com/pgairlock/pgairlock/pkg/proof"
)

// Round-5 #64/#65: unqualified names resolve to public only when the
// migration session's current_schemas(false) is exactly {public}. With any
// other search path the plan keeps them unknown, so the proof is never green.
func TestRehearse_UnqualifiedNamesNeedAPublicSearchPath(t *testing.T) {
	const sql = "-- pgairlock:no-transaction\nCREATE INDEX CONCURRENTLY ON customer_interactions (kind);\n"
	public := rehearseFile(t, golden.TestOptions, "V2__idx.sql", sql)
	for _, st := range public.Change.Statements {
		if st.Operation == "unknown" {
			t.Fatalf("with search_path {public} the statement is unknown: %+v", st)
		}
	}

	opts := golden.TestOptions
	a := admin(t, opts)
	ctx := context.Background()
	// The migration session (pgairlock_rehearse) gets an empty search path:
	// current_schemas(false) = {}.
	ro := roles(t, a)
	if _, err := a.Exec(ctx, "ALTER ROLE pgairlock_rehearse SET search_path = ''"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = a.Exec(context.Background(), "ALTER ROLE pgairlock_rehearse RESET search_path") })
	res, err := rehearse.Run(ctx, rehearse.Options{
		Admin: a, Roles: ro, Template: opts.Database, ChangeID: "CR-PATH", FixtureSeed: int64(opts.Seed),
		Forward: rehearse.File{Name: "V2__idx.sql", SQL: sql},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Proof.Verdict == proof.VerdictGreen {
		t.Fatal("a rehearsal whose search path is not {public} is green")
	}
	unknown := false
	for _, st := range res.Proof.Change.Statements {
		unknown = unknown || st.Operation == "unknown"
	}
	if !unknown {
		t.Fatalf("the unqualified statement is not unknown: %+v", res.Proof.Change.Statements)
	}
}
