package rehearse

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/pgairlock/pgairlock/pkg/engine/parse"
	"github.com/pgairlock/pgairlock/pkg/engine/plan"
	"github.com/pgairlock/pgairlock/pkg/engine/script"
	"github.com/pgairlock/pgairlock/pkg/engine/source"
	"github.com/pgairlock/pgairlock/pkg/engine/source/flyway"
	"github.com/pgairlock/pgairlock/pkg/proof"
	"github.com/pgairlock/pgairlock/schema"
)

// loadFlyway reads a Flyway fixture (behaviour checked with Flyway 13.13.0).
func loadFlyway(t *testing.T, dir, conf string) source.Result {
	t.Helper()
	td := filepath.Join("..", "source", "flyway", "testdata")
	o := source.Options{Dir: filepath.Join(td, dir), ToolVersion: "13.13.0"}
	if conf != "" {
		o.ConfigFile = filepath.Join(td, conf)
	}
	r, err := flyway.Adapter{}.Load(o)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func scriptManifest(t *testing.T, res source.Result) (proof.Manifest, plan.Plan) {
	t.Helper()
	o := Options{ChangeID: "CR-7", FixtureSeed: 42, Source: &res}
	o.defaults()
	pl, undo, err := o.buildPlan(plan.Options{PublicSearchPath: true})
	if err != nil || undo != nil {
		t.Fatal(err, undo)
	}
	r := &run{o: o, plan: pl}
	return buildManifest(o, pl, nil, "sha256:"+strings.Repeat("a", 64), 170002, planAttacks(pl, r.env(nil, false))), pl
}

// cloneResult deep-copies the parts of a result the mutations change.
func cloneResult(r source.Result) source.Result {
	out := r
	out.Script.Segments = nil
	for _, g := range r.Script.Segments {
		g.Batches = slices.Clone(g.Batches)
		for i := range g.Batches {
			g.Batches[i].Statements = slices.Clone(g.Batches[i].Statements)
		}
		out.Script.Segments = append(out.Script.Segments, g)
	}
	out.Source.Config = map[string]string{}
	for k, v := range r.Source.Config {
		out.Source.Config[k] = v
	}
	out.Source.Facts = slices.Clone(r.Source.Facts)
	return out
}

// A script writes manifest v2: no files, the source and the script, bound by
// script_sha; it is valid against manifest.v2.json and not against v1.
func TestScriptManifest_V2(t *testing.T) {
	m, pl := scriptManifest(t, loadFlyway(t, "cic", ""))
	if m.Schema != proof.SchemaManifestV2 || m.Files != nil || m.Source == nil || m.Source.Tool != "flyway" || len(m.Segments) != 2 {
		t.Fatalf("manifest %+v", m)
	}
	if got, _ := proof.ScriptSHA(*m.Source, m.Segments); got != m.ScriptSHA || got == "" {
		t.Fatalf("script_sha %s, recomputed %s", m.ScriptSHA, got)
	}
	shown := m
	shown.Concurrency = 1 // set by the caller (the CLI's default); 0 here as in v1
	b, err := json.Marshal(shown)
	if err != nil {
		t.Fatal(err)
	}
	if err := schema.Validate("manifest.v2.json", b); err != nil {
		t.Fatalf("%v\n%s", err, b)
	}
	if err := schema.Validate("manifest.v1.json", b); err == nil {
		t.Error("manifest.v1.json accepts a v2 manifest")
	}
	// A stored manifest read back hashes the same and still binds the script.
	var back proof.Manifest
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	back.Concurrency = m.Concurrency
	if s1, _ := m.ManifestSHA(); mustSHA(t, back) != s1 {
		t.Fatalf("manifest_sha changes on a round trip")
	}
	o := Options{Source: &source.Result{}}
	*o.Source = loadFlyway(t, "cic", "")
	if err := checkBinding(m, o.Source, pl, nil, m.GoldenSchemaSHA, nil, nil); err != nil {
		t.Fatalf("the manifest's own script is refused: %v", err)
	}
	// A v2 manifest never binds a single file, nor a v1 manifest a script.
	file := plan.Build(parse.ParseFile("V.sql", "SELECT 1;"))
	if err := checkBinding(m, nil, file, nil, m.GoldenSchemaSHA, nil, nil); err == nil {
		t.Error("v2 manifest bound a single file")
	}
	v1 := buildManifest(Options{}, file, nil, m.GoldenSchemaSHA, 170002, planned{})
	if err := checkBinding(v1, o.Source, pl, nil, m.GoldenSchemaSHA, nil, nil); err == nil {
		t.Error("v1 manifest bound a script")
	}
}

// M-AC9b: every part of the effective script is in script_sha, and an old
// manifest is refused once any of them changes.
func TestScriptSHA_Mutations(t *testing.T) {
	base := loadFlyway(t, "group", "group/group-mixed.conf") // one segment, three migrations, no transaction
	old, _ := scriptManifest(t, base)
	cases := []struct {
		name   string
		mutate func(r *source.Result)
	}{
		{"resolved SQL", func(r *source.Result) {
			b := &r.Script.Segments[0].Batches[0]
			b.SQL += " "
		}},
		{"placeholder value", func(r *source.Result) {
			r.Source.Config["placeholders.schema"] = "other"
		}},
		{"order", func(r *source.Result) {
			bs := r.Script.Segments[0].Batches
			bs[0], bs[1] = bs[1], bs[0]
		}},
		{"batch boundary", func(r *source.Result) {
			g := &r.Script.Segments[0]
			g.Batches[0].SQL += ";\n" + g.Batches[1].SQL
			g.Batches[0].Statements = append(g.Batches[0].Statements, g.Batches[1].Statements...)
			g.Batches = append(g.Batches[:1], g.Batches[2:]...)
		}},
		{"segment boundary", func(r *source.Result) {
			g := r.Script.Segments[0]
			r.Script.Segments = []script.Segment{{Tx: g.Tx, Batches: g.Batches[:1]}, {Tx: g.Tx, Batches: g.Batches[1:]}}
		}},
		{"transaction mode", func(r *source.Result) { r.Script.Segments[0].Tx = true }},
		{"issuer", func(r *source.Result) { r.Script.Segments[0].Batches[0].Issuer = script.IssuerTool }},
		{"savepoint mode", func(r *source.Result) {
			r.Script.Segments[0].Tx = true
			r.Script.Segments[0].Savepoints = script.SavepointsPerMigration
		}},
		{"source.config", func(r *source.Result) { r.Source.Config["mixed"] = "false" }},
		{"declared fact", func(r *source.Result) {
			r.Source.Facts = append(r.Source.Facts, source.Fact{Kind: source.FactDeclared, Name: "tx.scope", Detail: "--tx-scope=run"})
		}},
	}
	seen := map[string]string{old.ScriptSHA: "base"}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res := cloneResult(base)
			c.mutate(&res)
			m, pl := scriptManifest(t, res)
			if prev, dup := seen[m.ScriptSHA]; dup {
				t.Fatalf("script_sha %s is the same as for %s", m.ScriptSHA, prev)
			}
			seen[m.ScriptSHA] = c.name
			if err := checkBinding(old, &res, pl, nil, old.GoldenSchemaSHA, nil, nil); err == nil || !strings.Contains(err.Error(), "script") {
				t.Fatalf("old manifest accepted: %v", err)
			}
		})
	}
	// A manifest whose description was edited but whose script_sha was kept is refused too.
	forged := old
	forged.Source = &proof.Source{}
	*forged.Source = *old.Source
	forged.Source.Config = map[string]string{"group": "false"}
	if err := checkBinding(forged, &base, plan.Plan{}, nil, old.GoldenSchemaSHA, nil, nil); err == nil {
		t.Fatal("a manifest inconsistent with its script_sha was accepted")
	}
}

// Source facts become observations and required invariants (M-AC6b, Flyway lock hang).
func TestSourceFacts_Invariants(t *testing.T) {
	cases := []struct {
		name, dir, conf string
		fact            *source.Fact
		want            []string // invariant ids and statuses
		verdict         proof.Verdict
	}{
		// CREATE INDEX CONCURRENTLY under Flyway's default lock: the runner never finishes.
		{name: "cic lock default", dir: "cic", want: []string{"tool_runner_completes.flyway.postgresql.transactional.lock@2 broken"}, verdict: proof.VerdictRed},
		// REINDEX CONCURRENTLY made non-transactional by its script config waits the same way (#296).
		{name: "reindex lock default", dir: "reindex_conf", want: []string{"tool_runner_completes.flyway.postgresql.transactional.lock@2 broken"}, verdict: proof.VerdictRed},
		// A declared fact is never verified.
		{name: "declared", dir: "reindex", fact: &source.Fact{Kind: source.FactDeclared, Name: "tx.scope", Detail: "--tx-scope=run"},
			want: []string{"source_semantics_declared.tx.scope unobserved"}, verdict: proof.VerdictAmber},
		{name: "unknown kind", dir: "reindex", fact: &source.Fact{Kind: "rumoured", Name: "x"},
			want: []string{"source_semantics_unreproduced.x unobserved"}, verdict: proof.VerdictAmber},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res := loadFlyway(t, c.dir, c.conf)
			if c.fact != nil {
				res.Source.Facts = append(res.Source.Facts, *c.fact)
			}
			o := Options{Source: &res}
			pl, _, err := o.buildPlan(plan.Options{PublicSearchPath: true})
			if err != nil {
				t.Fatal(err)
			}
			r := &run{o: o, plan: pl, b: &book{}}
			invs := r.sourceFacts()
			var got []string
			for _, inv := range invs {
				got = append(got, inv.ID+" "+string(inv.Status))
				if len(inv.Evidence) != 1 {
					t.Errorf("%s cites %v", inv.ID, inv.Evidence)
				}
			}
			if !slices.Equal(got, c.want) {
				t.Fatalf("invariants %v, want %v", got, c.want)
			}
			// The invariants alone decide the color of an otherwise clean proof.
			src, segs, sha, err := DescribeScript(res)
			if err != nil {
				t.Fatal(err)
			}
			p := proof.Proof{Schema: proof.SchemaProofV2, Change: proof.Change{Source: &src, Segments: segs, ScriptSHA: sha},
				Observations: r.b.obs, Invariants: invs}
			if v, reasons := proof.Evaluate(p); !slices.Contains(reasons, "no trials were run") || v != c.verdict {
				t.Fatalf("verdict %s %v", v, reasons)
			}
			if c.verdict == proof.VerdictRed {
				_, reasons := proof.Evaluate(p)
				if !strings.Contains(strings.Join(reasons, "\n"), "set flyway.postgresql.transactional.lock=false") {
					t.Errorf("no fix in %v", reasons)
				}
			}
		})
	}
}

// #296: under Flyway's default lock only the statements seen to hang with Flyway
// 13.13.0 are red (.ai/specs/research/2026-12-01-migration-tools.md, 1.3). DROP INDEX
// CONCURRENTLY was seen to finish; the others were not run or do not wait.
func TestSourceFacts_FlywayLockHangs(t *testing.T) {
	const completes, unreproduced = "tool_runner_completes", "source_semantics_unreproduced"
	for sql, want := range map[string]string{
		"CREATE INDEX CONCURRENTLY i2 ON ledger (id)": completes,
		"REINDEX INDEX CONCURRENTLY i":                completes,
		"REINDEX TABLE CONCURRENTLY ledger":           completes,
		"REINDEX SCHEMA CONCURRENTLY public":          completes,
		"REINDEX DATABASE CONCURRENTLY":               completes,
		"REINDEX (VERBOSE, CONCURRENTLY) INDEX i":     completes,
		"REINDEX (CONCURRENTLY on) INDEX i":           completes,
		"REINDEX (CONCURRENTLY 1) INDEX i":            completes,
		"DROP INDEX CONCURRENTLY i":                   unreproduced,
		"REINDEX INDEX i":                             unreproduced,
		"REINDEX (CONCURRENTLY false) INDEX i":        unreproduced,
		"REINDEX (CONCURRENTLY 0) INDEX i":            unreproduced,
		"REINDEX SYSTEM CONCURRENTLY":                 unreproduced, // PostgreSQL rejects it
		"VACUUM ledger":                               unreproduced,
	} {
		t.Run(sql, func(t *testing.T) {
			dir := t.TempDir()
			for name, text := range map[string]string{
				"V1__t.sql": "CREATE TABLE ledger (id int); CREATE INDEX i ON ledger (id);", "V2__c.sql": sql + ";", "V2__c.sql.conf": "executeInTransaction=false\n",
			} {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			res, err := flyway.Adapter{}.Load(source.Options{Dir: dir, ToolVersion: "13.13.0"})
			if err != nil {
				t.Fatal(err)
			}
			o := Options{Source: &res}
			pl, _, err := o.buildPlan(plan.Options{PublicSearchPath: true})
			if err != nil {
				t.Fatal(err)
			}
			invs := (&run{o: o, plan: pl, b: &book{}}).sourceFacts()
			if len(invs) != 1 || invs[0].ID != want+".flyway.postgresql.transactional.lock@2" {
				t.Fatalf("invariants %+v, want one %s", invs, want)
			}
		})
	}
}

// #307: the model adversary takes only a forward file. A migration source with
// the adversary on (a server with PGAIRLOCK_ADVERSARY) is rehearsed without it,
// and the proof says so in not_checked; it is never refused.
func TestSourceWithAdversaryIsSkipped(t *testing.T) {
	res := loadFlyway(t, "cic", "")
	o := Options{ChangeID: "CR-7", FixtureSeed: 42, Source: &res, Adversary: &AdversaryOptions{Label: "fake:openai/fake-1"}}
	o.defaults()
	if _, _, err := o.buildPlan(plan.Options{PublicSearchPath: true}); err != nil {
		t.Fatalf("source with the adversary on refused: %v", err)
	}
	if o.adversaryRuns() {
		t.Fatal("the adversary would run on a migration source")
	}
	nc := o.adversaryNotChecked()
	if nc == nil || !strings.Contains(nc.What, "adversary") || !strings.Contains(nc.Why, "migration source") {
		t.Fatalf("not_checked %+v, want the skipped adversary explained", nc)
	}
	single := Options{Forward: File{Name: "V2__x.sql", SQL: "SELECT 1"}, Adversary: &AdversaryOptions{}}
	if !single.adversaryRuns() || single.adversaryNotChecked() != nil {
		t.Fatal("the adversary must still run on a single forward file")
	}
}
