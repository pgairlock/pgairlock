package policy

// Error codes shared by the approval and authorization specs.
const (
	CodeNotFound                  = "not_found"
	CodeUnauthenticated           = "unauthenticated"
	CodeScopeDenied               = "scope_denied"
	CodeAgentTokensCannotApprove  = "agent_tokens_cannot_approve"
	CodeRoleRequiredDBA           = "role_required_dba"
	CodeAuthorCannotApprove       = "author_cannot_approve"
	CodeInvalidTransition         = "invalid_transition"
	CodeProofNotGreen             = "proof_not_green"
	CodeExceptionNotAllowedForRed = "exception_not_allowed_for_red"
	CodeReasonRequired            = "reason_required"
	CodeEnvironmentNotInProject   = "environment_not_in_project"
	CodeFromSchemaMismatch        = "from_schema_mismatch"
	CodeProofStale                = "proof_stale"
	CodeProofChanged              = "proof_changed"
	CodeIdempotencyKeyReused      = "idempotency_key_reused"
	CodeAuthorOrDBARequired       = "author_or_dba_required"
	CodeConnectionInUse           = "connection_in_use"
	CodeRunConcurrencyLimit       = "run_concurrency_limit"
	CodeRunHourlyLimit            = "run_hourly_limit"
)

var httpStatus = map[string]int{
	CodeNotFound:                  404,
	CodeUnauthenticated:           401,
	CodeScopeDenied:               403,
	CodeAgentTokensCannotApprove:  403,
	CodeRoleRequiredDBA:           403,
	CodeAuthorCannotApprove:       403,
	CodeInvalidTransition:         409,
	CodeProofNotGreen:             409,
	CodeExceptionNotAllowedForRed: 409,
	CodeReasonRequired:            422,
	CodeEnvironmentNotInProject:   422,
	CodeFromSchemaMismatch:        409,
	CodeProofStale:                409,
	CodeProofChanged:              409,
	CodeIdempotencyKeyReused:      422,
	CodeAuthorOrDBARequired:       403,
	CodeConnectionInUse:           409,
	CodeRunConcurrencyLimit:       429,
	CodeRunHourlyLimit:            429,
}

// Codes lists every policy error code.
func Codes() []string {
	out := make([]string, 0, len(httpStatus))
	for c := range httpStatus {
		out = append(out, c)
	}
	return out
}

// Error is a policy refusal. It maps to an HTTP status and to CLI exit code 4.
type Error struct {
	Code string
	HTTP int
}

func (e *Error) Error() string { return "policy: " + e.Code }

// Is matches any policy error with the same code.
func (e *Error) Is(target error) bool {
	t, ok := target.(*Error)
	return ok && t.Code == e.Code
}

// Refuse builds a policy error for code.
func Refuse(code string) *Error {
	status, ok := httpStatus[code]
	if !ok {
		status = 500
	}
	return &Error{Code: code, HTTP: status}
}
