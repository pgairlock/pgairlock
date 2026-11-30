// Package policy holds the change-request state machine and the approval
// rules (R01–R07) as pure functions. The store enforces them inside one
// transaction; adapters never set a status themselves.
package policy

import (
	"strings"
	"unicode/utf8"

	"github.com/pgairlock/pgairlock/pkg/proof"
)

type Status string

const (
	Draft                 Status = "draft"
	Linted                Status = "linted"
	RehearsedRed          Status = "rehearsed_red"
	RehearsedAmber        Status = "rehearsed_amber"
	RehearsedGreen        Status = "rehearsed_green"
	Approved              Status = "approved"
	ApprovedWithException Status = "approved_with_exception"
	Rejected              Status = "rejected"
	Deployed              Status = "deployed" // P2; no transition in v0.1
	Stale                 Status = "stale"
)

type Action string

const (
	Lint                 Action = "lint"
	Edit                 Action = "edit"
	Rehearse             Action = "rehearse"
	Approve              Action = "approve"
	ApproveWithException Action = "approve_with_exception"
	Reject               Action = "reject"
	InputsChanged        Action = "inputs_changed" // system: a manifest input of the project changed
)

var AllStatuses = []Status{Draft, Linted, RehearsedRed, RehearsedAmber, RehearsedGreen, Approved, ApprovedWithException, Rejected, Deployed, Stale}
var AllActions = []Action{Lint, Edit, Rehearse, Approve, ApproveWithException, Reject, InputsChanged}

// MinExceptionReason is the minimum length, in characters after trimming, of
// an approve-with-exception reason (R06).
const MinExceptionReason = 20

// IsRehearsed reports whether s is one of rehearsed_*.
func IsRehearsed(s Status) bool {
	return s == RehearsedRed || s == RehearsedAmber || s == RehearsedGreen
}

// HasProof reports whether a change in status s has a (possibly superseded) current proof
// that an edit or an input change makes stale.
func HasProof(s Status) bool {
	return IsRehearsed(s) || s == Approved || s == ApprovedWithException
}

// RehearsedStatus maps a verdict to its status.
func RehearsedStatus(v proof.Verdict) (Status, bool) {
	switch v {
	case proof.VerdictRed:
		return RehearsedRed, true
	case proof.VerdictAmber:
		return RehearsedAmber, true
	case proof.VerdictGreen:
		return RehearsedGreen, true
	}
	return "", false
}

// Next returns the status after action a from status from. verdict is used
// only for Rehearse. A refused transition returns a policy *Error:
// proof_not_green (approve on red/amber), exception_not_allowed_for_red, or
// invalid_transition for everything outside the table.
func Next(from Status, a Action, verdict proof.Verdict) (Status, error) {
	switch a {
	case Lint:
		if from == Draft || from == Stale {
			return Linted, nil
		}
	case Edit:
		switch {
		case from == Draft || from == Linted || from == Rejected:
			return Draft, nil
		case HasProof(from) || from == Stale:
			return Stale, nil
		}
	case Rehearse:
		if from == Linted || IsRehearsed(from) {
			if to, ok := RehearsedStatus(verdict); ok {
				return to, nil
			}
		}
	case Approve:
		switch from {
		case RehearsedGreen:
			return Approved, nil
		case RehearsedRed, RehearsedAmber:
			return from, Refuse(CodeProofNotGreen)
		}
	case ApproveWithException:
		switch from {
		case RehearsedAmber:
			return ApprovedWithException, nil
		case RehearsedRed:
			return from, Refuse(CodeExceptionNotAllowedForRed)
		}
	case Reject:
		if IsRehearsed(from) {
			return Rejected, nil
		}
	case InputsChanged:
		switch {
		case HasProof(from):
			return Stale, nil
		case from == Draft || from == Linted || from == Stale || from == Rejected:
			return from, nil // no proof to invalidate
		}
	}
	return from, Refuse(CodeInvalidTransition)
}

// isDraft reports whether a change is a draft that never had a proof: status
// draft or linted, and no proof recorded. The status alone is not enough: a
// rehearsed change can come back to linted (stale, then lint) or to draft
// (rejected, then edited) and keeps its proofs.
func isDraft(s Status, hadProof bool) bool { return (s == Draft || s == Linted) && !hadProof }

// CanDeleteDraft allows deleting a change request only while it is a draft
// that never had a proof. Everything else is invalid_transition.
func CanDeleteDraft(s Status, hadProof bool) error {
	if isDraft(s, hadProof) {
		return nil
	}
	return Refuse(CodeInvalidTransition)
}

// CanEditMetadata allows changing the title and intent only while the change is
// a draft that never had a proof. Title and intent are not manifest inputs, so
// the status is unchanged.
func CanEditMetadata(s Status, hadProof bool) error {
	if isDraft(s, hadProof) {
		return nil
	}
	return Refuse(CodeInvalidTransition)
}

// AuthorOrDBA is the rule for deleting a draft and editing its title or intent:
// the author (or the owner of the token that authored it) or a DBA of the team.
func AuthorOrDBA(isAuthor, isDBA bool) error {
	if isAuthor || isDBA {
		return nil
	}
	return Refuse(CodeAuthorOrDBARequired)
}

// IsDecision reports whether a is approve, approve with exception or reject.
func IsDecision(a Action) bool { return a == Approve || a == ApproveWithException || a == Reject }

// DecisionFacts are what the store has established about the caller and the
// change request before the binding checks.
type DecisionFacts struct {
	Visible    bool   // the change request's project is in the caller's teams (and the token's project)
	AgentToken bool   // the caller is an agent:propose token
	IsDBA      bool   // the caller (or token owner) has role dba in the project's team
	IsAuthor   bool   // the caller (or token owner) is the change request's author_owner
	Status     Status // current status
	Reason     string
}

// CheckDecision applies precedence steps 1–5 of the approval spec:
// not_found → agent scope → role → author (approve/exception only) →
// invalid_transition → proof_not_green / exception_not_allowed_for_red →
// reason_required.
func CheckDecision(a Action, f DecisionFacts) error {
	if !f.Visible {
		return Refuse(CodeNotFound)
	}
	if !IsDecision(a) {
		return Refuse(CodeInvalidTransition)
	}
	if f.AgentToken {
		return Refuse(CodeAgentTokensCannotApprove)
	}
	if !f.IsDBA {
		return Refuse(CodeRoleRequiredDBA)
	}
	if f.IsAuthor && a != Reject {
		return Refuse(CodeAuthorCannotApprove)
	}
	if !IsRehearsed(f.Status) || (a == ApproveWithException && f.Status == RehearsedGreen) {
		return Refuse(CodeInvalidTransition)
	}
	if _, err := Next(f.Status, a, ""); err != nil {
		return err
	}
	reason := strings.TrimSpace(f.Reason)
	switch a {
	case ApproveWithException:
		if utf8.RuneCountInString(reason) < MinExceptionReason {
			return Refuse(CodeReasonRequired)
		}
	case Reject:
		if reason == "" {
			return Refuse(CodeReasonRequired)
		}
	}
	return nil
}

// CheckBinding is precedence step 6: the environment must belong to the
// change request's project (one answer for every miss), and the from-schema
// hash the DBA saw must equal the one recorded in the proof.
func CheckBinding(envFound bool, expectedFromSchema, recordedFromSchema string) error {
	if !envFound {
		return Refuse(CodeEnvironmentNotInProject)
	}
	if expectedFromSchema != recordedFromSchema {
		return Refuse(CodeFromSchemaMismatch)
	}
	return nil
}

// CheckFresh is the first half of step 7: the proof must have been built on
// the project's current inputs revision and its manifest must recompute to
// the same sha (R04).
func CheckFresh(proofInputsRev, projectInputsRev int64, recomputedManifestSHA, proofManifestSHA string) error {
	if proofInputsRev != projectInputsRev || recomputedManifestSHA != proofManifestSHA {
		return Refuse(CodeProofStale)
	}
	return nil
}

// Seen is what the caller saw when it decided.
type Seen struct {
	ProofDigest string
	ManifestSHA string
	Version     int64
}

// CheckSeen is the second half of step 7: what the DBA saw must still be current.
func CheckSeen(seen, current Seen) error {
	if seen != current {
		return Refuse(CodeProofChanged)
	}
	return nil
}

// IdempotencyRecord is a stored request under an Idempotency-Key.
type IdempotencyRecord struct {
	BodySHA  string
	Response []byte
}

// Idempotency decides what to do with a request carrying a key: replay the
// stored response for the same body, refuse another body.
func Idempotency(stored *IdempotencyRecord, bodySHA string) (replay bool, err error) {
	switch {
	case stored == nil:
		return false, nil
	case stored.BodySHA == bodySHA:
		return true, nil
	default:
		return false, Refuse(CodeIdempotencyKeyReused)
	}
}

// ConnectionEditRevokesApprovals reports whether an environment edit revokes the
// live approvals bound to it: only a new DSN does (it changes which database
// the approval would apply to). A new display name or system identifier alone
// does not; approvals keep the system identifier they recorded.
func ConnectionEditRevokesApprovals(envChanged, dsnChanged, systemIdentifierChanged bool) bool {
	_, _ = envChanged, systemIdentifierChanged
	return dsnChanged
}

// ApprovalRevocable reports whether a change in status s holds a live approval
// that has not been executed yet (approved or approved with exception; never deployed).
func ApprovalRevocable(s Status) bool {
	return s == Approved || s == ApprovedWithException
}

// CheckDraftActor enforces R08/R09 after visibility and before state/version checks.
func CheckDraftActor(visible, agent, author, dba, deleting bool) error {
	if !visible {
		return Refuse(CodeNotFound)
	}
	if agent && deleting {
		return Refuse(CodeScopeDenied)
	}
	return AuthorOrDBA(author, dba && !agent)
}

// CheckConnectionActor applies visibility, agent scope, then DBA membership.
func CheckConnectionActor(visible, agent, dba bool) error {
	if !visible {
		return Refuse(CodeNotFound)
	}
	if agent {
		return Refuse(CodeScopeDenied)
	}
	if !dba {
		return Refuse(CodeRoleRequiredDBA)
	}
	return nil
}
