package policy

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/pgairlock/pgairlock/pkg/proof"
)

func code(err error) string {
	var pe *Error
	if errors.As(err, &pe) {
		return pe.Code
	}
	if err != nil {
		return "non-policy:" + err.Error()
	}
	return ""
}

// TestTransitions_Table covers every status × action (P-AC2, P-AC13, P-AC20).
func TestTransitions_Table(t *testing.T) {
	type key struct {
		from Status
		act  Action
	}
	// Allowed transitions; every other (from, action) pair must be refused.
	allowed := map[key]Status{
		{Draft, Lint}: Linted,
		{Draft, Edit}: Draft, {Linted, Edit}: Draft,
		{RehearsedRed, Edit}: Stale, {RehearsedAmber, Edit}: Stale, {RehearsedGreen, Edit}: Stale,
		{Approved, Edit}: Stale, {ApprovedWithException, Edit}: Stale,
		{Stale, Lint}: Linted, {Stale, Edit}: Stale,
		{Rejected, Edit}:                       Draft,
		{RehearsedGreen, Approve}:              Approved,
		{RehearsedAmber, ApproveWithException}: ApprovedWithException,
		{RehearsedRed, Reject}:                 Rejected, {RehearsedAmber, Reject}: Rejected, {RehearsedGreen, Reject}: Rejected,
		{RehearsedRed, InputsChanged}: Stale, {RehearsedAmber, InputsChanged}: Stale, {RehearsedGreen, InputsChanged}: Stale,
		{Approved, InputsChanged}: Stale, {ApprovedWithException, InputsChanged}: Stale,
		// no proof yet, or already stale/rejected: an input change does nothing
		{Draft, InputsChanged}: Draft, {Linted, InputsChanged}: Linted,
		{Stale, InputsChanged}: Stale, {Rejected, InputsChanged}: Rejected,
	}
	// Refusals that are not invalid_transition (precedence step 4).
	special := map[key]string{
		{RehearsedRed, Approve}:              CodeProofNotGreen,
		{RehearsedAmber, Approve}:            CodeProofNotGreen,
		{RehearsedRed, ApproveWithException}: CodeExceptionNotAllowedForRed,
	}
	for _, from := range AllStatuses {
		for _, act := range AllActions {
			if act == Rehearse {
				continue // verdict-dependent, below
			}
			t.Run(fmt.Sprintf("%s/%s", from, act), func(t *testing.T) {
				got, err := Next(from, act, "")
				if want, ok := allowed[key{from, act}]; ok {
					if err != nil || got != want {
						t.Fatalf("Next = %s, %v; want %s", got, err, want)
					}
					return
				}
				want := CodeInvalidTransition
				if c, ok := special[key{from, act}]; ok {
					want = c
				}
				if code(err) != want {
					t.Fatalf("Next = %s, %v; want %s", got, err, want)
				}
			})
		}
	}
	rehearsable := map[Status]bool{Linted: true, RehearsedRed: true, RehearsedAmber: true, RehearsedGreen: true}
	verdicts := map[proof.Verdict]Status{proof.VerdictRed: RehearsedRed, proof.VerdictAmber: RehearsedAmber, proof.VerdictGreen: RehearsedGreen}
	for _, from := range AllStatuses {
		for v, want := range verdicts {
			t.Run(fmt.Sprintf("%s/rehearse_%s", from, v), func(t *testing.T) {
				got, err := Next(from, Rehearse, v)
				if rehearsable[from] {
					if err != nil || got != want {
						t.Fatalf("Next = %s, %v; want %s", got, err, want)
					}
				} else if code(err) != CodeInvalidTransition {
					t.Fatalf("Next = %s, %v; want invalid_transition", got, err)
				}
			})
		}
	}
	if _, err := Next(Linted, Rehearse, "purple"); code(err) != CodeInvalidTransition {
		t.Fatalf("unknown verdict accepted: %v", err)
	}
}

func okFacts(s Status) DecisionFacts {
	return DecisionFacts{Visible: true, IsDBA: true, Status: s, Reason: strings.Repeat("r", MinExceptionReason)}
}

// TestApprovePolicy_Rules: R01–R07 one at a time (P-AC2..P-AC6, P-AC12).
func TestApprovePolicy_Rules(t *testing.T) {
	tests := []struct {
		name string
		act  Action
		mut  func(f *DecisionFacts)
		want string
	}{
		{"approve green by DBA", Approve, func(f *DecisionFacts) { f.Status = RehearsedGreen }, ""},
		{"R01 approve red", Approve, func(f *DecisionFacts) { f.Status = RehearsedRed }, CodeProofNotGreen},
		{"R01 approve amber", Approve, func(f *DecisionFacts) { f.Status = RehearsedAmber }, CodeProofNotGreen},
		{"R01 approve draft", Approve, func(f *DecisionFacts) { f.Status = Draft }, CodeInvalidTransition},
		{"R01 approve linted", Approve, func(f *DecisionFacts) { f.Status = Linted }, CodeInvalidTransition},
		{"R01 approve stale", Approve, func(f *DecisionFacts) { f.Status = Stale }, CodeInvalidTransition},
		{"R01 approve approved", Approve, func(f *DecisionFacts) { f.Status = Approved }, CodeInvalidTransition},
		{"R02 author approves", Approve, func(f *DecisionFacts) { f.Status = RehearsedGreen; f.IsAuthor = true }, CodeAuthorCannotApprove},
		{"R02 author exception", ApproveWithException, func(f *DecisionFacts) { f.Status = RehearsedAmber; f.IsAuthor = true }, CodeAuthorCannotApprove},
		{"R02 author may reject", Reject, func(f *DecisionFacts) { f.Status = RehearsedRed; f.IsAuthor = true }, ""},
		{"R03 developer approves", Approve, func(f *DecisionFacts) { f.Status = RehearsedGreen; f.IsDBA = false }, CodeRoleRequiredDBA},
		{"R03 developer rejects", Reject, func(f *DecisionFacts) { f.Status = RehearsedRed; f.IsDBA = false }, CodeRoleRequiredDBA},
		{"R05 agent approve", Approve, func(f *DecisionFacts) { f.Status = RehearsedGreen; f.AgentToken = true }, CodeAgentTokensCannotApprove},
		{"R05 agent exception", ApproveWithException, func(f *DecisionFacts) { f.Status = RehearsedAmber; f.AgentToken = true }, CodeAgentTokensCannotApprove},
		{"R05 agent reject", Reject, func(f *DecisionFacts) { f.Status = RehearsedRed; f.AgentToken = true }, CodeAgentTokensCannotApprove},
		{"R06 exception on amber", ApproveWithException, func(f *DecisionFacts) { f.Status = RehearsedAmber }, ""},
		{"R06 exception on red", ApproveWithException, func(f *DecisionFacts) { f.Status = RehearsedRed }, CodeExceptionNotAllowedForRed},
		{"R06 exception on green", ApproveWithException, func(f *DecisionFacts) { f.Status = RehearsedGreen }, CodeInvalidTransition},
		{"R06 empty reason", ApproveWithException, func(f *DecisionFacts) { f.Status = RehearsedAmber; f.Reason = "" }, CodeReasonRequired},
		{"R06 reason 19 chars", ApproveWithException, func(f *DecisionFacts) { f.Status = RehearsedAmber; f.Reason = strings.Repeat("x", 19) }, CodeReasonRequired},
		{"R06 whitespace padding does not count", ApproveWithException, func(f *DecisionFacts) {
			f.Status = RehearsedAmber
			f.Reason = "   " + strings.Repeat("x", 18) + "   "
		}, CodeReasonRequired},
		{"R06 reason counts characters not bytes", ApproveWithException, func(f *DecisionFacts) {
			f.Status = RehearsedAmber
			f.Reason = strings.Repeat("ż", 20)
		}, ""},
		{"R07 reject without reason", Reject, func(f *DecisionFacts) { f.Status = RehearsedGreen; f.Reason = " " }, CodeReasonRequired},
		{"R07 reject short reason ok", Reject, func(f *DecisionFacts) { f.Status = RehearsedGreen; f.Reason = "no" }, ""},
		{"reject on approved", Reject, func(f *DecisionFacts) { f.Status = Approved }, CodeInvalidTransition},
		{"approve needs no reason", Approve, func(f *DecisionFacts) { f.Status = RehearsedGreen; f.Reason = "" }, ""},
		{"not visible", Approve, func(f *DecisionFacts) { f.Status = RehearsedGreen; f.Visible = false }, CodeNotFound},
		{"lint is not a decision", Lint, func(f *DecisionFacts) { f.Status = Draft }, CodeInvalidTransition},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := okFacts("")
			tt.mut(&f)
			if got := code(CheckDecision(tt.act, f)); got != tt.want {
				t.Fatalf("CheckDecision = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestApprovePolicy_ErrorPrecedence: when several checks fail, the first in
// spec order wins (P-AC19).
func TestApprovePolicy_ErrorPrecedence(t *testing.T) {
	all := DecisionFacts{Visible: false, AgentToken: true, IsDBA: false, IsAuthor: true, Status: Draft, Reason: ""}
	steps := []struct {
		fix  func(f *DecisionFacts)
		want string
	}{
		{func(f *DecisionFacts) {}, CodeNotFound},
		{func(f *DecisionFacts) { f.Visible = true }, CodeAgentTokensCannotApprove},
		{func(f *DecisionFacts) { f.AgentToken = false }, CodeRoleRequiredDBA},
		{func(f *DecisionFacts) { f.IsDBA = true }, CodeAuthorCannotApprove},
		{func(f *DecisionFacts) { f.IsAuthor = false }, CodeInvalidTransition},
		{func(f *DecisionFacts) { f.Status = RehearsedRed }, CodeExceptionNotAllowedForRed},
		{func(f *DecisionFacts) { f.Status = RehearsedAmber }, CodeReasonRequired},
		{func(f *DecisionFacts) { f.Reason = strings.Repeat("y", 25) }, ""},
	}
	f := all
	for i, s := range steps {
		s.fix(&f)
		if got := code(CheckDecision(ApproveWithException, f)); got != s.want {
			t.Fatalf("step %d: got %q, want %q (facts %+v)", i, got, s.want, f)
		}
	}
	// P-AC19 literally.
	if got := code(CheckDecision(Approve, DecisionFacts{Visible: true, IsDBA: true, IsAuthor: true, Status: Linted})); got != CodeAuthorCannotApprove {
		t.Fatalf("linted by B, approved by B: %q", got)
	}
	if got := code(CheckDecision(Approve, DecisionFacts{Visible: true, IsDBA: true, Status: Linted})); got != CodeInvalidTransition {
		t.Fatalf("linted by D, approved by B: %q", got)
	}
	// approve: proof_not_green (step 4) beats nothing else; red approve by DBA
	if got := code(CheckDecision(Approve, DecisionFacts{Visible: true, IsDBA: true, Status: RehearsedRed})); got != CodeProofNotGreen {
		t.Fatalf("approve red: %q", got)
	}
}

func TestBindingAndFreshness(t *testing.T) {
	if code(CheckBinding(false, "sha256:a", "sha256:a")) != CodeEnvironmentNotInProject {
		t.Fatal("missing environment not refused")
	}
	if code(CheckBinding(true, "sha256:a", "sha256:b")) != CodeFromSchemaMismatch {
		t.Fatal("from-schema mismatch not refused")
	}
	if code(CheckBinding(false, "sha256:a", "sha256:b")) != CodeEnvironmentNotInProject {
		t.Fatal("environment check must come before from-schema")
	}
	if err := CheckBinding(true, "sha256:a", "sha256:a"); err != nil {
		t.Fatal(err)
	}

	if code(CheckFresh(3, 4, "m", "m")) != CodeProofStale {
		t.Fatal("older inputs_rev not stale")
	}
	if code(CheckFresh(4, 4, "m2", "m")) != CodeProofStale {
		t.Fatal("recomputed manifest mismatch not stale")
	}
	if err := CheckFresh(4, 4, "m", "m"); err != nil {
		t.Fatal(err)
	}

	cur := Seen{ProofDigest: "d", ManifestSHA: "m", Version: 3}
	for name, seen := range map[string]Seen{
		"digest":   {ProofDigest: "d0", ManifestSHA: "m", Version: 3},
		"manifest": {ProofDigest: "d", ManifestSHA: "m0", Version: 3},
		"version":  {ProofDigest: "d", ManifestSHA: "m", Version: 2},
	} {
		if code(CheckSeen(seen, cur)) != CodeProofChanged {
			t.Errorf("%s change not detected", name)
		}
	}
	if err := CheckSeen(cur, cur); err != nil {
		t.Fatal(err)
	}
}

func TestIdempotency(t *testing.T) {
	replay, err := Idempotency(nil, "b1")
	if replay || err != nil {
		t.Fatalf("first use: replay=%v err=%v", replay, err)
	}
	replay, err = Idempotency(&IdempotencyRecord{BodySHA: "b1"}, "b1")
	if !replay || err != nil {
		t.Fatalf("same body: replay=%v err=%v", replay, err)
	}
	if _, err := Idempotency(&IdempotencyRecord{BodySHA: "b1"}, "b2"); code(err) != CodeIdempotencyKeyReused {
		t.Fatalf("other body: %v", err)
	}
}

func TestErrorHTTPStatus(t *testing.T) {
	want := map[string]int{
		CodeNotFound: 404, CodeUnauthenticated: 401, CodeScopeDenied: 403, CodeAgentTokensCannotApprove: 403,
		CodeRoleRequiredDBA: 403, CodeAuthorCannotApprove: 403, CodeInvalidTransition: 409, CodeProofNotGreen: 409,
		CodeExceptionNotAllowedForRed: 409, CodeReasonRequired: 422, CodeEnvironmentNotInProject: 422,
		CodeFromSchemaMismatch: 409, CodeProofStale: 409, CodeProofChanged: 409, CodeIdempotencyKeyReused: 422,
	}
	for c, status := range want {
		if got := Refuse(c).HTTP; got != status {
			t.Errorf("%s: HTTP %d, want %d", c, got, status)
		}
	}
	if !errors.Is(Refuse(CodeProofStale), Refuse(CodeProofStale)) {
		t.Fatal("errors.Is must match on code")
	}
}

// Delete and title/intent edits apply only to drafts (no proof yet): draft and linted.
func TestDraftOnlyActions(t *testing.T) {
	for _, s := range AllStatuses {
		for _, hadProof := range []bool{false, true} {
			want := ""
			if (s != Draft && s != Linted) || hadProof {
				want = CodeInvalidTransition
			}
			if got := code(CanDeleteDraft(s, hadProof)); got != want {
				t.Errorf("delete from %s (had proof %v): %q, want %q", s, hadProof, got, want)
			}
			if got := code(CanEditMetadata(s, hadProof)); got != want {
				t.Errorf("edit title/intent from %s (had proof %v): %q, want %q", s, hadProof, got, want)
			}
		}
	}
}

func TestAuthorOrDBA(t *testing.T) {
	cases := []struct {
		author, dba bool
		want        string
	}{{true, false, ""}, {false, true, ""}, {true, true, ""}, {false, false, CodeAuthorOrDBARequired}}
	for _, c := range cases {
		if got := code(AuthorOrDBA(c.author, c.dba)); got != c.want {
			t.Errorf("author=%v dba=%v: %q, want %q", c.author, c.dba, got, c.want)
		}
	}
	if Refuse(CodeAuthorOrDBARequired).HTTP != 403 || Refuse(CodeConnectionInUse).HTTP != 409 {
		t.Fatal("HTTP status of the new codes")
	}
}
