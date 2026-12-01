package plan

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pgairlock/pgairlock/pkg/engine/parse"
	"github.com/pgairlock/pgairlock/pkg/proof"
)

var updateV1 = flag.Bool("update-v1", false, "rewrite the frozen v1 plan fixtures (maintainer only; they freeze the plan of a single file, M-AC9)")

// v1View is everything a single-file plan feeds into the CLI plan output, the
// lint rules, the manifest and the proof. It lists fields explicitly so a new
// internal field does not change the frozen form; a changed value does.
type v1View struct {
	File       FileInfo
	Statements []v1Statement
	Findings   []Finding
	NewTables  []string
	Subjects   []string
	Unknown    bool
	Class      string
}

type v1Statement struct {
	N, Line, EndLine int
	File, SQL, Err   string
	Kind             parse.Kind
	Table            string
	Operation        Operation
	Operations       []Operation
	Lock             Lock
	Subjects         []string
	Requires         []string
	NewTable         bool
	Unknown          bool
	InTransaction    bool
	OneWay           bool
	Proof            proof.Statement
}

func v1Of(p Plan) v1View {
	v := v1View{File: p.File, Findings: p.Findings, NewTables: p.NewTables(), Subjects: p.Subjects(), Unknown: p.Unknown(), Class: string(p.ChangeClass(nil))}
	for _, s := range p.Statements {
		v.Statements = append(v.Statements, v1Statement{N: s.N, Line: s.Line, EndLine: s.EndLine, File: s.File, SQL: s.SQL, Err: s.Err,
			Kind: s.Kind, Table: s.Table, Operation: s.Operation, Operations: s.Operations, Lock: s.Lock, Subjects: s.Subjects,
			Requires: s.Requires, NewTable: s.NewTable, Unknown: s.Unknown, InTransaction: s.InTransaction, OneWay: s.OneWay, Proof: s.Proof()})
	}
	return v
}

// M-AC9: a single pgairlock file plans exactly as before scripts existed. The
// fixtures were generated from the code before the engine learned scripts.
func TestV1Compat_FrozenFixtures(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("testdata", "v1compat", "*.sql"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no v1 fixtures: %v", err)
	}
	for _, path := range files {
		name := filepath.Base(path)
		t.Run(name, func(t *testing.T) {
			b, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			f := parse.ParseFile("db/"+name, string(b))
			got, err := json.MarshalIndent(map[string]v1View{
				"default": v1Of(Build(f)),
				"public": v1Of(BuildWith(f, Options{PublicSearchPath: true, IndexesComplete: true,
					Indexes: map[string]string{"public.orders_total_idx": "public.orders"}, Constraints: map[string]string{"public.orders.orders_customer_fk": "public.customers"}})),
			}, "", "  ")
			if err != nil {
				t.Fatal(err)
			}
			got = append(got, '\n')
			golden := strings.TrimSuffix(path, ".sql") + ".plan.json"
			if *updateV1 {
				if err := os.WriteFile(golden, got, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(golden)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, want) {
				t.Fatalf("plan of %s differs from the frozen v1 fixture %s\ngot:\n%s", name, golden, got)
			}
		})
	}
}
