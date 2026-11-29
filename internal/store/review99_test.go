//go:build integration

package store

import (
	"strings"
	"testing"

	"github.com/pgairlock/pgairlock/internal/policy"
	"github.com/pgairlock/pgairlock/pkg/proof"
)

// A proof describes exactly the change's current files (names and sha256):
// a proof of other or edited files is refused, so it can never be approved.
func TestRecordProof_BoundToTheChangeFiles(t *testing.T) {
	f := newFx(t)
	c, err := f.s.CreateChange(f.ctx, userActor(f.D), ChangeInput{ProjectID: f.PA.ID, Title: "idx", Files: []File{vFile}})
	if err != nil {
		t.Fatal(err)
	}
	if c, err = f.s.LintChange(f.ctx, userActor(f.D), c.ID, c.Version); err != nil {
		t.Fatal(err)
	}
	m := f.manifestFor(t, c)
	for _, tc := range []struct {
		name  string
		files []proof.ChangeFile
	}{
		{"edited bytes", []proof.ChangeFile{{Name: vFile.Name, SHA: proof.FileSHA([]byte("DROP TABLE public.t;"))}}},
		{"other file name", []proof.ChangeFile{{Name: "V9__other.sql", SHA: proof.FileSHA(vFile.Body)}}},
		{"extra file", []proof.ChangeFile{{Name: vFile.Name, SHA: proof.FileSHA(vFile.Body)}, {Name: "U2__undo.sql", SHA: shaOf('7')}}},
		{"no file", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := makeProof(t, c.ID, m, proof.VerdictGreen)
			p.Change.Files = tc.files
			for i := range p.Change.Statements {
				if len(tc.files) > 0 {
					p.Change.Statements[i].File = tc.files[0].Name
				}
			}
			p.Verdict = proof.ComputeVerdict(p)
			if p.ProofDigest, err = proof.Digest(p); err != nil {
				t.Fatal(err)
			}
			if _, err := f.s.RecordProof(f.ctx, userActor(f.D), c.ID, c.Version, p, m); err == nil || !strings.Contains(err.Error(), "files") {
				t.Fatalf("proof of other files recorded: %v", err)
			}
			if got := f.status(t, c.ID); got != policy.Linted {
				t.Fatalf("status %s after a refused proof", got)
			}
		})
	}
	if _, err := f.s.RecordProof(f.ctx, userActor(f.D), c.ID, c.Version, makeProof(t, c.ID, m, proof.VerdictGreen), m); err != nil {
		t.Fatalf("matching proof refused: %v", err)
	}
}

// P-AC26: an engine version change makes every change with a proof (rehearsed,
// approved, approved with exception) stale on startup, with one system audit
// row each; the recorded proofs keep their inputs_rev; a second start with the
// same version writes nothing.
func TestEngineUpgrade_ApprovedBecomesStale(t *testing.T) {
	f := newFx(t)
	if n, err := f.s.SweepEngineUpgrade(f.ctx, "0.1.0"); err != nil || n != 0 {
		t.Fatalf("first start: %d %v", n, err)
	}
	approved, p := f.rehearsed(t, userActor(f.D), proof.VerdictGreen)
	if _, err := f.s.Decide(f.ctx, userActor(f.B), approveReq(approved, p, f.envA)); err != nil {
		t.Fatal(err)
	}
	rehearsed, _ := f.rehearsed(t, userActor(f.D), proof.VerdictAmber)
	draft, err := f.s.CreateChange(f.ctx, userActor(f.D), ChangeInput{ProjectID: f.PA.ID, Title: "draft", Files: []File{vFile}})
	if err != nil {
		t.Fatal(err)
	}
	if n, err := f.s.SweepEngineUpgrade(f.ctx, "0.1.0"); err != nil || n != 0 {
		t.Fatalf("same version: %d %v", n, err)
	}
	var revBefore int64
	if err := f.s.pool.QueryRow(f.ctx, `SELECT inputs_rev FROM proofs WHERE proof_digest = $1`, p.ProofDigest).Scan(&revBefore); err != nil {
		t.Fatal(err)
	}

	n, err := f.s.SweepEngineUpgrade(f.ctx, "0.2.0")
	if err != nil || n != 2 {
		t.Fatalf("upgrade: %d %v, want 2", n, err)
	}
	for id, want := range map[int64]policy.Status{approved.ID: policy.Stale, rehearsed.ID: policy.Stale, draft.ID: policy.Draft} {
		if got := f.status(t, id); got != want {
			t.Errorf("change %d: %s, want %s", id, got, want)
		}
	}
	aps, _ := f.s.Approvals(f.ctx, approved.ID)
	if len(aps) != 1 || aps[0].SupersededAt == nil {
		t.Fatalf("approval not superseded: %+v", aps)
	}
	var rev int64
	var staleAt *string
	if err := f.s.pool.QueryRow(f.ctx, `SELECT inputs_rev, stale_at::text FROM proofs WHERE proof_digest = $1`, p.ProofDigest).Scan(&rev, &staleAt); err != nil {
		t.Fatal(err)
	}
	if rev != revBefore || staleAt == nil {
		t.Fatalf("proof inputs_rev %d (was %d), stale_at %v", rev, revBefore, staleAt)
	}
	count := func(id int64) int {
		es, _ := f.s.Audit(f.ctx, AuditFilter{ChangeID: id})
		k := 0
		for _, e := range es {
			if e.Action == "change.engine_upgrade" && e.ActorKind == string(ActorSystem) && e.Reason == "engine_upgrade" {
				k++
			}
		}
		return k
	}
	if count(approved.ID) != 1 || count(rehearsed.ID) != 1 || count(draft.ID) != 0 {
		t.Fatalf("system audit rows: approved %d, rehearsed %d, draft %d", count(approved.ID), count(rehearsed.ID), count(draft.ID))
	}
	if _, err := f.s.Decide(f.ctx, userActor(f.B2), approveReq(approved, p, f.envA)); err == nil {
		t.Fatal("approval of a stale change accepted")
	}

	if n, err := f.s.SweepEngineUpgrade(f.ctx, "0.2.0"); err != nil || n != 0 {
		t.Fatalf("second start on the new version: %d %v", n, err)
	}
	if count(approved.ID) != 1 {
		t.Fatal("a second start wrote another audit row")
	}
}

// The verdict a proof claims must rest on the current manifest's budgets and
// workload: a proof that is green only because it carries a looser budget, or
// was measured under another workload, is refused.
func TestRecordProof_BudgetsAndWorkloadFromTheManifest(t *testing.T) {
	f := newFx(t)
	linted := func(t *testing.T) Change {
		t.Helper()
		c, err := f.s.CreateChange(f.ctx, userActor(f.D), ChangeInput{ProjectID: f.PA.ID, Title: "idx", Files: []File{vFile}})
		if err != nil {
			t.Fatal(err)
		}
		if c, err = f.s.LintChange(f.ctx, userActor(f.D), c.ID, c.Version); err != nil {
			t.Fatal(err)
		}
		return c
	}
	budget := f.manifestFor(t, linted(t)).Budgets[budgetKey]
	reseal := func(t *testing.T, p *proof.Proof) {
		p.Verdict = proof.ComputeVerdict(*p)
		d, err := proof.Digest(*p)
		if err != nil {
			t.Fatal(err)
		}
		p.ProofDigest = d
	}
	for _, tc := range []struct {
		name, want string
		green      bool // the proof must look green under its own (wrong) inputs
		mutate     func(p *proof.Proof)
	}{
		{"stall over the manifest budget, under the proof's", "budget", true, func(p *proof.Proof) {
			loose := budget + 100
			p.Invariants[0].BudgetMS = &loose
			v := proof.NumberFromFloat(float64(budget + 50))
			p.Observations[0].Value = &v
		}},
		{"budget the manifest does not have", "budget", false, func(p *proof.Proof) {
			b := int64(5)
			p.Invariants = append(p.Invariants, proof.Invariant{ID: "read_stall_budget.public.t", Required: false, BudgetMS: &b,
				Status: proof.StatusHeld, Evidence: []string{"O-1"}})
		}},
		{"trial under another workload", "workload", true, func(p *proof.Proof) { p.Trials[0].WorkloadSHA = shaOf('e') }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := linted(t)
			m := f.manifestFor(t, c)
			p := makeProof(t, c.ID, m, proof.VerdictGreen)
			tc.mutate(&p)
			reseal(t, &p)
			if tc.green && p.Verdict != proof.VerdictGreen {
				t.Fatalf("fixture: the proof must look green under its own budget, got %s", p.Verdict)
			}
			if _, err := f.s.RecordProof(f.ctx, userActor(f.D), c.ID, c.Version, p, m); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("recorded a proof with the %s not from the manifest: %v", tc.want, err)
			}
			if got := f.status(t, c.ID); got != policy.Linted {
				t.Fatalf("status %s after a refused proof", got)
			}
		})
	}
}
