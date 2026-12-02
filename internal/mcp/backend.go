package mcp

import (
	"context"

	"github.com/pgairlock/pgairlock/pkg/proof"
)

// Principal is who an MCP session acts for: the owner of the agent token and
// the single project the token is bound to. Every tool refuses without one.
type Principal struct {
	TokenID    string `json:"token_id"`
	TokenOwner string `json:"token_owner"`
	Project    string `json:"project"`
}

// Valid reports whether the principal names an owner and a project.
func (p *Principal) Valid() bool { return p != nil && p.TokenOwner != "" && p.Project != "" }

// Backend is everything the MCP tools may ask of the application. It is
// implemented by internal/app; it has no approve, apply, token, role or budget
// operations, so the MCP surface cannot reach them.
type Backend interface {
	LintMigration(ctx context.Context, p Principal, in LintInput) (LintResult, error)
	ProposeChange(ctx context.Context, p Principal, in ProposeInput) (ChangeSummary, error)
	RehearseChange(ctx context.Context, p Principal, changeID string) (RehearsalResult, error)
	GetProof(ctx context.Context, p Principal, changeID string) (proof.Proof, error)
	ListChanges(ctx context.Context, p Principal, status string) ([]ChangeSummary, error)
	ListRules(ctx context.Context, p Principal) ([]RuleInfo, error)
	ListAttacks(ctx context.Context, p Principal) ([]AttackInfo, error)
	DescribeSchema(ctx context.Context, p Principal) (SchemaDescription, error)
}

// Error is a refusal or failure the backend wants shown to the agent as is.
// Code is an envelope error code; any other error becomes an environment error
// whose message is not passed through (it may contain internal details).
type Error struct {
	Code     string
	Message  string
	Recovery []string
	// NextAction, when set, is the envelope's next_action.
	NextAction string
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

type LintInput struct {
	Filename string `json:"filename"`
	SQL      string `json:"sql"`
}

type LintFinding struct {
	RuleID          string `json:"rule_id"`
	Severity        string `json:"severity"`
	Line            int    `json:"line"`
	Message         string `json:"message"`
	SafeAlternative string `json:"safe_alternative,omitempty"`
	HelpURI         string `json:"help_uri,omitempty"`
}

type LintResult struct {
	Findings []LintFinding `json:"findings"`
}

type ProposedFile struct {
	Name string `json:"name"`
	Role string `json:"role"` // forward | undo
	SQL  string `json:"sql"`
}

// ProposedSource is a migration tool's layout (migration sources spec):
// files are path → content under a virtual root, read like the CLI's
// --from Tool --dir Dir.
type ProposedSource struct {
	Tool        string            `json:"tool"`
	Files       map[string]string `json:"files"`
	ToolVersion string            `json:"tool_version,omitempty"`
	Pending     string            `json:"pending,omitempty"`
	PrismaParse string            `json:"prisma_parse,omitempty"`
	Dir         string            `json:"dir,omitempty"`
}

// ProposeInput has single files or a source.
type ProposeInput struct {
	Title  string          `json:"title"`
	Files  []ProposedFile  `json:"files,omitempty"`
	Source *ProposedSource `json:"source,omitempty"`
}

type ChangeSummary struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Status      string `json:"status"`
	ManifestSHA string `json:"manifest_sha,omitempty"`
	ProofDigest string `json:"proof_digest,omitempty"`
	Verdict     string `json:"verdict,omitempty"`
}

type RehearsalResult struct {
	ChangeID    string `json:"change_id"`
	Status      string `json:"status"`
	Verdict     string `json:"verdict"`
	ProofDigest string `json:"proof_digest"`
}

type RuleInfo struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Severity string `json:"severity"`
	HelpURI  string `json:"help_uri"`
}

type AttackInfo struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Invariant string `json:"invariant"`
	HelpURI   string `json:"help_uri"`
}

type SchemaDescription struct {
	Project string   `json:"project"`
	Tables  []string `json:"tables"`
	DDL     string   `json:"ddl"`
}
