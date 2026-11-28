package proof

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// Regression tests for the fifth review round of PR #41.

// QPS and cost values are lossless like observation values.
func TestTrialAndRunNumbersAreLossless(t *testing.T) {
	run := `"runs":[{"config_sha":"` + sha('c') + `","cost_usd":%s,"kind":"notes","model":"m","provider":"p"}]`
	for _, field := range []struct{ name, old, tmpl string }{
		{"offered_qps", `"offered_qps":200`, `"offered_qps":%s`},
		{"completed_qps", `"completed_qps":199`, `"completed_qps":%s`},
		{"cost_usd", `"runs":[]`, run},
	} {
		t.Run(field.name, func(t *testing.T) {
			build := func(n string) Proof {
				return patchProof(t, greenProof(), field.old, strings.Replace(field.tmpl, "%s", n, 1))
			}
			if mustDigest(t, build(twoP53)) == mustDigest(t, build(above2p53)) {
				t.Fatalf("%s: 2^53 and 2^53+1 give the same digest", field.name)
			}
			b, err := json.Marshal(build(above2p53))
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(b), `"`+field.name+`":`+above2p53) {
				t.Fatalf("%s lost its literal: %s", field.name, b)
			}
		})
	}
}

// A completed migration cannot carry a migration error.
func TestVerdictCompletedMigrationWithError(t *testing.T) {
	runVerdictCases(t, []struct {
		name   string
		mutate func(p *Proof)
		want   Verdict
	}{
		{"completed with migration_error is red", func(p *Proof) {
			p.Trials[0].MigrationError = "canceling statement due to lock timeout"
		}, VerdictRed},
	})
}

// Every concurrent form is checked against its file and its lock.
func TestVerdictConcurrentOperations(t *testing.T) {
	const sue = "SHARE UPDATE EXCLUSIVE"
	for _, tc := range []struct {
		op, lock string
		tx       bool
		want     Verdict
	}{
		{"create_index_concurrently", sue, false, VerdictGreen},
		{"create_index_concurrently", sue, true, VerdictRed},
		{"reindex_concurrently", sue, true, VerdictRed},
		{"drop_index_concurrently", sue, true, VerdictRed},
		{"detach_partition_concurrently", sue, true, VerdictRed},
		{"frobnicate_concurrently", sue, true, VerdictRed},
		{"drop_index_concurrently", sue, false, VerdictGreen},
		{"create_index_concurrently", "ACCESS EXCLUSIVE", false, VerdictRed},
		{"reindex_concurrently", "SHARE", false, VerdictRed},
		{"create_index_concurrently", "UNKNOWN", false, VerdictAmber},
		{"refresh_materialized_view_concurrently", "EXCLUSIVE", true, VerdictGreen},
		{"refresh_materialized_view_concurrently", "ACCESS EXCLUSIVE", false, VerdictRed},
		{"frobnicate_concurrently", sue, false, VerdictAmber},
	} {
		name := tc.op + "/" + tc.lock
		if tc.tx {
			name += "/transactional"
		}
		t.Run(name, func(t *testing.T) {
			p := greenProof()
			p.Change.Statements[0].Operation = tc.op
			p.Change.Statements[0].Lock = tc.lock
			p.Change.Files[0].Transactional = tc.tx
			wantVerdict(t, p, tc.want)
		})
	}
}

// Reasons come out in the same order on every run.
func TestEvaluateReasonsAreDeterministic(t *testing.T) {
	p := greenProof()
	for _, n := range []string{"a.sql", "b.sql", "c.sql", "d.sql"} {
		f := ChangeFile{Name: n, SHA: sha('2')}
		p.Change.Files = append(p.Change.Files, f, f)
	}
	_, first := Evaluate(p)
	for i := 0; i < 50; i++ {
		if _, again := Evaluate(p); !reflect.DeepEqual(first, again) {
			t.Fatalf("reasons changed order:\n%v\n%v", first, again)
		}
	}
}
