package envelope

import (
	"encoding/json"
	"reflect"
	"sort"
	"testing"

	"github.com/pgairlock/pgairlock/internal/policy"
	"github.com/pgairlock/pgairlock/pkg/proof"
	"github.com/pgairlock/pgairlock/schema"
)

// Policy refusals exit 4 (approval and authz specs); not_found stays a usage error.
func TestExitCodePolicyRefusals(t *testing.T) {
	for _, c := range policy.Codes() {
		want := ExitPolicy
		if c == policy.CodeNotFound {
			want = ExitUsage
		}
		if got := ExitCodeForError(c); got != want {
			t.Errorf("ExitCodeForError(%q) = %d, want %d", c, got, want)
		}
	}
}

func keys(t *testing.T, b []byte) []string {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	var k []string
	for key := range m {
		k = append(k, key)
	}
	sort.Strings(k)
	return k
}

func TestErrorEnvelopeMatchesContract(t *testing.T) {
	e := Fail(CodeProofRed, "Proof for CR-1 is red: write_stall_budget.public.customer_interactions broken (O-7).")
	e.NextAction = "pgairlock rehearse CR-1"
	e.Recovery = []string{"Use CREATE INDEX CONCURRENTLY in a -- pgairlock:no-transaction file (PGA001, PGA007)"}
	e.Diagnostics = Diagnostics{RequestID: "req-1", DurationMS: 4120}
	b, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"data", "diagnostics", "error", "hints", "next_action", "ok", "recovery"}
	if got := keys(t, b); !reflect.DeepEqual(got, want) {
		t.Fatalf("keys %v, want %v", got, want)
	}
	if err := schema.Validate("envelope.v1.json", b); err != nil {
		t.Fatalf("not schema-valid: %v\n%s", err, b)
	}
	var back map[string]any
	_ = json.Unmarshal(b, &back)
	if back["ok"] != false || back["data"] != nil {
		t.Fatalf("error envelope must have ok=false, data=null: %s", b)
	}
	if h, ok := back["hints"].([]any); !ok || len(h) != 0 {
		t.Fatalf("hints must serialize as [], got %v", back["hints"])
	}
}

func TestOKEnvelope(t *testing.T) {
	e := OK(map[string]string{"verdict": "green"})
	b, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	if err := schema.Validate("envelope.v1.json", b); err != nil {
		t.Fatalf("not schema-valid: %v\n%s", err, b)
	}
	var back map[string]any
	_ = json.Unmarshal(b, &back)
	if back["ok"] != true || back["error"] != nil {
		t.Fatalf("ok envelope must have ok=true, error=null: %s", b)
	}
	if _, present := back["next_action"]; present {
		t.Fatal("empty next_action must be omitted")
	}
	for _, k := range []string{"recovery", "hints"} {
		if _, ok := back[k].([]any); !ok {
			t.Errorf("%s must serialize as [], got %v", k, back[k])
		}
	}
}

func TestExitCodeForVerdict(t *testing.T) {
	tests := map[proof.Verdict]int{
		proof.VerdictGreen: ExitOK,
		proof.VerdictRed:   ExitFindings,
		proof.VerdictAmber: ExitAmber,
		"purple":           ExitEnvironment,
	}
	for v, want := range tests {
		if got := ExitCodeForVerdict(v); got != want {
			t.Errorf("ExitCodeForVerdict(%q) = %d, want %d", v, got, want)
		}
	}
}

func TestExitCode(t *testing.T) {
	if ExitOK != 0 || ExitFindings != 1 || ExitUsage != 2 || ExitAmber != 3 || ExitPolicy != 4 || ExitEnvironment != 5 {
		t.Fatal("exit code constants drifted from the contract (0..5)")
	}
	tests := []struct {
		env  Envelope
		want int
	}{
		{OK(nil), ExitOK},
		{Fail(CodeLintFindings, "2 findings"), ExitFindings},
		{Fail(CodeProofRed, "red"), ExitFindings},
		{Fail(CodeUsage, "unknown flag --foo"), ExitUsage},
		{Fail(CodeInvalidInput, "bad change id"), ExitUsage},
		{Fail(CodeNotFound, "CR-9 not found"), ExitUsage},
		{Fail(CodeProofAmber, "amber"), ExitAmber},
		{Fail(CodePolicyRefused, "author cannot approve"), ExitPolicy},
		{Fail(CodeUnauthorized, "token expired"), ExitPolicy},
		{Fail(CodeEnvironment, "lab database unreachable"), ExitEnvironment},
		{Fail("something_new", "unmapped"), ExitEnvironment},
		{Envelope{OK: false}, ExitEnvironment}, // error missing: never report success
	}
	for _, tt := range tests {
		code := "<nil>"
		if tt.env.Error != nil {
			code = tt.env.Error.Code
		}
		if got := tt.env.ExitCode(); got != tt.want {
			t.Errorf("ExitCode(ok=%v, code=%s) = %d, want %d", tt.env.OK, code, got, tt.want)
		}
	}
}

// The generated CLI reference documents every exit code an error code or a
// verdict can produce.
func TestExitCodeDocsCoverMapping(t *testing.T) {
	documented := map[int]bool{}
	for i, d := range ExitCodeDocs {
		if d.Code != i || d.Meaning == "" {
			t.Errorf("ExitCodeDocs[%d] = %+v: want code %d with a meaning", i, d, i)
		}
		documented[d.Code] = true
	}
	for _, c := range ErrorCodes() {
		if !documented[ExitCodeForError(c)] {
			t.Errorf("error code %s exits %d, which ExitCodeDocs does not describe", c, ExitCodeForError(c))
		}
	}
	for _, v := range []proof.Verdict{proof.VerdictGreen, proof.VerdictRed, proof.VerdictAmber, "unknown"} {
		if !documented[ExitCodeForVerdict(v)] {
			t.Errorf("verdict %s exits %d, which ExitCodeDocs does not describe", v, ExitCodeForVerdict(v))
		}
	}
}
