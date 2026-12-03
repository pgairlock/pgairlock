//go:build integration

package rehearse_test

import (
	"context"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/pgairlock/pgairlock/lab/golden"
	"github.com/pgairlock/pgairlock/pkg/engine/rehearse"
	"github.com/pgairlock/pgairlock/pkg/proof"
)

// #321: without a confirmed {public} search path, nothing is measured of or
// required for a table the file creates (the template does not have it), and
// the proof is still not green.
func TestRehearse_UnqualifiedNewTableIsNotExpectedInTheTemplate(t *testing.T) {
	opts := golden.TestOptions
	a := admin(t, opts)
	ctx := context.Background()
	ro := roles(t, a)
	if _, err := a.Exec(ctx, "ALTER ROLE "+pgx.Identifier{ro.Rehearse.User}.Sanitize()+" SET search_path = public, pg_catalog"); err != nil {
		t.Fatal(err)
	}
	res, err := rehearse.Run(ctx, rehearse.Options{
		Admin: a, Roles: ro, Template: opts.Database, ChangeID: "CR-NEW", FixtureSeed: int64(opts.Seed),
		Forward: rehearse.File{Name: "V2__new.sql", SQL: "CREATE TABLE fresh_parents (id int PRIMARY KEY);\n" +
			"CREATE TABLE fresh_orders (id int PRIMARY KEY, parent_id int);\n" +
			"CREATE INDEX ON fresh_orders (parent_id);\n" +
			"ALTER TABLE fresh_orders ADD FOREIGN KEY (parent_id) REFERENCES fresh_parents (id);\n"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Proof.Verdict != proof.VerdictAmber {
		_, why := proof.Evaluate(res.Proof)
		t.Errorf("verdict %s, want amber: %v", res.Proof.Verdict, why)
	}
	for _, o := range res.Proof.Observations {
		if strings.Contains(o.Subject, "fresh_") {
			t.Errorf("observation %s %s of a table the template does not have", o.Type, o.Subject)
		}
	}
	for _, at := range res.Proof.Attacks {
		t.Errorf("attack %s ran: every touched table is new", at.ID)
	}
}
