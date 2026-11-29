package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/pgairlock/pgairlock/internal/envelope"
	"github.com/pgairlock/pgairlock/internal/mcp"
	"github.com/pgairlock/pgairlock/pkg/engine/attack"
	"github.com/pgairlock/pgairlock/pkg/engine/clone"
	"github.com/pgairlock/pgairlock/pkg/engine/lint"
	"github.com/pgairlock/pgairlock/pkg/engine/parse"
	"github.com/pgairlock/pgairlock/pkg/engine/plan"
	"github.com/pgairlock/pgairlock/pkg/engine/rehearse"
	"github.com/pgairlock/pgairlock/pkg/proof"
	"github.com/pgairlock/pgairlock/pkg/proof/render"
)

// localBackend serves the MCP tools without a server: change requests live in
// <dir>/changes/CR-n/ (change.json, migration files, proof.json) and rehearsals
// run on the local lab. It has no approve or apply operation.
type localBackend struct {
	dir string
	lab labOptions
	mu  sync.Mutex
}

type localChange struct {
	ID      string             `json:"id"`
	Title   string             `json:"title"`
	Status  string             `json:"status"`
	Project string             `json:"project"`
	Owner   string             `json:"owner"`
	Files   []mcp.ProposedFile `json:"files"`
	Created string             `json:"created"`
}

var (
	safeFileName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*\.sql$`)
	crDir        = regexp.MustCompile(`^CR-([1-9][0-9]*)$`)
)

// attackInvariant documents which invariant each catalog attack checks.
var attackInvariant = map[string]string{
	"ATK-001":  "old_app_queries_ok",
	"ATK-004":  "rollback_restores_schema",
	"ATK-005a": "read_stall_budget",
	"ATK-005b": "write_stall_budget",
}

func notFound(id string) error {
	return &mcp.Error{Code: envelope.CodeNotFound, Message: "change request " + id + " not found in this project",
		Recovery: []string{"list_changes shows the change requests of this project."}}
}

func (b *localBackend) changesDir() string { return filepath.Join(b.dir, "changes") }

func (b *localBackend) load(id string) (localChange, error) {
	if !crDir.MatchString(id) {
		return localChange{}, notFound(id)
	}
	raw, err := os.ReadFile(filepath.Join(b.changesDir(), id, "change.json"))
	if errors.Is(err, os.ErrNotExist) {
		return localChange{}, notFound(id)
	}
	if err != nil {
		return localChange{}, err
	}
	var c localChange
	return c, json.Unmarshal(raw, &c)
}

// loadIn loads change id as seen from project: a change of another project
// is not found, the same as a missing id.
func (b *localBackend) loadIn(project, id string) (localChange, error) {
	c, err := b.load(id)
	if err == nil && c.Project != project {
		return localChange{}, notFound(id)
	}
	return c, err
}

func (b *localBackend) save(c localChange) error {
	return writeJSONFile(filepath.Join(b.changesDir(), c.ID, "change.json"), c)
}

func (b *localBackend) LintMigration(_ context.Context, _ mcp.Principal, in mcp.LintInput) (mcp.LintResult, error) {
	p := plan.Build(parse.ParseFile(filepath.Base(in.Filename), in.SQL))
	res := mcp.LintResult{Findings: []mcp.LintFinding{}}
	// The MCP lint_migration contract has no status field: only active findings.
	for _, f := range lint.Active(lintPlan(p)) {
		res.Findings = append(res.Findings, mcp.LintFinding{RuleID: f.Rule, Severity: string(f.Severity), Line: f.Line,
			Message: f.Message, HelpURI: render.DocsBaseURL + "/rules/" + f.Rule})
	}
	return res, nil
}

func (b *localBackend) ProposeChange(_ context.Context, p mcp.Principal, in mcp.ProposeInput) (mcp.ChangeSummary, error) {
	forward := 0
	for _, f := range in.Files {
		if !safeFileName.MatchString(f.Name) {
			return mcp.ChangeSummary{}, &mcp.Error{Code: envelope.CodeInvalidInput, Message: fmt.Sprintf("file name %q must be a plain *.sql name", f.Name)}
		}
		if f.Role == "forward" {
			forward++
		}
	}
	if forward != 1 {
		return mcp.ChangeSummary{}, &mcp.Error{Code: envelope.CodeInvalidInput, Message: "local mode rehearses exactly one forward file per change request"}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := os.MkdirAll(b.changesDir(), 0o755); err != nil {
		return mcp.ChangeSummary{}, err
	}
	next := 1
	entries, _ := os.ReadDir(b.changesDir())
	for _, e := range entries {
		if m := crDir.FindStringSubmatch(e.Name()); m != nil {
			if n, _ := strconv.Atoi(m[1]); n >= next {
				next = n + 1
			}
		}
	}
	c := localChange{ID: fmt.Sprintf("CR-%d", next), Title: in.Title, Status: "draft", Project: p.Project, Owner: p.TokenOwner,
		Files: in.Files, Created: time.Now().UTC().Format(time.RFC3339)}
	dir := filepath.Join(b.changesDir(), c.ID)
	if err := os.Mkdir(dir, 0o755); err != nil {
		return mcp.ChangeSummary{}, err
	}
	for _, f := range in.Files {
		if err := os.WriteFile(filepath.Join(dir, f.Name), []byte(f.SQL), 0o644); err != nil {
			return mcp.ChangeSummary{}, err
		}
	}
	for i := range c.Files {
		c.Files[i].SQL = "" // stored as files next to change.json
	}
	if err := b.save(c); err != nil {
		return mcp.ChangeSummary{}, err
	}
	return mcp.ChangeSummary{ID: c.ID, Title: c.Title, Status: c.Status}, nil
}

func (b *localBackend) RehearseChange(ctx context.Context, p mcp.Principal, id string) (mcp.RehearsalResult, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	c, err := b.loadIn(p.Project, id)
	if err != nil {
		return mcp.RehearsalResult{}, err
	}
	dir := filepath.Join(b.changesDir(), id)
	var fwd rehearse.File
	var undo *rehearse.File
	for _, f := range c.Files {
		rf, err := readRehearseFile(filepath.Join(dir, f.Name))
		if err != nil {
			return mcp.RehearsalResult{}, err
		}
		if f.Role == "forward" {
			fwd = rf
		} else {
			undo = &rf
		}
	}
	lab := b.lab
	lab.changeID = id
	res, err := runRehearsal(ctx, &lab, fwd, undo)
	if err != nil {
		var le *labError
		if errors.As(err, &le) {
			return mcp.RehearsalResult{}, &mcp.Error{Code: le.code, Message: le.err.Error(),
				Recovery: []string{"The local lab Postgres must run on 127.0.0.1 with a prepared template; ask the operator."}}
		}
		return mcp.RehearsalResult{}, err
	}
	if err := writeJSONFile(filepath.Join(dir, "proof.json"), res.Proof); err != nil {
		return mcp.RehearsalResult{}, err
	}
	c.Status = "rehearsed_" + string(res.Proof.Verdict)
	if err := b.save(c); err != nil {
		return mcp.RehearsalResult{}, err
	}
	return mcp.RehearsalResult{ChangeID: id, Status: c.Status, Verdict: string(res.Proof.Verdict), ProofDigest: res.Proof.ProofDigest}, nil
}

func (b *localBackend) GetProof(_ context.Context, pr mcp.Principal, id string) (proof.Proof, error) {
	if _, err := b.loadIn(pr.Project, id); err != nil {
		return proof.Proof{}, err
	}
	p, err := readProof(filepath.Join(b.changesDir(), id, "proof.json"))
	if errors.Is(err, os.ErrNotExist) {
		return proof.Proof{}, &mcp.Error{Code: envelope.CodeNotFound, Message: id + " has no proof yet", Recovery: []string{"rehearse_change first."}}
	}
	return p, err
}

func (b *localBackend) ListChanges(_ context.Context, p mcp.Principal, status string) ([]mcp.ChangeSummary, error) {
	entries, err := os.ReadDir(b.changesDir())
	if errors.Is(err, os.ErrNotExist) {
		return []mcp.ChangeSummary{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := []mcp.ChangeSummary{}
	for _, e := range entries {
		c, err := b.loadIn(p.Project, e.Name())
		if err != nil || (status != "" && c.Status != status) {
			continue
		}
		s := mcp.ChangeSummary{ID: c.ID, Title: c.Title, Status: c.Status}
		if p, err := readProof(filepath.Join(b.changesDir(), c.ID, "proof.json")); err == nil {
			s.Verdict, s.ProofDigest, s.ManifestSHA = string(p.Verdict), p.ProofDigest, p.ManifestSHA
		}
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (b *localBackend) ListRules(context.Context, mcp.Principal) ([]mcp.RuleInfo, error) {
	var out []mcp.RuleInfo
	for _, r := range sarifRules() {
		out = append(out, mcp.RuleInfo{ID: r.ID, Title: r.Short, Severity: string(lint.Error), HelpURI: render.DocsBaseURL + "/rules/" + r.ID})
	}
	return out, nil
}

func (b *localBackend) ListAttacks(context.Context, mcp.Principal) ([]mcp.AttackInfo, error) {
	var out []mcp.AttackInfo
	for _, a := range attack.All() {
		title := a.ID()
		if doc := strings.TrimSpace(a.Fixtures().Doc); doc != "" {
			title = strings.TrimSpace(strings.TrimLeft(strings.SplitN(doc, "\n", 2)[0], "# "))
		}
		out = append(out, mcp.AttackInfo{ID: a.ID(), Title: title, Invariant: attackInvariant[a.ID()], HelpURI: render.DocsBaseURL + "/attacks/" + a.ID()})
	}
	return out, nil
}

// DescribeSchema reads table and column definitions (never rows) from a short-lived clone of the template.
func (b *localBackend) DescribeSchema(ctx context.Context, p mcp.Principal) (mcp.SchemaDescription, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	lab := b.lab
	admin, err := connectLab(ctx, &lab)
	if err != nil {
		return mcp.SchemaDescription{}, &mcp.Error{Code: envelope.CodeEnvironment, Message: err.Error()}
	}
	defer admin.Close(context.Background())
	name := fmt.Sprintf("%sdescribe_%d", clone.Prefix, time.Now().UnixNano()%1_000_000_000)
	if _, err := clone.CreateFromTemplate(ctx, admin, lab.template, name); err != nil {
		return mcp.SchemaDescription{}, &mcp.Error{Code: envelope.CodeEnvironment, Message: "cannot clone the lab template: " + err.Error()}
	}
	defer func() { _ = clone.Drop(context.Background(), admin, name) }()
	cfg := admin.Config().Copy()
	cfg.Database = name
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return mcp.SchemaDescription{}, err
	}
	defer conn.Close(context.Background())
	rows, err := conn.Query(ctx, `SELECT table_schema || '.' || table_name, column_name, data_type, is_nullable
		FROM information_schema.columns WHERE table_schema NOT IN ('pg_catalog','information_schema')
		ORDER BY table_schema, table_name, ordinal_position`)
	if err != nil {
		return mcp.SchemaDescription{}, err
	}
	defer rows.Close()
	cols := map[string][]string{}
	var tables []string
	for rows.Next() {
		var t, c, typ, null string
		if err := rows.Scan(&t, &c, &typ, &null); err != nil {
			return mcp.SchemaDescription{}, err
		}
		if _, seen := cols[t]; !seen {
			tables = append(tables, t)
		}
		def := c + " " + typ
		if null == "NO" {
			def += " NOT NULL"
		}
		cols[t] = append(cols[t], def)
	}
	if err := rows.Err(); err != nil {
		return mcp.SchemaDescription{}, err
	}
	var ddl strings.Builder
	for _, t := range tables {
		fmt.Fprintf(&ddl, "CREATE TABLE %s (\n  %s\n);\n", t, strings.Join(cols[t], ",\n  "))
	}
	return mcp.SchemaDescription{Project: p.Project, Tables: orEmpty(tables), DDL: ddl.String()}, nil
}
