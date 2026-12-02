package envelope

import (
	"encoding/json"
	"slices"

	"github.com/pgairlock/pgairlock/internal/policy"
	"github.com/pgairlock/pgairlock/pkg/proof"
)

// Envelope mirrors schema/envelope.v1.json. On error, Data is nil and Error is
// set; on success, Error is nil and Data may be nil for a command with no result.
type Envelope struct {
	OK          bool        `json:"ok"`
	Data        any         `json:"data"`
	Error       *Error      `json:"error"`
	NextAction  string      `json:"next_action,omitempty"`
	Recovery    []string    `json:"recovery"`
	Hints       []string    `json:"hints"`
	Diagnostics Diagnostics `json:"diagnostics"`
}

type Error struct {
	Fields  map[string]string `json:"fields,omitempty"`
	Code    string            `json:"code"`
	Message string            `json:"message"`
}

type Diagnostics struct {
	RequestID  string `json:"request_id"`
	DurationMS int64  `json:"duration_ms"`
}

// Error codes. Each maps to exactly one CLI exit code (see ExitCodeForError).
const (
	CodeLintFindings  = "lint_findings"
	CodeProofRed      = "proof_red"
	CodeProofAmber    = "proof_amber"
	CodeUsage         = "usage"
	CodeInvalidInput  = "invalid_input"
	CodeNotFound      = "not_found"
	CodePolicyRefused = "policy_refused"
	CodeUnauthorized  = "unauthorized"
	CodeEnvironment   = "environment"
)

// CLI exit codes (contract §5).
const (
	ExitOK          = 0 // green / ok
	ExitFindings    = 1 // findings / red
	ExitUsage       = 2
	ExitAmber       = 3
	ExitPolicy      = 4 // policy refusal
	ExitEnvironment = 5
)

var exitByCode = map[string]int{
	CodeLintFindings:  ExitFindings,
	CodeProofRed:      ExitFindings,
	CodeProofAmber:    ExitAmber,
	CodeUsage:         ExitUsage,
	CodeInvalidInput:  ExitUsage,
	CodeNotFound:      ExitUsage,
	CodePolicyRefused: ExitPolicy,
	CodeUnauthorized:  ExitPolicy,
	CodeEnvironment:   ExitEnvironment,
}

// Every policy refusal (approval and authz specs) exits 4, except not_found,
// which keeps the usage mapping above.
func init() {
	for _, c := range policy.Codes() {
		if _, ok := exitByCode[c]; !ok {
			exitByCode[c] = ExitPolicy
		}
	}
}

// OK wraps a successful payload.
func OK(data any) Envelope { return Envelope{OK: true, Data: data} }

// Fail builds an error envelope.
func Fail(code, message string) Envelope {
	return Envelope{OK: false, Error: &Error{Code: code, Message: message}}
}

// MarshalJSON writes recovery and hints as [] when empty, and forces
// data=null on errors and error=null on success.
func (e Envelope) MarshalJSON() ([]byte, error) {
	type plain Envelope
	q := plain(e)
	if q.Recovery == nil {
		q.Recovery = []string{}
	}
	if q.Hints == nil {
		q.Hints = []string{}
	}
	if q.OK {
		q.Error = nil
	} else {
		q.Data = nil
	}
	return json.Marshal(q)
}

// ExitCodeDoc describes one CLI exit code for the generated CLI reference.
type ExitCodeDoc struct {
	Code    int
	Meaning string
}

// ExitCodeDocs lists every CLI exit code, in order. TestExitCodeDocsCoverMapping
// fails when an exit code is mapped without an entry here.
var ExitCodeDocs = []ExitCodeDoc{
	{ExitOK, "green proof, no lint error findings, or the command succeeded"},
	{ExitFindings, "red proof, or lint findings at error severity"},
	{ExitUsage, "usage error: unknown command or flag, invalid arguments or input, or a name that does not exist"},
	{ExitAmber, "amber proof: the evidence is incomplete"},
	{ExitPolicy, "refused by policy, for example a DSN that is not the local lab, or a missing permission"},
	{ExitEnvironment, "environment error: the lab, the state database or a file could not be used"},
}

// ErrorCodes returns every error code that has an exit code mapping, sorted.
// Unmapped codes exit with ExitEnvironment.
func ErrorCodes() []string {
	out := make([]string, 0, len(exitByCode))
	for c := range exitByCode {
		out = append(out, c)
	}
	slices.Sort(out)
	return out
}

// ExitCodeForVerdict maps a proof color to the CLI exit code. An unknown
// color is an environment error, never success.
func ExitCodeForVerdict(v proof.Verdict) int {
	switch v {
	case proof.VerdictGreen:
		return ExitOK
	case proof.VerdictRed:
		return ExitFindings
	case proof.VerdictAmber:
		return ExitAmber
	default:
		return ExitEnvironment
	}
}

// ExitCodeForError maps an error code to the CLI exit code. Unmapped codes
// are environment errors (5).
func ExitCodeForError(code string) int {
	if c, ok := exitByCode[code]; ok {
		return c
	}
	return ExitEnvironment
}

// ExitCode returns the CLI exit code for this envelope. A failed envelope
// without an error is treated as an environment error.
func (e Envelope) ExitCode() int {
	if e.OK {
		return ExitOK
	}
	if e.Error == nil {
		return ExitEnvironment
	}
	return ExitCodeForError(e.Error.Code)
}
