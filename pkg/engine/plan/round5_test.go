package plan

import (
	"slices"
	"testing"

	"github.com/pgairlock/pgairlock/pkg/engine/parse"
)

// Review #64 round 5 (A, blocker): an unqualified name is public only when
// rehearsal confirmed that current_schemas(false) of the rehearsal role is
// exactly {public}. Otherwise ("$user", public with a role schema, for
// example) orders may be role.orders, so the statement is unknown and the
// proof cannot require observations of public.orders as if they covered it.
func TestPlan_UnqualifiedNamesNeedAConfirmedSearchPath(t *testing.T) {
	const sql = "CREATE INDEX ON orders (id);\nCREATE INDEX ON public.orders (id);"
	def := Build(parse.ParseFile("V2__x.sql", sql))
	if s := def.Statements[0]; !s.Unknown || s.Proof().Operation != string(Unknown) || !slices.Contains(s.Proof().Requires, Understood) {
		t.Errorf("unqualified name without a confirmed search_path: %+v", s)
	}
	if s := def.Statements[1]; s.Unknown {
		t.Errorf("a qualified name never depends on search_path: %+v", s)
	}
	ok := BuildWith(parse.ParseFile("V2__x.sql", sql), Options{PublicSearchPath: true})
	if s := ok.Statements[0]; s.Unknown || !slices.Equal(s.Subjects, []string{"public.orders"}) {
		t.Errorf("unqualified name with search_path confirmed {public}: %+v", s)
	}
}

// Review #64 round 5 (B, blocker): ROLLBACK and ROLLBACK TO undo DDL, so what
// earlier statements established (new tables, constraints) is no longer known.
// Any transaction control in the middle of the file makes every later
// statement unknown; only a leading BEGIN and a trailing COMMIT are modeled.
func TestPlan_MidFileTransactionControlMakesTheRestUnknown(t *testing.T) {
	const recreate = "DROP TABLE public.customers;\nCREATE TABLE public.customers (id int);\n"
	const idx = "CREATE INDEX ON public.customers (id);"
	for name, sql := range map[string]string{
		"ROLLBACK":                  "-- pgairlock:no-transaction\nBEGIN;\n" + recreate + "ROLLBACK;\n" + idx,
		"ROLLBACK TO SAVEPOINT":     "-- pgairlock:no-transaction\nBEGIN;\nSAVEPOINT s;\n" + recreate + "ROLLBACK TO s;\n" + idx + "\nCOMMIT;",
		"in a transactional file":   "SAVEPOINT s;\n" + recreate + "ROLLBACK TO s;\n" + idx,
		"COMMIT AND CHAIN":          "-- pgairlock:no-transaction\nBEGIN;\n" + recreate + "COMMIT AND CHAIN;\n" + idx + "\nCOMMIT;",
		"RELEASE":                   "SAVEPOINT s;\nRELEASE s;\n" + idx,
		"COMMIT in a transactional": "COMMIT;\n" + idx,
	} {
		p := build(sql) // confirmed {public}: only the transaction control is unknown
		s := p.Statements[len(p.Statements)-1]
		if s.SQL != "CREATE INDEX ON public.customers (id)" {
			s = p.Statements[len(p.Statements)-2]
		}
		if !s.Unknown || s.NewTable || !slices.Contains(s.Requires, WriteStall) || !slices.Contains(s.Requires, ATK005b) {
			t.Errorf("%s: index after mid-file transaction control: unknown=%v new=%v requires=%v", name, s.Unknown, s.NewTable, s.Requires)
		}
	}
	// A leading BEGIN and a trailing COMMIT stay modeled.
	p := build("-- pgairlock:no-transaction\nBEGIN;\nCREATE TABLE fresh (id int);\nCREATE INDEX ON fresh (id);\nCOMMIT;")
	for _, s := range p.Statements {
		if s.Unknown {
			t.Errorf("BEGIN … COMMIT around the file: %q unknown", s.SQL)
		}
	}
	if !p.Statements[2].NewTable || !p.Statements[2].InTransaction {
		t.Errorf("index on the new table inside BEGIN … COMMIT: %+v", p.Statements[2])
	}
}

// The canonical safe shape: session settings, then BEGIN … COMMIT. The leading
// BEGIN is the first transaction control; only SET/RESET (and comments) may
// precede it. Anything else before it makes BEGIN mid-file control.
func TestPlan_SettingsBeforeTheLeadingBegin(t *testing.T) {
	for _, sql := range []string{
		"SET lock_timeout='2s';\nBEGIN;\nALTER TABLE public.customers ADD COLUMN x int;\nCOMMIT;",
		"-- pgairlock:no-transaction\n-- safe shape\nSET lock_timeout = '2s';\nRESET statement_timeout;\nBEGIN;\nALTER TABLE public.customers ADD COLUMN x int;\nCOMMIT;",
	} {
		for _, s := range Build(parse.ParseFile("V2__x.sql", sql)).Statements {
			if s.Unknown {
				t.Errorf("%q: %q is unknown", sql, s.SQL)
			}
		}
	}
	p := Build(parse.ParseFile("V2__x.sql", "-- pgairlock:no-transaction\nCREATE INDEX CONCURRENTLY ON public.customers (id);\nBEGIN;\nALTER TABLE public.customers ADD COLUMN x int;\nCOMMIT;"))
	if !p.Statements[1].Unknown || !p.Statements[2].Unknown {
		t.Errorf("BEGIN after a migration statement is not the leading BEGIN: %+v", p.Statements[1:])
	}
}
