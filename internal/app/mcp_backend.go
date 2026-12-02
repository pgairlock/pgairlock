package app

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/pgairlock/pgairlock/internal/auth"
	"github.com/pgairlock/pgairlock/internal/envelope"
	"github.com/pgairlock/pgairlock/internal/mcp"
	"github.com/pgairlock/pgairlock/internal/migsource"
	"github.com/pgairlock/pgairlock/internal/policy"
	"github.com/pgairlock/pgairlock/internal/store"
	"github.com/pgairlock/pgairlock/pkg/engine/attack"
	_ "github.com/pgairlock/pgairlock/pkg/engine/attack/catalog" // register attacks for list_attacks
	"github.com/pgairlock/pgairlock/pkg/engine/lint"
	_ "github.com/pgairlock/pgairlock/pkg/engine/lint/rules" // register lint rules for list_rules
	"github.com/pgairlock/pgairlock/pkg/proof"
	"github.com/pgairlock/pgairlock/pkg/proof/render"
)

// MCPBackend serves the propose-only MCP tools in server mode. Every call
// re-resolves the session's agent:propose token from the store and runs the
// same use cases (authorization, audit) as REST. It has no approve, apply,
// token, role or budget operation.
type MCPBackend struct{ a *App }

// MCP returns the server-mode MCP backend.
func (a *App) MCP() *MCPBackend { return &MCPBackend{a: a} }

var _ mcp.Backend = (*MCPBackend)(nil)

// MCPPrincipal converts an authenticated agent:propose token principal for an
// MCP session; any other principal is refused.
func MCPPrincipal(p auth.Principal) (mcp.Principal, error) {
	if !p.IsAgent() || p.TokenID == 0 || p.TokenProject == 0 {
		return mcp.Principal{}, policy.Refuse(policy.CodeUnauthenticated)
	}
	return mcp.Principal{TokenID: strconv.FormatInt(p.TokenID, 10), TokenOwner: strconv.FormatInt(p.UserID, 10),
		Project: strconv.FormatInt(p.TokenProject, 10)}, nil
}

// agent loads the session's token again: it must still be a live
// agent:propose token with the session's owner and project.
func (b *MCPBackend) agent(ctx context.Context, mp mcp.Principal) (auth.Principal, error) {
	id, err := strconv.ParseInt(mp.TokenID, 10, 64)
	if err != nil {
		return auth.Principal{}, policy.Refuse(policy.CodeUnauthenticated)
	}
	t, err := b.a.st.GetToken(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return auth.Principal{}, policy.Refuse(policy.CodeUnauthenticated)
	}
	if err != nil {
		return auth.Principal{}, err
	}
	if t.Scope != store.ScopeAgentPropose || t.RevokedAt != nil || !t.ExpiresAt.After(b.a.Now()) ||
		strconv.FormatInt(t.OwnerID, 10) != mp.TokenOwner || strconv.FormatInt(t.ProjectID, 10) != mp.Project {
		return auth.Principal{}, policy.Refuse(policy.CodeUnauthenticated)
	}
	roles, err := b.a.st.Roles(ctx, t.OwnerID)
	return auth.TokenPrincipal(t, roles), err
}

var errNotFound = &mcp.Error{Code: envelope.CodeNotFound, Message: "change request not found in this project",
	Recovery: []string{"list_changes shows the change requests of this project."}}

// mcpErr maps use-case errors to agent-facing errors. Unknown errors pass
// through, and the MCP layer replaces their text with a generic message.
func mcpErr(err error) error {
	var pe *policy.Error
	var ie *InputError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &pe) && pe.Code == policy.CodeNotFound, errors.Is(err, store.ErrNotFound):
		return errNotFound
	case errors.As(err, &pe) && pe.Code == policy.CodeUnauthenticated:
		return &mcp.Error{Code: envelope.CodeUnauthorized, Message: "the agent token is no longer valid",
			Recovery: []string{"Ask the project's owner for a new agent:propose token and reconnect."}}
	case errors.As(err, &pe) && (pe.Code == policy.CodeRunConcurrencyLimit || pe.Code == policy.CodeRunHourlyLimit):
		return &mcp.Error{Code: pe.Code, Message: runLimitMessage[pe.Code], NextAction: runLimitNext[pe.Code]}
	case errors.As(err, &pe):
		return &mcp.Error{Code: pe.Code, Message: strings.ReplaceAll(pe.Code, "_", " "),
			Recovery: []string{"list_changes shows the current status; propose_change starts a new change request."}}
	case errors.As(err, &ie):
		return &mcp.Error{Code: envelope.CodeInvalidInput, Message: ie.Msg, Recovery: []string{"Fix the input and call the tool again."}}
	case errors.Is(err, ErrEngineUnavailable):
		return &mcp.Error{Code: envelope.CodeEnvironment, Message: "the rehearsal engine is not configured on this server",
			Recovery: []string{"Ask the operator to configure the lab (PGAIRLOCK_LAB_DSN) and retry."}}
	}
	return err
}

var runLimitMessage = map[string]string{
	policy.CodeRunConcurrencyLimit: "this agent token already has a rehearsal running",
	policy.CodeRunHourlyLimit:      "this agent token reached its rehearsals per hour",
}

var runLimitNext = map[string]string{
	policy.CodeRunConcurrencyLimit: "Wait for the running rehearsal to finish, then call rehearse_change again.",
	policy.CodeRunHourlyLimit:      "Wait up to an hour, then call rehearse_change again; meanwhile lint_migration still works.",
}

func changeID(s string) (int64, error) {
	n, err := strconv.ParseInt(strings.TrimPrefix(s, "CR-"), 10, 64)
	if err != nil || !strings.HasPrefix(s, "CR-") || n <= 0 {
		return 0, errNotFound
	}
	return n, nil
}

func summary(c store.Change) mcp.ChangeSummary {
	return mcp.ChangeSummary{ID: fmt.Sprintf("CR-%d", c.ID), Title: c.Title, Status: string(c.Status),
		ManifestSHA: c.ManifestSHA, ProofDigest: c.ProofDigest}
}

// LintMigration lints one file without storing it (authorized as a proposal in the token's project).
func (b *MCPBackend) LintMigration(ctx context.Context, mp mcp.Principal, in mcp.LintInput) (mcp.LintResult, error) {
	p, err := b.agent(ctx, mp)
	if err != nil {
		return mcp.LintResult{}, mcpErr(err)
	}
	if err := b.a.authorizeProject(ctx, p, auth.RouteChangePropose, p.TokenProject); err != nil {
		return mcp.LintResult{}, mcpErr(err)
	}
	findings, err := b.a.eng.Lint(ctx, Change{Files: []store.File{{Kind: "V", Name: in.Filename, Body: []byte(in.SQL)}}})
	if err != nil {
		return mcp.LintResult{}, mcpErr(err)
	}
	res := mcp.LintResult{Findings: []mcp.LintFinding{}}
	for _, f := range findings {
		res.Findings = append(res.Findings, mcp.LintFinding{RuleID: f.Rule, Severity: string(lint.Error),
			Message: fmt.Sprintf("statement %d: %s", f.Statement, f.Message), HelpURI: render.DocsBaseURL + "/rules/" + f.Rule})
	}
	return res, nil
}

// ProposeChange creates a draft change request in the token's project.
func (b *MCPBackend) ProposeChange(ctx context.Context, mp mcp.Principal, in mcp.ProposeInput) (mcp.ChangeSummary, error) {
	p, err := b.agent(ctx, mp)
	if err != nil {
		return mcp.ChangeSummary{}, mcpErr(err)
	}
	if src := in.Source; src != nil {
		c, err := b.a.CreateSourceChange(ctx, p, p.TokenProject, in.Title, "", SourceFromMCP(*src), "")
		return summary(c), mcpErr(err)
	}
	kinds := map[string]string{"forward": "V", "undo": "U"}
	var files []store.File
	for _, f := range in.Files {
		k, ok := kinds[f.Role]
		if !ok {
			return mcp.ChangeSummary{}, mcpErr(invalid("file role must be forward or undo"))
		}
		files = append(files, store.File{Kind: k, Name: f.Name, Body: []byte(f.SQL)})
	}
	c, err := b.a.CreateChange(ctx, p, p.TokenProject, in.Title, "", files, "")
	return summary(c), mcpErr(err)
}

// SourceFromMCP is the store form of propose_change's {tool, files}.
func SourceFromMCP(src mcp.ProposedSource) store.Source {
	return SourceFrom(migsource.Spec{Tool: src.Tool, ToolVersion: src.ToolVersion, Pending: src.Pending, PrismaParse: src.PrismaParse, Dir: src.Dir}, src.Files)
}

// RehearseChange lints the change when it is a draft (or stale), then rehearses it.
func (b *MCPBackend) RehearseChange(ctx context.Context, mp mcp.Principal, id string) (mcp.RehearsalResult, error) {
	p, err := b.agent(ctx, mp)
	if err != nil {
		return mcp.RehearsalResult{}, mcpErr(err)
	}
	n, err := changeID(id)
	if err != nil {
		return mcp.RehearsalResult{}, err
	}
	c, err := b.a.GetChange(ctx, p, n)
	if err != nil {
		return mcp.RehearsalResult{}, mcpErr(err)
	}
	if c.Status == policy.Draft || c.Status == policy.Stale {
		if c, _, err = b.a.Lint(ctx, p, n, c.Version); err != nil {
			return mcp.RehearsalResult{}, mcpErr(err)
		}
	}
	if c, err = b.a.Rehearse(ctx, p, n, c.Version); err != nil {
		return mcp.RehearsalResult{}, mcpErr(err)
	}
	return mcp.RehearsalResult{ChangeID: id, Status: string(c.Status),
		Verdict: strings.TrimPrefix(string(c.Status), "rehearsed_"), ProofDigest: c.ProofDigest}, nil
}

// GetProof returns the current proof of a change in the token's project.
func (b *MCPBackend) GetProof(ctx context.Context, mp mcp.Principal, id string) (proof.Proof, error) {
	p, err := b.agent(ctx, mp)
	if err != nil {
		return proof.Proof{}, mcpErr(err)
	}
	n, err := changeID(id)
	if err != nil {
		return proof.Proof{}, err
	}
	pr, _, err := b.a.GetProof(ctx, p, n)
	var ie *InputError
	if errors.As(err, &ie) {
		return pr, &mcp.Error{Code: envelope.CodeNotFound, Message: id + " has no proof yet", Recovery: []string{"rehearse_change first."}}
	}
	return pr, mcpErr(err)
}

// ListChanges lists the token project's change requests, optionally by status.
func (b *MCPBackend) ListChanges(ctx context.Context, mp mcp.Principal, status string) ([]mcp.ChangeSummary, error) {
	p, err := b.agent(ctx, mp)
	if err != nil {
		return nil, mcpErr(err)
	}
	cs, err := b.a.ListChanges(ctx, p, p.TokenProject)
	if err != nil {
		return nil, mcpErr(err)
	}
	out := []mcp.ChangeSummary{}
	for _, c := range cs {
		if status == "" || string(c.Status) == status {
			out = append(out, summary(c))
		}
	}
	return out, nil
}

// readCatalog authorizes a catalog read: a live token that can read its project.
func (b *MCPBackend) readCatalog(ctx context.Context, mp mcp.Principal) error {
	p, err := b.agent(ctx, mp)
	if err == nil {
		err = b.a.authorizeProject(ctx, p, auth.RouteChangeRead, p.TokenProject)
	}
	return mcpErr(err)
}

func docTitle(id, doc string) string {
	if doc = strings.TrimSpace(doc); doc == "" {
		return id
	}
	return strings.TrimSpace(strings.TrimLeft(strings.SplitN(doc, "\n", 2)[0], "# "))
}

func (b *MCPBackend) ListRules(ctx context.Context, mp mcp.Principal) ([]mcp.RuleInfo, error) {
	if err := b.readCatalog(ctx, mp); err != nil {
		return nil, err
	}
	var out []mcp.RuleInfo
	for _, r := range lint.Rules() {
		out = append(out, mcp.RuleInfo{ID: r.ID(), Title: docTitle(r.ID(), r.Fixtures().Doc), Severity: string(lint.Error),
			HelpURI: render.DocsBaseURL + "/rules/" + r.ID()})
	}
	return out, nil
}

func (b *MCPBackend) ListAttacks(ctx context.Context, mp mcp.Principal) ([]mcp.AttackInfo, error) {
	if err := b.readCatalog(ctx, mp); err != nil {
		return nil, err
	}
	var out []mcp.AttackInfo
	for _, a := range attack.All() {
		out = append(out, mcp.AttackInfo{ID: a.ID(), Title: docTitle(a.ID(), a.Fixtures().Doc), HelpURI: render.DocsBaseURL + "/attacks/" + a.ID()})
	}
	return out, nil
}

// SchemaEngine is an engine that can describe the lab template's schema (DDL only, never rows).
type SchemaEngine interface {
	DescribeSchema(ctx context.Context) (tables []string, ddl string, err error)
}

// DescribeSchema describes the lab template's schema when the engine supports it.
func (b *MCPBackend) DescribeSchema(ctx context.Context, mp mcp.Principal) (mcp.SchemaDescription, error) {
	if err := b.readCatalog(ctx, mp); err != nil {
		return mcp.SchemaDescription{}, err
	}
	se, ok := b.a.eng.(SchemaEngine)
	if !ok {
		return mcp.SchemaDescription{}, mcpErr(ErrEngineUnavailable)
	}
	tables, ddl, err := se.DescribeSchema(ctx)
	return mcp.SchemaDescription{Project: mp.Project, Tables: tables, DDL: ddl}, mcpErr(err)
}
