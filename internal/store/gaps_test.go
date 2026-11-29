//go:build integration

package store

import (
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/pgairlock/pgairlock/internal/policy"
	"github.com/pgairlock/pgairlock/pkg/proof"
)

// Regression tests for the spec gaps found after review rounds 3–5 (PR #54, #57).

// P-AC12
func TestApproveWithException_ReasonLength(t *testing.T) {
	f := newFx(t)
	exc := func(c Change, p proof.Proof, reason string) DecisionRequest {
		r := approveReq(c, p, f.envA)
		r.Action, r.Reason = policy.ApproveWithException, reason
		return r
	}
	amber, pa := f.rehearsed(t, userActor(f.D), proof.VerdictAmber)
	_, err := f.s.Decide(f.ctx, userActor(f.B), exc(amber, pa, strings.Repeat("x", 19)))
	wantCode(t, err, policy.CodeReasonRequired)
	if f.status(t, amber.ID) != policy.RehearsedAmber {
		t.Fatal("19-character reason changed the status")
	}
	res, err := f.s.Decide(f.ctx, userActor(f.B), exc(amber, pa, strings.Repeat("y", 20)))
	if err != nil || res.Status != policy.ApprovedWithException {
		t.Fatalf("20-character reason: %+v %v", res, err)
	}
	green, pg := f.rehearsed(t, userActor(f.D), proof.VerdictGreen)
	_, err = f.s.Decide(f.ctx, userActor(f.B), exc(green, pg, strings.Repeat("y", 20)))
	wantCode(t, err, policy.CodeInvalidTransition)
	red, pr := f.rehearsed(t, userActor(f.D), proof.VerdictRed)
	_, err = f.s.Decide(f.ctx, userActor(f.B), exc(red, pr, strings.Repeat("y", 20)))
	wantCode(t, err, policy.CodeExceptionNotAllowedForRed)
}

// P-AC14 (concurrent same key): one decision runs, the other replays it.
func TestApprove_IdempotencyConcurrent(t *testing.T) {
	f := newFx(t)
	c, p := f.rehearsed(t, userActor(f.D), proof.VerdictGreen)
	req := approveReq(c, p, f.envA)
	req.IdempotencyKey = "same-key"
	var start, wg sync.WaitGroup
	start.Add(1)
	res := make([]DecisionResult, 2)
	errs := make([]error, 2)
	for i := range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			start.Wait()
			res[i], errs[i] = f.s.Decide(f.ctx, userActor(f.B), req)
		}()
	}
	start.Done()
	wg.Wait()
	if errs[0] != nil || errs[1] != nil || res[0] != res[1] {
		t.Fatalf("responses differ: %+v %v / %+v %v", res[0], errs[0], res[1], errs[1])
	}
	if aps, _ := f.s.Approvals(f.ctx, c.ID); len(aps) != 1 {
		t.Fatalf("%d approval rows", len(aps))
	}
}

// P-AC24: the key is scoped by the concrete route (including the change id).
func TestApprove_IdempotencyRouteScoped(t *testing.T) {
	f := newFx(t)
	c1, p1 := f.rehearsed(t, userActor(f.D), proof.VerdictGreen)
	c2, p2 := f.rehearsed(t, userActor(f.D), proof.VerdictGreen)
	r1, r2 := approveReq(c1, p1, f.envA), approveReq(c2, p2, f.envA)
	const sameForBoth = "idem-test-1" // one idempotency value for two routes, not a secret
	r1.IdempotencyKey = sameForBoth
	r2.IdempotencyKey = sameForBoth
	if _, err := f.s.Decide(f.ctx, userActor(f.B), r1); err != nil {
		t.Fatal(err)
	}
	res, err := f.s.Decide(f.ctx, userActor(f.B), r2)
	if err != nil || res.ChangeID != c2.ID || res.Status != policy.Approved {
		t.Fatalf("same key on another change must be a new request: %+v %v", res, err)
	}
	// and on another action of the same change: the same value is a new request
	rej := DecisionRequest{Action: policy.Reject, ChangeID: c1.ID, ExpectedVersion: c1.Version, Reason: "no"}
	rej.IdempotencyKey = sameForBoth
	_, err = f.s.Decide(f.ctx, userActor(f.B), rej)
	wantCode(t, err, policy.CodeInvalidTransition) // evaluated, not replayed and not idempotency_key_reused
	es, _ := f.s.Audit(f.ctx, AuditFilter{ChangeID: c1.ID})
	denied := 0
	for _, e := range es {
		if e.Action == string(policy.Reject) && e.Result == "denied" && e.ErrorCode == policy.CodeInvalidTransition {
			denied++
		}
	}
	if denied != 1 {
		t.Fatalf("the reject was not evaluated and persisted as its own refusal: %d denied reject rows", denied)
	}
}

// P-AC22
func TestDecision_ApproveVsRejectCAS(t *testing.T) {
	f := newFx(t)
	c, p := f.rehearsed(t, userActor(f.D), proof.VerdictGreen)
	var read sync.WaitGroup
	read.Add(2)
	f.s.hookAfterRead = func() { read.Done(); read.Wait() }
	reqs := []struct {
		a   Actor
		req DecisionRequest
	}{
		{userActor(f.B), approveReq(c, p, f.envA)},
		{userActor(f.B2), DecisionRequest{Action: policy.Reject, ChangeID: c.ID, ExpectedVersion: c.Version, Reason: "not today"}},
	}
	errs := make([]error, 2)
	var wg sync.WaitGroup
	for i, r := range reqs {
		wg.Add(1)
		go func() { defer wg.Done(); _, errs[i] = f.s.Decide(f.ctx, r.a, r.req) }()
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
			t.Errorf("unexpected %v", err)
		}
	}
	if ok != 1 || changed != 1 {
		t.Fatalf("ok=%d proof_changed=%d (%v)", ok, changed, errs)
	}
	if aps, _ := f.s.Approvals(f.ctx, c.ID); len(aps) != 1 {
		t.Fatalf("%d decision rows", len(aps))
	}
}

// P-AC23: a stale write whose loaded status/version no longer matches is a
// lost compare-and-swap: proof_changed, nothing superseded.
func TestStaleWrite_LostCASChangesNothing(t *testing.T) {
	f := newFx(t)
	c, p := f.rehearsed(t, userActor(f.D), proof.VerdictGreen)
	// The approval will find a recomputed manifest mismatch (engine upgrade) and try to mark the change stale…
	f.s.opts.EngineOverlay = func(m *proof.Manifest) { m.EngineVersion = "0.2.0" }
	var fired atomic.Bool
	var rejectErr error
	f.s.hookAfterRead = func() {
		if !fired.CompareAndSwap(false, true) {
			return // the nested reject's own Decide passes through
		}
		// …but between its read and its stale write, another DBA rejects the change.
		_, rejectErr = f.s.Decide(f.ctx, userActor(f.B2), DecisionRequest{Action: policy.Reject, ChangeID: c.ID,
			ExpectedVersion: c.Version, Reason: "superseded by CR-2"})
	}
	_, err := f.s.Decide(f.ctx, userActor(f.B), approveReq(c, p, f.envA))
	if rejectErr != nil {
		t.Fatalf("concurrent reject: %v", rejectErr)
	}
	wantCode(t, err, policy.CodeProofChanged)
	if got := f.status(t, c.ID); got != policy.Rejected {
		t.Fatalf("status %s, want the concurrent reject to stand", got)
	}
	aps, _ := f.s.Approvals(f.ctx, c.ID)
	if len(aps) != 1 || aps[0].Decision != string(policy.Rejected) || aps[0].SupersededAt != nil {
		t.Fatalf("lost stale CAS superseded something: %+v", aps)
	}
}

// P-AC25: every refused decision commits a denied audit row and its idempotent
// response; the change is unchanged.
func TestDecision_RefusalAuditCommitted(t *testing.T) {
	f := newFx(t)
	c, p := f.rehearsed(t, userActor(f.D), proof.VerdictGreen)
	cases := []struct {
		name string
		mut  func(r *DecisionRequest)
		code string
	}{
		{"step 4 environment", func(r *DecisionRequest) { r.EnvironmentID = f.envB.ID }, policy.CodeEnvironmentNotInProject},
		{"step 4 from-schema", func(r *DecisionRequest) { r.ExpectedFromSchemaSHA = shaOf('e') }, policy.CodeFromSchemaMismatch},
		{"step 6 CAS", func(r *DecisionRequest) { r.ExpectedVersion = c.Version - 1 }, policy.CodeProofChanged},
	}
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := approveReq(c, p, f.envA)
			tc.mut(&r)
			r.IdempotencyKey = "refusal-" + string(rune('a'+i))
			before := f.auditCount(t, string(policy.Approve), "denied", c.ID)
			_, err := f.s.Decide(f.ctx, userActor(f.B), r)
			wantCode(t, err, tc.code)
			if got := f.auditCount(t, string(policy.Approve), "denied", c.ID); got != before+1 {
				t.Fatalf("denied audit rows %d → %d", before, got)
			}
			es, _ := f.s.Audit(f.ctx, AuditFilter{ChangeID: c.ID})
			if last := es[len(es)-1]; last.ErrorCode != tc.code || last.Result != "denied" {
				t.Fatalf("last audit row %+v", last)
			}
			_, again := f.s.Decide(f.ctx, userActor(f.B), r)
			wantCode(t, again, tc.code) // replayed from the committed idempotency record
			if got := f.auditCount(t, string(policy.Approve), "denied", c.ID); got != before+1 {
				t.Fatal("replay ran the decision again")
			}
			if f.status(t, c.ID) != policy.RehearsedGreen {
				t.Fatal("refusal changed the status")
			}
		})
	}
}
