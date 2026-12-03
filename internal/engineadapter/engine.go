// Package engineadapter implements app.Engine with the real engine:
// pkg/engine/lint for Lint, pkg/engine/rehearse for Manifest and Rehearse,
// against a configured lab template.
package engineadapter

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/jackc/pgx/v5"
	"github.com/pgairlock/pgairlock/internal/app"
	"github.com/pgairlock/pgairlock/internal/migsource"
	"github.com/pgairlock/pgairlock/internal/store"
	"github.com/pgairlock/pgairlock/lab/golden"
	"github.com/pgairlock/pgairlock/pkg/engine/attack"
	"github.com/pgairlock/pgairlock/pkg/engine/lint"
	_ "github.com/pgairlock/pgairlock/pkg/engine/lint/rules" // register lint rules
	"github.com/pgairlock/pgairlock/pkg/engine/parse"
	"github.com/pgairlock/pgairlock/pkg/engine/plan"
	"github.com/pgairlock/pgairlock/pkg/engine/rehearse"
	"github.com/pgairlock/pgairlock/pkg/engine/workload"
	"github.com/pgairlock/pgairlock/pkg/proof"
)

// Environment variables read by serve.
const (
	EnvLabDSN      = "PGAIRLOCK_LAB_DSN"      // maintenance database of the lab server
	EnvLabTemplate = "PGAIRLOCK_LAB_TEMPLATE" // lab template name (default pgairlock_golden)
	EnvLabQueries  = "PGAIRLOCK_LAB_QUERIES"  // previous-version query catalog dir (default lab/queries/v1)
	EnvWorkload    = "PGAIRLOCK_WORKLOAD"     // declared workload file, recorded and replayed (default none: probes only)
	// The lab roles' passwords come from the lab config file ($PGAIRLOCK_LAB_CONFIG or ~/.config/pgairlock/lab.json).
)

// Config configures the engine.
type Config struct {
	DSN         string
	Template    string
	FixtureSeed int64
	HoldMS      int
	OldQueries  []attack.Query
	// Roles are the least-privilege lab roles (from the local lab config file).
	Roles *rehearse.Roles
	// Connect opens the admin connection; default golden.ConnectLab (lab host, port and database only).
	Connect func(ctx context.Context, dsn string) (*pgx.Conn, error)
	// Adversary, when set, lets a model add attack runs (PGAIRLOCK_ADVERSARY; off by default).
	Adversary *rehearse.AdversaryOptions
	// Workload, when set, is the declared workload every manifest and proof records (PGAIRLOCK_WORKLOAD).
	Workload *workload.Config
}

// Engine is the real rehearsal engine behind the app port. Rehearsals are
// serialized in-process (the lab clones one database at a time).
type Engine struct {
	cfg Config
	mu  sync.Mutex
}

// New returns an engine. Lint works without a DSN; Manifest and Rehearse need one.
func New(cfg Config) *Engine {
	if cfg.Template == "" {
		cfg.Template = "pgairlock_golden"
	}
	if cfg.FixtureSeed == 0 {
		cfg.FixtureSeed = 42
	}
	if cfg.Connect == nil {
		cfg.Connect = func(ctx context.Context, dsn string) (*pgx.Conn, error) { return golden.ConnectLab(ctx, dsn, 0) }
	}
	return &Engine{cfg: cfg}
}

// FromEnv returns the engine configured by PGAIRLOCK_LAB_*, or nil when no lab DSN is set.
func FromEnv(getenv func(string) string) (*Engine, error) {
	dsn := getenv(EnvLabDSN)
	if dsn == "" {
		return nil, nil
	}
	dir := getenv(EnvLabQueries)
	if dir == "" {
		dir = "lab/queries/v1"
	}
	q, err := LoadQueries(dir)
	if err != nil {
		return nil, err
	}
	path := getenv(golden.EnvLabConfig)
	if path == "" {
		path = golden.DefaultLabConfigPath()
	}
	lc, err := golden.LoadLabConfig(path)
	if err != nil {
		return nil, fmt.Errorf("engine: %s is set but the lab roles are not configured: %w", EnvLabDSN, err)
	}
	adv, err := adversaryFromEnv(getenv)
	if err != nil {
		return nil, err
	}
	wl, err := workloadFromEnv(getenv)
	if err != nil {
		return nil, err
	}
	return New(Config{DSN: dsn, Template: getenv(EnvLabTemplate), OldQueries: q, Roles: RolesFrom(lc), Adversary: adv, Workload: wl}), nil
}

// workloadFromEnv loads the declared workload named by PGAIRLOCK_WORKLOAD (nil when unset).
func workloadFromEnv(getenv func(string) string) (*workload.Config, error) {
	path := getenv(EnvWorkload)
	if path == "" {
		return nil, nil
	}
	c, err := workload.Load(path)
	if err != nil {
		return nil, fmt.Errorf("engine: %s: %w", EnvWorkload, err)
	}
	return &c, nil
}

// RolesFrom converts the lab config to rehearsal roles.
func RolesFrom(lc golden.LabConfig) *rehearse.Roles {
	return &rehearse.Roles{Rehearse: rehearse.Credential(lc.Rehearse), Probe: rehearse.Credential(lc.Probe)}
}

// LoadQueries reads <dir>/*.sql; a query id is the file name before the first '_'. A missing dir is an empty catalog.
func LoadQueries(dir string) ([]attack.Query, error) {
	paths, err := filepath.Glob(filepath.Join(dir, "*.sql"))
	if err != nil {
		return nil, err
	}
	sort.Strings(paths)
	var out []attack.Query
	for _, p := range paths {
		b, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		id, _, _ := strings.Cut(filepath.Base(p), "_")
		out = append(out, attack.Query{ID: id, SQL: strings.TrimRight(strings.TrimSpace(string(b)), ";")})
	}
	return out, nil
}

// files returns the forward file and the optional undo file of a change.
func files(c app.Change) (rehearse.File, *rehearse.File, error) {
	var fwd []rehearse.File
	var undo []rehearse.File
	for _, f := range c.Files {
		rf := rehearse.File{Name: f.Name, SQL: string(f.Body)}
		switch f.Kind {
		case "V":
			fwd = append(fwd, rf)
		case "U":
			undo = append(undo, rf)
		default:
			return rehearse.File{}, nil, fmt.Errorf("engine: file %s has unknown kind %q", f.Name, f.Kind)
		}
	}
	if len(fwd) != 1 || len(undo) > 1 {
		return rehearse.File{}, nil, fmt.Errorf("engine: a change needs exactly one V file and at most one U file (got %d V, %d U)", len(fwd), len(undo))
	}
	if len(undo) == 1 {
		return fwd[0], &undo[0], nil
	}
	return fwd[0], nil, nil
}

// EngineVersion reports the rehearsal engine's version (app.VersionedEngine),
// so serve stales the changes an engine upgrade invalidated (P-AC26).
func (e *Engine) EngineVersion() string { return rehearse.EngineVersion }

// Lint runs every registered rule on each file of the change.
func (e *Engine) Lint(_ context.Context, c app.Change) ([]app.Finding, error) {
	if c.Source != nil {
		return lintSource(*c.Source)
	}
	var out []app.Finding
	for _, f := range c.Files {
		p := plan.Build(parse.ParseFile(f.Name, string(f.Body)))
		// Ignored findings were accepted in the migration itself; they do not count.
		for _, fd := range lint.Active(lint.Run(p, lint.Rules())) {
			msg := fd.Message
			if len(c.Files) > 1 {
				msg = f.Name + ": " + msg
			}
			out = append(out, app.Finding{Rule: fd.Rule, Statement: fd.Statement, Message: msg})
		}
	}
	return out, nil
}

// lintSource lints a migration source's script as the CLI does: statements
// the tool itself sends are excluded, and each message names the file and
// line under the migrations directory.
func lintSource(src store.Source) ([]app.Finding, error) {
	res, err := migsource.LoadFiles(src.Spec, src.Files)
	if err != nil {
		return nil, err
	}
	res.Script.Tool = res.Source.Tool
	p := plan.BuildScript(res.Script, plan.Options{})
	stmts := res.Script.Statements()
	var out []app.Finding
	for _, fd := range lint.Active(lint.Run(p, lint.Rules())) {
		msg := fd.Message
		if fd.Statement > 0 && fd.Statement <= len(p.Statements) {
			if p.Statements[fd.Statement-1].Tool {
				continue
			}
			o := stmts[fd.Statement-1].Origin
			msg = fmt.Sprintf("%s:%d: %s", o.Path, o.Line, msg)
		} else if fd.File != "" { // a finding about an ignore directive
			msg = fmt.Sprintf("%s:%d: %s", fd.File, fd.Line, msg)
		}
		out = append(out, app.Finding{Rule: fd.Rule, Statement: fd.Statement, Message: msg})
	}
	return out, nil
}

// ErrNoLab is returned when no lab DSN is configured.
var ErrNoLab = errors.New("engine: no lab database configured (set " + EnvLabDSN + ")")

func (e *Engine) options(ctx context.Context, c app.Change) (rehearse.Options, func(), error) {
	if e.cfg.DSN == "" {
		return rehearse.Options{}, nil, ErrNoLab
	}
	var what rehearse.Options
	if c.Source != nil {
		res, err := migsource.LoadFiles(c.Source.Spec, c.Source.Files)
		if err != nil {
			return rehearse.Options{}, nil, fmt.Errorf("engine: migration source: %w", err)
		}
		what.Source = &res
	} else {
		fwd, undo, err := files(c)
		if err != nil {
			return rehearse.Options{}, nil, err
		}
		what.Forward, what.Undo = fwd, undo
	}
	admin, err := e.cfg.Connect(ctx, e.cfg.DSN)
	if err != nil {
		return rehearse.Options{}, nil, fmt.Errorf("engine: lab: %w", err)
	}
	o := rehearse.Options{Admin: admin, Roles: e.cfg.Roles, Template: e.cfg.Template, ChangeID: fmt.Sprintf("CR-%d", c.ID), Forward: what.Forward, Undo: what.Undo, Source: what.Source,
		Transformations: c.ExpectedTransformations, FixtureSeed: e.cfg.FixtureSeed, HoldMS: e.cfg.HoldMS, OldQueries: e.cfg.OldQueries, Workload: e.cfg.Workload}
	o.Adversary = e.adversaryFor(c)
	return o, func() { _ = admin.Close(context.Background()) }, nil
}

// SweepClones runs the startup sweep on the lab (rehearse.Sweep): it drops
// the clones the lease table records for a crashed or expired holder. It does
// nothing without a lab DSN.
func (e *Engine) SweepClones(ctx context.Context) error {
	if e.cfg.DSN == "" {
		return nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	admin, err := e.cfg.Connect(ctx, e.cfg.DSN)
	if err != nil {
		return fmt.Errorf("engine: lab: %w", err)
	}
	defer admin.Close(context.Background())
	return rehearse.Sweep(ctx, admin, nil)
}

// Manifest computes the inputs of a rehearsal of c (golden schema from a short-lived clone).
func (e *Engine) Manifest(ctx context.Context, c app.Change) (proof.Manifest, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	o, done, err := e.options(ctx, c)
	if err != nil {
		return proof.Manifest{}, err
	}
	defer done()
	return rehearse.Manifest(ctx, o)
}

// Rehearse runs c under m; the proof's manifest_sha is m's sha, and the
// rehearsal refuses a manifest whose files or golden schema differ.
func (e *Engine) Rehearse(ctx context.Context, c app.Change, m proof.Manifest) (proof.Proof, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	o, done, err := e.options(ctx, c)
	if err != nil {
		return proof.Proof{}, err
	}
	defer done()
	o.Manifest = &m
	res, err := rehearse.Run(ctx, o)
	return res.Proof, err
}

// OverlayManifest refreshes binary-owned inputs without connecting to the lab:
// engine version, rule and attack registries, and the adversary entry. The
// selected attacks (and their params) stay as the rehearsal recorded them.
func (e *Engine) OverlayManifest(m *proof.Manifest) {
	inputs := rehearse.RegistryInputs()
	m.EngineVersion, m.Rules, m.AttackRegistry = inputs.EngineVersion, inputs.Rules, inputs.AttackRegistry
	m.Attacks = slices.DeleteFunc(slices.Clone(m.Attacks), func(r proof.ComponentRef) bool { return r.ID == "adversary" })
	if e.cfg.Adversary != nil {
		m.Attacks = append(m.Attacks, proof.ComponentRef{ID: "adversary", Version: e.cfg.Adversary.Label})
	}
}
