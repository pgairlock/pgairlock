package proof

import (
	"bytes"
	"encoding/json"
)

// Schema identifiers and the fixed honesty label (contract §3.1).
const (
	SchemaProofV1         = "pgairlock.proof/v1"
	SchemaManifestV1      = "pgairlock.manifest/v1"
	SchemaChangeRequestV1 = "pgairlock.change-request/v1"
	Label                 = "evidence from this workload on this clone"
)

// Verdict is the proof color. It is computed by ComputeVerdict, never by a model.
type Verdict string

const (
	VerdictRed   Verdict = "red"
	VerdictAmber Verdict = "amber"
	VerdictGreen Verdict = "green"
)

type TrialKind string

const (
	TrialPerformance TrialKind = "performance"
	TrialCorrectness TrialKind = "correctness"
)

type Probe string

const (
	ProbeRead  Probe = "read"
	ProbeWrite Probe = "write"
)

type InvariantStatus string

const (
	StatusHeld       InvariantStatus = "held"
	StatusBroken     InvariantStatus = "broken"
	StatusUnobserved InvariantStatus = "unobserved"
)

type AttackStatus string

const (
	AttackHeld         AttackStatus = "held"
	AttackBroke        AttackStatus = "broke"
	AttackInconclusive AttackStatus = "inconclusive"
)

type AttackOrigin string

const (
	OriginCatalog   AttackOrigin = "catalog"
	OriginAdversary AttackOrigin = "adversary"
)

// FileRole orders migration files: the forward (V) file runs first, the undo (U) file after.
type FileRole string

const (
	RoleForward FileRole = "forward"
	RoleUndo    FileRole = "undo"
)

// Proof mirrors schema/proof.v1.json.
type Proof struct {
	Schema       string        `json:"schema"`
	ProofDigest  string        `json:"proof_digest"`
	ManifestSHA  string        `json:"manifest_sha"`
	Label        string        `json:"label"`
	Evaluation   string        `json:"evaluation,omitempty"` // EvalTotalLatencyV1 when empty
	Change       Change        `json:"change"`
	Trials       []Trial       `json:"trials"`
	Observations []Observation `json:"observations"`
	Invariants   []Invariant   `json:"invariants"`
	Attacks      []Attack      `json:"attacks"`
	Verdict      Verdict       `json:"verdict"`
	Warnings     []Warning     `json:"warnings"`
	NotChecked   []NotChecked  `json:"not_checked"`
	AINotes      []AINote      `json:"ai_notes"`
	Runs         []Run         `json:"runs"`
}

// ChangeClass describes structural compatibility, never a verdict or rollback guarantee.
type ChangeClass string

const (
	ClassExpand   ChangeClass = "expand"
	ClassContract ChangeClass = "contract"
	ClassOneWay   ChangeClass = "one_way"
)

// Change is change in proof.v1.json, or in proof.v2.json when Source is set:
// v2 replaces files with the script (script_sha, source, segments).
type Change struct {
	Class      ChangeClass     `json:"class"`
	ID         string          `json:"id"`
	Files      []ChangeFile    `json:"files"`
	ScriptSHA  string          `json:"script_sha,omitempty"`
	Source     *Source         `json:"source,omitempty"`
	Segments   []ScriptSegment `json:"segments,omitempty"`
	Statements []Statement     `json:"statements"`
}

type ChangeFile struct {
	Name          string `json:"name"`
	Transactional bool   `json:"transactional"`
	SHA           string `json:"sha"`
}

type Statement struct {
	OneWay    bool     `json:"one_way"`
	File      string   `json:"file"` // names the change file (files[].name) the statement runs in
	N         int      `json:"n"`
	SQL       string   `json:"sql"`
	Lock      string   `json:"lock"`
	Operation string   `json:"operation"`
	Subjects  []string `json:"subjects"`
	Requires  []string `json:"requires"`
}

// Trial is one rehearsal run. Pointer fields are kind-specific and omitted when nil.
type Trial struct {
	Kind               TrialKind `json:"kind"`
	Clone              string    `json:"clone"`
	MigrationCompleted bool      `json:"migration_completed"`
	MigrationError     string    `json:"migration_error,omitempty"`
	WorkloadSHA        string    `json:"workload_sha,omitempty"`
	Workload           *Workload `json:"workload,omitempty"` // declared parameters (performance trial)
	OfferedQPS         *Number   `json:"offered_qps,omitempty"`
	CompletedQPS       *Number   `json:"completed_qps,omitempty"`
	FixtureSeed        *int64    `json:"fixture_seed,omitempty"`
	ObservationIDs     []string  `json:"observation_ids"`
}

// Observation mirrors schema/observation.v1.json. Timestamps are kept as the
// RFC 3339 strings that were recorded so the digest covers them byte for byte.
type Observation struct {
	ID          string  `json:"id"`
	Type        string  `json:"type"`
	Probe       Probe   `json:"probe,omitempty"`
	Subject     string  `json:"subject"`
	Value       *Number `json:"value"`
	LowerBound  bool    `json:"lower_bound"`
	ScheduledAt string  `json:"scheduled_at"`
	StartedAt   string  `json:"started_at"`
	SHA         string  `json:"sha"`
	Error       string  `json:"error,omitempty"`
	// probe_lock_wait_ms only (see lockwait.go): bounds on the longest single
	// heavyweight-lock wait of a probe sample, maximised over the series.
	LowerBoundMS   *Number `json:"lower_bound_ms,omitempty"`
	UpperBoundMS   *Number `json:"upper_bound_ms,omitempty"`
	CumulativeMS   *Number `json:"cumulative_ms,omitempty"`
	PollMS         *PollMS `json:"poll_ms,omitempty"`
	Coverage       string  `json:"coverage,omitempty"`
	CoverageReason string  `json:"coverage_reason,omitempty"`
	WaitEvent      string  `json:"wait_event,omitempty"`
	Blockers       []int64 `json:"blockers,omitempty"`
}

// PollMS is the lock sampler's achieved poll interval.
type PollMS struct {
	Median Number `json:"median"`
	Max    Number `json:"max"`
}

type Invariant struct {
	ID       string          `json:"id"`
	Required bool            `json:"required"`
	BudgetMS *int64          `json:"budget_ms,omitempty"`
	Status   InvariantStatus `json:"status"`
	Evidence []string        `json:"evidence"`
}

// AttackParams mirrors schema/attack-params.v1.json: flat snake_case keys,
// scalar or array-of-scalar values. Numbers decoded from JSON are kept as
// json.Number, so integers above 2^53 survive and hash exactly as written.
type AttackParams map[string]any

// UnmarshalJSON decodes with UseNumber to keep numbers lossless.
func (a *AttackParams) UnmarshalJSON(b []byte) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil {
		return err
	}
	*a = m
	return nil
}

type Attack struct {
	ID        string       `json:"id"`
	Origin    AttackOrigin `json:"origin"`
	Params    AttackParams `json:"params"`
	Status    AttackStatus `json:"status"`
	Invariant string       `json:"invariant"`
	Evidence  []string     `json:"evidence"`
	Report    string       `json:"report"`
}

type Warning struct {
	What     string   `json:"what"`
	Evidence []string `json:"evidence"`
}

type NotChecked struct {
	What string `json:"what"`
	Why  string `json:"why"`
}

type AINote struct {
	Text  string   `json:"text"`
	Cites []string `json:"cites"`
}

type Run struct {
	Kind      string  `json:"kind"`
	Provider  string  `json:"provider"`
	Model     string  `json:"model"`
	ConfigSHA string  `json:"config_sha"`
	CostUSD   *Number `json:"cost_usd,omitempty"`
}

// ChangeRequest mirrors schema/change-request.v1.json.
type ChangeRequest struct {
	Schema  string              `json:"schema"`
	ID      string              `json:"id"`
	Project string              `json:"project"`
	Title   string              `json:"title,omitempty"`
	Intent  string              `json:"intent,omitempty"` // metadata only, not a manifest input
	Author  Author              `json:"author"`
	Status  string              `json:"status"`
	Files   []ChangeRequestFile `json:"files"`
	// ExpectedTransformations are declared data transformations (part of the manifest).
	ExpectedTransformations []Transformation `json:"expected_transformations,omitempty"`
	ManifestSHA             string           `json:"manifest_sha,omitempty"`
	ProofDigest             string           `json:"proof_digest,omitempty"`
}

type Author struct {
	Kind string `json:"kind"` // user | token
	ID   string `json:"id"`
}

type ChangeRequestFile struct {
	Name          string   `json:"name"`
	Role          FileRole `json:"role"`
	Transactional bool     `json:"transactional"`
	SHA           string   `json:"sha"`
	SQL           string   `json:"sql,omitempty"`
}

func orEmpty[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

// MarshalJSON writes every list as [] rather than null, so a proof built in Go
// and the same proof read back from JSON are byte-identical (and digest-identical).
func (p Proof) MarshalJSON() ([]byte, error) {
	type plain Proof
	q := plain(p)
	q.Change.Files = orEmpty(q.Change.Files)
	q.Change.Statements = cloneMap(q.Change.Statements, func(s Statement) Statement {
		s.Requires = orEmpty(s.Requires)
		s.Subjects = orEmpty(s.Subjects)
		return s
	})
	q.Trials = cloneMap(q.Trials, func(t Trial) Trial { t.ObservationIDs = orEmpty(t.ObservationIDs); return t })
	q.Observations = orEmpty(q.Observations)
	q.Invariants = cloneMap(q.Invariants, func(i Invariant) Invariant { i.Evidence = orEmpty(i.Evidence); return i })
	q.Attacks = cloneMap(q.Attacks, func(a Attack) Attack {
		a.Evidence = orEmpty(a.Evidence)
		if a.Params == nil {
			a.Params = AttackParams{}
		}
		return a
	})
	q.Warnings = cloneMap(q.Warnings, func(w Warning) Warning { w.Evidence = orEmpty(w.Evidence); return w })
	q.NotChecked = orEmpty(q.NotChecked)
	q.AINotes = cloneMap(q.AINotes, func(n AINote) AINote { n.Cites = orEmpty(n.Cites); return n })
	q.Runs = orEmpty(q.Runs)
	if q.Schema == SchemaProofV2 {
		// The outer change shadows the embedded one: v2 has no change.files.
		return json.Marshal(struct {
			plain
			Change changeV2 `json:"change"`
		}{q, q.Change.v2()})
	}
	return json.Marshal(q)
}

// cloneMap returns a new non-nil slice with f applied, leaving the input untouched.
func cloneMap[T any](s []T, f func(T) T) []T {
	out := make([]T, len(s))
	for i, v := range s {
		out[i] = f(v)
	}
	return out
}
