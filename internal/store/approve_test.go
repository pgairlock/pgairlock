//go:build integration

package store

import (
	"bytes"
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/pgairlock/pgairlock/internal/policy"
	"github.com/pgairlock/pgairlock/pkg/proof"
)

func mustSealer(t *testing.T) Sealer {
	s, err := NewAESSealer(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestMigrate_Idempotent(t *testing.T) {
	f := newFx(t)
	if err := Migrate(f.ctx, f.s.dsn); err != nil {
		t.Fatalf("second migrate: %v", err)
	}
}

// Z-AC12
func TestAuditLog_AppendOnly(t *testing.T) {
	f := newFx(t)
	for _, q := range []string{"UPDATE audit_log SET action = 'x'", "DELETE FROM audit_log", "TRUNCATE audit_log"} {
		if _, err := f.s.pool.Exec(f.ctx, q); err == nil {
			t.Errorf("%q succeeded on audit_log", q)
		}
	}
	entries, err := f.s.Audit(f.ctx, AuditFilter{})
	if err != nil || len(entries) == 0 {
		t.Fatalf("audit entries lost: %v %d", err, len(entries))
	}
}

func TestConnections_DSNMaskedInReads(t *testing.T) {
	f := newFx(t)
	list, err := f.s.ListConnections(f.ctx, f.PA.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range list {
		if strings.Contains(c.DSNMasked, "s3cret") || !strings.Contains(c.DSNMasked, "***") {
			t.Errorf("DSN not masked: %q", c.DSNMasked)
		}
	}
	dsn, err := f.s.ConnectionDSN(f.ctx, f.envA.ID)
	if err != nil || !strings.Contains(dsn, "s3cret") {
		t.Fatalf("sealed DSN not recoverable: %q %v", dsn, err)
	}
	var raw []byte
	if err := f.s.pool.QueryRow(f.ctx, "SELECT dsn_enc FROM connections WHERE id=$1", f.envA.ID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte("s3cret")) {
		t.Fatal("dsn stored in plaintext")
	}
}

// P-AC1
func TestApprove_Path(t *testing.T) {
	f := newFx(t)
	c, p := f.rehearsed(t, userActor(f.D), proof.VerdictGreen)
	res, err := f.s.Decide(f.ctx, userActor(f.B), approveReq(c, p, f.envA))
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != policy.Approved || f.status(t, c.ID) != policy.Approved {
		t.Fatalf("status %s", res.Status)
	}
	aps, err := f.s.Approvals(f.ctx, c.ID)
	if err != nil || len(aps) != 1 {
		t.Fatalf("approvals %v %v", aps, err)
	}
	a := aps[0]
	if a.ProofDigest != p.ProofDigest || a.ManifestSHA != p.ManifestSHA || a.EnvironmentID != f.envA.ID ||
		a.SystemIdentifier != f.envA.SystemIdentifier || a.FromSchemaSHA != goldenSHA || a.Approver != f.B.ID ||
		a.Decision != string(policy.Approved) || a.SupersededAt != nil {
		t.Fatalf("approval binding wrong: %+v", a)
	}
	if n := f.auditCount(t, "approve", "allowed", c.ID); n != 1 {
		t.Fatalf("audit entries for approve: %d", n)
	}
}

func (f *fx) auditCount(t *testing.T, action, result string, cr int64) int {
	t.Helper()
	es, err := f.s.Audit(f.ctx, AuditFilter{ChangeID: cr})
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, e := range es {
		if e.Action == action && e.Result == result {
			n++
		}
	}
	return n
}

// P-AC2..P-AC6, P-AC12, P-AC15, P-AC19: refusals change nothing and are audited.
func TestApprove_Refusals(t *testing.T) {
	f := newFx(t)
	green, pg := f.rehearsed(t, userActor(f.D), proof.VerdictGreen)
	red, pr := f.rehearsed(t, userActor(f.D), proof.VerdictRed)
	amber, pa := f.rehearsed(t, userActor(f.D), proof.VerdictAmber)
	byB, pb := f.rehearsed(t, userActor(f.B), proof.VerdictGreen)
	byBAgent, pba := f.rehearsed(t, tokenActor(f.agentOfB), proof.VerdictGreen)
	linted, err := f.s.CreateChange(f.ctx, userActor(f.D), ChangeInput{ProjectID: f.PA.ID, Files: []File{vFile}})
	if err != nil {
		t.Fatal(err)
	}
	linted, _ = f.s.LintChange(f.ctx, userActor(f.D), linted.ID, linted.Version)

	exc := func(c Change, p proof.Proof, reason string) DecisionRequest {
		r := approveReq(c, p, f.envA)
		r.Action, r.Reason = policy.ApproveWithException, reason
		return r
	}
	long := strings.Repeat("accepted risk ", 3)
	tests := []struct {
		name  string
		actor Actor
		req   DecisionRequest
		code  string
	}{
		{"approve red", userActor(f.B), approveReq(red, pr, f.envA), policy.CodeProofNotGreen},
		{"approve amber", userActor(f.B), approveReq(amber, pa, f.envA), policy.CodeProofNotGreen},
		{"approve linted", userActor(f.B), approveReq(linted, pg, f.envA), policy.CodeInvalidTransition},
		{"author approves", userActor(f.B), approveReq(byB, pb, f.envA), policy.CodeAuthorCannotApprove},
		{"own agent token authored", userActor(f.B), approveReq(byBAgent, pba, f.envA), policy.CodeAuthorCannotApprove},
		{"developer approves", userActor(f.D), approveReq(green, pg, f.envA), policy.CodeRoleRequiredDBA},
		{"agent approves", tokenActor(f.agentOfB), approveReq(green, pg, f.envA), policy.CodeAgentTokensCannotApprove},
		{"agent exception", tokenActor(f.agentOfB), exc(amber, pa, long), policy.CodeAgentTokensCannotApprove},
		{"agent reject", tokenActor(f.agentOfB), DecisionRequest{Action: policy.Reject, ChangeID: red.ID, ExpectedVersion: red.Version, Reason: "no"}, policy.CodeAgentTokensCannotApprove},
		{"exception on red", userActor(f.B), exc(red, pr, long), policy.CodeExceptionNotAllowedForRed},
		{"exception empty reason", userActor(f.B), exc(amber, pa, ""), policy.CodeReasonRequired},
		{"other team DBA", userActor(f.BB), approveReq(green, pg, f.envA), policy.CodeNotFound},
		{"missing change", userActor(f.B), DecisionRequest{Action: policy.Approve, ChangeID: 999999}, policy.CodeNotFound},
		{"linted authored by B (authz before status)", userActor(f.B), approveReq(func() Change {
			c, _ := f.s.CreateChange(f.ctx, userActor(f.B), ChangeInput{ProjectID: f.PA.ID, Files: []File{vFile}})
			c, _ = f.s.LintChange(f.ctx, userActor(f.B), c.ID, c.Version)
			return c
		}(), pg, f.envA), policy.CodeAuthorCannotApprove},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			before, _ := f.s.GetChange(f.ctx, tt.req.ChangeID)
			_, err := f.s.Decide(f.ctx, tt.actor, tt.req)
			wantCode(t, err, tt.code)
			after, _ := f.s.GetChange(f.ctx, tt.req.ChangeID)
			if before.Status != after.Status || before.Version != after.Version {
				t.Fatalf("refusal changed the change: %+v -> %+v", before, after)
			}
			if tt.code != policy.CodeNotFound {
				if n := f.auditCount(t, string(tt.req.Action), "denied", tt.req.ChangeID); n == 0 {
					t.Fatal("denied attempt not audited")
				}
			}
		})
	}
	if aps, _ := f.s.Approvals(f.ctx, green.ID); len(aps) != 0 {
		t.Fatalf("approvals written by refusals: %v", aps)
	}
}

// P-AC7
func TestApprove_ProofChanged(t *testing.T) {
	f := newFx(t)
	c1, p1 := f.rehearsed(t, userActor(f.D), proof.VerdictGreen)
	seen := approveReq(c1, p1, f.envA)
	f.s.opts.EngineOverlay = func(m *proof.Manifest) { m.FixtureSeed = 43 } // the new rehearsal differs
	c2, _ := f.rehearse(t, userActor(f.D), c1, proof.VerdictGreen)
	_, err := f.s.Decide(f.ctx, userActor(f.B), seen)
	wantCode(t, err, policy.CodeProofChanged)
	if got := f.status(t, c2.ID); got != policy.RehearsedGreen {
		t.Fatalf("status %s", got)
	}
}

// P-AC10: two DBAs approve concurrently; both read before either writes.
func TestApprove_Concurrent(t *testing.T) {
	f := newFx(t)
	c, p := f.rehearsed(t, userActor(f.D), proof.VerdictGreen)
	var read sync.WaitGroup
	read.Add(2)
	f.s.hookAfterRead = func() { read.Done(); read.Wait() }
	errs := make([]error, 2)
	var wg sync.WaitGroup
	for i, u := range []User{f.B, f.B2} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = f.s.Decide(f.ctx, userActor(u), approveReq(c, p, f.envA))
		}()
	}
	wg.Wait()
	ok, changed := 0, 0
	for _, err := range errs {
		switch {
		case err == nil:
			ok++
		case policy.Refuse(policy.CodeProofChanged).Is(err):
			changed++
		default:
			t.Errorf("unexpected error %v", err)
		}
	}
	if ok != 1 || changed != 1 {
		t.Fatalf("ok=%d proof_changed=%d (%v)", ok, changed, errs)
	}
	if aps, _ := f.s.Approvals(f.ctx, c.ID); len(aps) != 1 {
		t.Fatalf("%d approval rows", len(aps))
	}
}

// P-AC14
func TestApprove_Idempotent(t *testing.T) {
	f := newFx(t)
	c, p := f.rehearsed(t, userActor(f.D), proof.VerdictGreen)
	req := approveReq(c, p, f.envA)
	req.IdempotencyKey = "k-1"
	r1, err1 := f.s.Decide(f.ctx, userActor(f.B), req)
	r2, err2 := f.s.Decide(f.ctx, userActor(f.B), req)
	if err1 != nil || err2 != nil || r1 != r2 {
		t.Fatalf("replay differs: %+v %v / %+v %v", r1, err1, r2, err2)
	}
	if aps, _ := f.s.Approvals(f.ctx, c.ID); len(aps) != 1 {
		t.Fatalf("%d approval rows", len(aps))
	}
	other := req
	other.Comment = "different body"
	_, err := f.s.Decide(f.ctx, userActor(f.B), other)
	wantCode(t, err, policy.CodeIdempotencyKeyReused)

	// A refusal is replayed too.
	red, pr := f.rehearsed(t, userActor(f.D), proof.VerdictRed)
	rr := approveReq(red, pr, f.envA)
	rr.IdempotencyKey = "k-2"
	_, e1 := f.s.Decide(f.ctx, userActor(f.B), rr)
	_, e2 := f.s.Decide(f.ctx, userActor(f.B), rr)
	wantCode(t, e1, policy.CodeProofNotGreen)
	wantCode(t, e2, policy.CodeProofNotGreen)
}

// P-AC17
func TestApprove_ForeignEnvironment(t *testing.T) {
	f := newFx(t)
	c, p := f.rehearsed(t, userActor(f.D), proof.VerdictGreen)
	var msgs []string
	for name, env := range map[string]int64{"same team other project": f.envA2.ID, "other team": f.envB.ID,
		"non-existent": 999999, "golden of own project": f.goldenA.ID} {
		t.Run(name, func(t *testing.T) {
			r := approveReq(c, p, f.envA)
			r.EnvironmentID = env
			_, err := f.s.Decide(f.ctx, userActor(f.B), r)
			wantCode(t, err, policy.CodeEnvironmentNotInProject)
			msgs = append(msgs, err.Error())
		})
	}
	for _, m := range msgs[1:] {
		if m != msgs[0] {
			t.Fatalf("responses differ: %q vs %q", m, msgs[0])
		}
	}
	if f.status(t, c.ID) != policy.RehearsedGreen {
		t.Fatal("status changed")
	}
}

// P-AC18
func TestApprove_FromSchemaMismatch(t *testing.T) {
	f := newFx(t)
	c, p := f.rehearsed(t, userActor(f.D), proof.VerdictGreen)
	r := approveReq(c, p, f.envA)
	r.ExpectedFromSchemaSHA = shaOf('c')
	_, err := f.s.Decide(f.ctx, userActor(f.B), r)
	wantCode(t, err, policy.CodeFromSchemaMismatch)
	if f.status(t, c.ID) != policy.RehearsedGreen {
		t.Fatal("status changed")
	}
}

// P-AC11
func TestApproveWithException_KeepsAmber(t *testing.T) {
	f := newFx(t)
	c, p := f.rehearsed(t, userActor(f.D), proof.VerdictAmber)
	r := approveReq(c, p, f.envA)
	r.Action, r.Reason = policy.ApproveWithException, "ATK-004 inconclusive; rollback tested by hand on staging"
	res, err := f.s.Decide(f.ctx, userActor(f.B), r)
	if err != nil || res.Status != policy.ApprovedWithException {
		t.Fatalf("%+v %v", res, err)
	}
	v, err := f.s.ProofVerdict(f.ctx, p.ProofDigest)
	if err != nil || v != proof.VerdictAmber {
		t.Fatalf("proof verdict %s %v", v, err)
	}
	es, _ := f.s.Audit(f.ctx, AuditFilter{ChangeID: c.ID})
	found := false
	for _, e := range es {
		if e.Action == string(policy.ApproveWithException) && e.Reason == r.Reason {
			found = true
		}
	}
	if !found {
		t.Fatal("reason not in audit log")
	}
}

func TestReject_Path(t *testing.T) {
	f := newFx(t)
	c, _ := f.rehearsed(t, userActor(f.B), proof.VerdictRed) // author may reject
	res, err := f.s.Decide(f.ctx, userActor(f.B), DecisionRequest{Action: policy.Reject, ChangeID: c.ID, ExpectedVersion: c.Version, Reason: "redo with CONCURRENTLY"})
	if err != nil || res.Status != policy.Rejected {
		t.Fatalf("%+v %v", res, err)
	}
	// edit after reject returns to draft
	e, err := f.s.EditChange(f.ctx, userActor(f.B), c.ID, res.Version, []File{vFile})
	if err != nil || e.Status != policy.Draft {
		t.Fatalf("edit after reject: %+v %v", e, err)
	}
}

// P-AC8, P-AC20
func TestManifest_EditMakesStale(t *testing.T) {
	f := newFx(t)
	c, p := f.rehearsed(t, userActor(f.D), proof.VerdictGreen)
	res, err := f.s.Decide(f.ctx, userActor(f.B), approveReq(c, p, f.envA))
	if err != nil {
		t.Fatal(err)
	}
	edited := vFile
	edited.Body = []byte("CREATE INDEX CONCURRENTLY i ON public.t (a, b);")
	e, err := f.s.EditChange(f.ctx, userActor(f.D), c.ID, res.Version, []File{edited})
	if err != nil || e.Status != policy.Stale {
		t.Fatalf("edit approved: %+v %v", e, err)
	}
	aps, _ := f.s.Approvals(f.ctx, c.ID)
	if len(aps) != 1 || aps[0].SupersededAt == nil {
		t.Fatalf("approval not superseded: %+v", aps)
	}
	_, err = f.s.Decide(f.ctx, userActor(f.B2), approveReq(e, p, f.envA))
	wantCode(t, err, policy.CodeInvalidTransition)
	// lint → rehearse → approve again works
	e, err = f.s.LintChange(f.ctx, userActor(f.D), e.ID, e.Version)
	if err != nil || e.Status != policy.Linted {
		t.Fatalf("lint stale: %+v %v", e, err)
	}
	e2, p2 := f.rehearse(t, userActor(f.D), e, proof.VerdictGreen)
	if _, err := f.s.Decide(f.ctx, userActor(f.B2), approveReq(e2, p2, f.envA)); err != nil {
		t.Fatal(err)
	}

	// P-AC20: editing a linted change returns it to draft
	l, _ := f.s.CreateChange(f.ctx, userActor(f.D), ChangeInput{ProjectID: f.PA.ID, Files: []File{vFile}})
	l, _ = f.s.LintChange(f.ctx, userActor(f.D), l.ID, l.Version)
	l, err = f.s.EditChange(f.ctx, userActor(f.D), l.ID, l.Version, []File{edited})
	if err != nil || l.Status != policy.Draft {
		t.Fatalf("edit linted: %+v %v", l, err)
	}
	// a stale version number is refused
	if _, err := f.s.EditChange(f.ctx, userActor(f.D), l.ID, l.Version-1, []File{vFile}); err == nil {
		t.Fatal("edit with old version accepted")
	}
}

// P-AC9
func TestManifest_BudgetChangeMakesStale(t *testing.T) {
	f := newFx(t)
	c, p := f.rehearsed(t, userActor(f.D), proof.VerdictGreen)
	d, _ := f.s.CreateChange(f.ctx, userActor(f.D), ChangeInput{ProjectID: f.PA.ID, Files: []File{vFile}})
	if err := f.s.SetBudget(f.ctx, userActor(f.B), f.PA.ID, budgetKey, 300); err != nil {
		t.Fatal(err)
	}
	if got := f.status(t, c.ID); got != policy.Stale {
		t.Fatalf("status after budget change %s", got)
	}
	if got := f.status(t, d.ID); got != policy.Draft {
		t.Fatalf("draft changed by budget change: %s", got)
	}
	_, err := f.s.Decide(f.ctx, userActor(f.B), approveReq(c, p, f.envA))
	wantCode(t, err, policy.CodeInvalidTransition)

	// input changed without a mutation path (engine upgrade): recomputation catches it
	g, pg := f.rehearsed(t, userActor(f.D), proof.VerdictGreen)
	f.s.opts.EngineOverlay = func(m *proof.Manifest) { m.EngineVersion = "0.2.0" }
	_, err = f.s.Decide(f.ctx, userActor(f.B), approveReq(g, pg, f.envA))
	wantCode(t, err, policy.CodeProofStale)
	if got := f.status(t, g.ID); got != policy.Stale {
		t.Fatalf("status after proof_stale %s", got)
	}
}

// P-AC16: a budget update and an approval of the same project, in both orders.
func TestApprove_ConcurrentBudgetUpdate(t *testing.T) {
	invariantHolds := func(t *testing.T, f *fx) {
		t.Helper()
		var n int
		err := f.s.pool.QueryRow(f.ctx, `SELECT count(*) FROM approvals a JOIN change_requests c ON c.id = a.cr_id
			JOIN projects p ON p.id = c.project_id WHERE a.superseded_at IS NULL AND a.inputs_rev <> p.inputs_rev`).Scan(&n)
		if err != nil || n != 0 {
			t.Fatalf("live approvals on old inputs: %d %v", n, err)
		}
	}
	// The held transaction is the barrier. Release it only once Postgres
	// reports the contender blocked on its project SELECT, not after a delay.
	blocked := func(t *testing.T, f *fx, tx pgx.Tx, done <-chan struct{}) {
		t.Helper()
		ctx, cancel := context.WithTimeout(f.ctx, 10*time.Second)
		defer cancel()
		for {
			select {
			case <-done:
				t.Fatal("contender completed before the project barrier was released")
			default:
			}
			var waiting bool
			err := f.s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_stat_activity
                WHERE datname=current_database() AND $1=ANY(pg_blocking_pids(pid))
                AND wait_event_type='Lock' AND query LIKE '%FROM projects%')`, tx.Conn().PgConn().PID()).Scan(&waiting)
			if err != nil {
				t.Fatalf("project lock barrier: %v", err)
			}
			if waiting {
				return
			}
		}
	}

	t.Run("budget update commits first", func(t *testing.T) {
		f := newFx(t)
		c, p := f.rehearsed(t, userActor(f.D), proof.VerdictGreen)
		tx, err := f.s.pool.Begin(f.ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback(f.ctx)
		if err := f.s.SetBudgetTx(f.ctx, tx, userActor(f.B), f.PA.ID, budgetKey, 300); err != nil {
			t.Fatal(err)
		}
		done := make(chan struct{})
		var derr error
		go func() { defer close(done); _, derr = f.s.Decide(f.ctx, userActor(f.B2), approveReq(c, p, f.envA)) }()
		blocked(t, f, tx, done)
		if err := tx.Commit(f.ctx); err != nil {
			t.Fatal(err)
		}
		<-done
		if !policy.Refuse(policy.CodeInvalidTransition).Is(derr) && !policy.Refuse(policy.CodeProofStale).Is(derr) &&
			!policy.Refuse(policy.CodeProofChanged).Is(derr) { // P-AC16: any of the three
			t.Fatalf("approval after budget update: %v", derr)
		}
		if f.status(t, c.ID) != policy.Stale {
			t.Fatal("change not stale")
		}
		invariantHolds(t, f)
	})

	t.Run("approval commits first", func(t *testing.T) {
		f := newFx(t)
		c, p := f.rehearsed(t, userActor(f.D), proof.VerdictGreen)
		tx, err := f.s.pool.Begin(f.ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback(f.ctx)
		if _, err := f.s.DecideTx(f.ctx, tx, userActor(f.B), approveReq(c, p, f.envA)); err != nil {
			t.Fatal(err)
		}
		done := make(chan struct{})
		var berr error
		go func() { defer close(done); berr = f.s.SetBudget(f.ctx, userActor(f.B), f.PA.ID, budgetKey, 300) }()
		blocked(t, f, tx, done)
		if err := tx.Commit(f.ctx); err != nil {
			t.Fatal(err)
		}
		<-done
		if berr != nil {
			t.Fatal(berr)
		}
		if f.status(t, c.ID) != policy.Stale {
			t.Fatal("approved change not stale after budget update")
		}
		aps, _ := f.s.Approvals(f.ctx, c.ID)
		if len(aps) != 1 || aps[0].SupersededAt == nil {
			t.Fatalf("approval not superseded: %+v", aps)
		}
		invariantHolds(t, f)
	})
}

var _ = pgx.ErrNoRows
