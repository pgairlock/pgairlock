package plan

import (
	"encoding/json"
	"os"
	"slices"
	"testing"

	"github.com/pgairlock/pgairlock/pkg/engine/parse"
	"github.com/pgairlock/pgairlock/pkg/proof"
)

// Review #64 round 4, blocker 2: a TEMP table never exempts a permanent table
// of the same name. The TEMP creation is unknown, and so is a later
// unqualified reference to that name (pg_temp is searched first).
func TestPlan_TempTableDoesNotExemptPublic(t *testing.T) {
	for name, create := range map[string]string{
		"TEMP":           "CREATE TEMP TABLE customers (id int);",
		"TEMPORARY":      "CREATE TEMPORARY TABLE customers (id int);",
		"pg_temp schema": "CREATE TABLE pg_temp.customers (id int);",
	} {
		p := confirmed(parse.ParseFile("V2__x.sql", create+"\nCREATE INDEX ON public.customers (id);\nCREATE INDEX ON customers (id);"))
		if len(p.Statements) != 3 {
			t.Fatalf("%s: %d statements", name, len(p.Statements))
		}
		if c := p.Statements[0]; !c.Unknown {
			t.Errorf("%s: temporary table creation must be unknown: %+v", name, c)
		}
		q := p.Statements[1]
		if q.NewTable || q.Unknown || !slices.Equal(q.Subjects, []string{"public.customers"}) || !slices.Contains(q.Requires, WriteStall) {
			t.Errorf("%s: CREATE INDEX ON public.customers lost its subject or requirements: %+v", name, q)
		}
		if u := p.Statements[2]; !u.Unknown || u.NewTable {
			t.Errorf("%s: unqualified customers after a temporary customers must be unknown: %+v", name, u)
		}
	}
}

// Review #64 round 4 (reviewer B): a CREATE TABLE that is itself unknown (here:
// unqualified after search_path changed) records no exemption either.
func TestPlan_SearchPathCreateDoesNotExemptQualifiedHomonym(t *testing.T) {
	p := confirmed(parse.ParseFile("V2__x.sql", "SET search_path = app;\nCREATE TABLE fresh (id int);\nCREATE INDEX ON public.fresh (id);"))
	if s := p.Statements[2]; s.NewTable || !slices.Equal(s.Subjects, []string{"public.fresh"}) || len(s.Requires) == 0 {
		t.Fatalf("CREATE INDEX ON public.fresh exempted by an unresolved CREATE TABLE: %+v", s)
	}
}

// Review #64 round 4, blocker 4: Proof() keeps Unknown. Before, an unresolved
// statement converted to exactly the contract of the resolved one, so any
// proof that is green for the resolved statement was green for it too.
func TestPlan_ProofKeepsUnknown(t *testing.T) {
	const idx = "CREATE INDEX CONCURRENTLY ON customer_interactions (customer_id);"
	resolved := confirmed(parse.ParseFile("V2__x.sql", "-- pgairlock:no-transaction\n"+idx)).Statements[0]
	if resolved.Unknown {
		t.Fatalf("resolved statement is unknown: %+v", resolved)
	}
	if ps := resolved.Proof(); ps.Operation != string(CreateIndexConcurrently) || slices.Contains(ps.Requires, Understood) {
		t.Fatalf("resolved statement: %+v", ps)
	}
	unresolved := map[string]Statement{
		"unqualified after search_path":     confirmed(parse.ParseFile("V2__x.sql", "-- pgairlock:no-transaction\nSET search_path = app;\n"+idx)).Statements[1],
		"validate of an unknown constraint": one(t, "ALTER TABLE customer_interactions VALIDATE CONSTRAINT k"),
		"identifier with a dot":             one(t, `CREATE INDEX ON "a.b" (id)`),
	}
	for name, s := range unresolved {
		if !s.Unknown {
			t.Fatalf("%s: not unknown: %+v", name, s)
		}
		ps := s.Proof()
		if ps.Operation != string(Unknown) || !slices.Contains(ps.Requires, Understood) {
			t.Errorf("%s: proof statement %+v must be operation unknown and require %s", name, ps, Understood)
		}
	}

	// The requirement cannot be satisfied by any evidence: not declared, it is
	// unchecked; declared and held, code cannot verify its kind. Both amber.
	b, err := os.ReadFile("../../../schema/examples/proof-green.json")
	if err != nil {
		t.Fatal(err)
	}
	var green proof.Proof
	if err := json.Unmarshal(b, &green); err != nil {
		t.Fatal(err)
	}
	if v, why := proof.Evaluate(green); v != proof.VerdictGreen {
		t.Fatalf("example is %s: %v", v, why)
	}
	p := green
	p.Change.Statements = slices.Clone(green.Change.Statements)
	p.Change.Statements[0].Operation = string(Unknown)
	p.Change.Statements[0].Requires = append(slices.Clone(p.Change.Statements[0].Requires), Understood)
	if v, _ := proof.Evaluate(p); v != proof.VerdictAmber {
		t.Fatalf("unknown statement: verdict %s, want amber", v)
	}
	held := p
	held.Invariants = append(slices.Clone(p.Invariants), proof.Invariant{ID: Understood + ".public.customer_interactions",
		Required: true, Status: proof.StatusHeld, Evidence: slices.Clone(p.Invariants[0].Evidence)})
	if v, _ := proof.Evaluate(held); v != proof.VerdictAmber {
		t.Fatalf("unknown statement with a self-declared held %s: verdict %s, want amber", Understood, v)
	}
}
