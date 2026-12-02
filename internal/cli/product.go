package cli

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/spf13/cobra"

	"github.com/pgairlock/pgairlock/internal/engineadapter"
	"github.com/pgairlock/pgairlock/internal/envelope"
	"github.com/pgairlock/pgairlock/lab/golden"
	"github.com/pgairlock/pgairlock/pkg/engine/attack"
	"github.com/pgairlock/pgairlock/pkg/engine/clone"
	"github.com/pgairlock/pgairlock/pkg/engine/lint"
	_ "github.com/pgairlock/pgairlock/pkg/engine/lint/rules" // register lint rules
	"github.com/pgairlock/pgairlock/pkg/engine/parse"
	"github.com/pgairlock/pgairlock/pkg/engine/plan"
	"github.com/pgairlock/pgairlock/pkg/engine/rehearse"
	"github.com/pgairlock/pgairlock/pkg/engine/source"
	"github.com/pgairlock/pgairlock/pkg/engine/workload"
	"github.com/pgairlock/pgairlock/pkg/proof"
	"github.com/pgairlock/pgairlock/pkg/proof/render"
	"github.com/pgairlock/pgairlock/schema"
)

// Environment variables of the local (serverless) product commands.
const (
	EnvLabDSN   = "PGAIRLOCK_LAB_DSN"
	EnvTemplate = "PGAIRLOCK_TEMPLATE"
	EnvQueries  = "PGAIRLOCK_QUERIES"
	EnvMCPToken = "PGAIRLOCK_MCP_TOKEN"

	defaultTemplate = "pgairlock_golden"
)

// exitCode is returned by commands that already wrote their output; Run exits with it silently.
type exitCode int

func (e exitCode) Error() string { return fmt.Sprintf("exit %d", int(e)) }

func productCommands(d *Deps) []*cobra.Command {
	return []*cobra.Command{lintCommand(d), planCommand(d), diffCommand(d), rehearseCommand(d), proveCommand(d), doctorCommand(d), mcpCommand(d)}
}

// productJSONRequested reads the existing local flag even if Cobra stopped
// parsing before reaching it. Do not interpret positional arguments or string
// flag values as output options. No flags are changed or registered here.
func productJSONRequested(c *cobra.Command, args []string) bool {
	if c.Flags().Lookup("json") == nil {
		return false
	}
	asJSON := false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			break
		}
		if !strings.HasPrefix(arg, "--") {
			continue
		}
		name, value, hasValue := strings.Cut(strings.TrimPrefix(arg, "--"), "=")
		flag := c.Flags().Lookup(name)
		if flag == nil {
			continue
		}
		if name == "json" {
			if !hasValue {
				value = flag.NoOptDefVal
			}
			if enabled, err := strconv.ParseBool(value); err == nil {
				asJSON = enabled
			}
		} else if !hasValue && flag.NoOptDefVal == "" {
			i++ // a value-taking flag consumes the next token, even "--json"
		}
	}
	return asJSON
}

func requestID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return "cli-" + hex.EncodeToString(b[:])
}

// emit writes env as JSON (asJSON) or calls text for a successful result, then
// returns exitCode(code) unless code is 0. Errors in text mode go to stderr with
// next_action and recovery.
func emit(d *Deps, asJSON bool, start time.Time, env envelope.Envelope, code int, text func(io.Writer)) error {
	env.Diagnostics = envelope.Diagnostics{RequestID: requestID(), DurationMS: d.Now().Sub(start).Milliseconds()}
	switch {
	case asJSON:
		enc := json.NewEncoder(d.Stdout)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", "  ")
		if err := enc.Encode(env); err != nil {
			return err
		}
	case env.OK:
		if text != nil {
			text(d.Stdout)
		}
	default:
		fmt.Fprintf(d.Stderr, "error: %s: %s\n", env.Error.Code, env.Error.Message)
		if env.NextAction != "" {
			fmt.Fprintln(d.Stderr, "next:", env.NextAction)
		}
		for _, r := range env.Recovery {
			fmt.Fprintln(d.Stderr, "  -", r)
		}
	}
	if !env.OK && code == 0 {
		code = env.ExitCode()
	}
	if code == envelope.ExitOK {
		return nil
	}
	return exitCode(code)
}

func failEnv(code, msg, next string, recovery ...string) envelope.Envelope {
	env := envelope.Fail(code, msg)
	env.NextAction = next
	env.Recovery = recovery
	return env
}

// loadFile parses and plans one migration file. name is the path as given (used for locations).
func loadFile(path string) (plan.Plan, string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return plan.Plan{}, "", err
	}
	return plan.Build(parse.ParseFile(path, string(b))), string(b), nil
}

// lintPlan runs every registered rule.
func lintPlan(p plan.Plan) []lint.Finding {
	out := lint.Run(p, lint.Rules())
	if out == nil {
		out = []lint.Finding{}
	}
	return out
}

// hasErrors reports an active error finding; ignored findings never fail.
func hasErrors(fs []lint.Finding) bool {
	for _, f := range fs {
		if f.Severity == lint.Error && !f.Ignored() {
			return true
		}
	}
	return false
}

// sarifRules describes the registered lint rules for SARIF.
func sarifRules() []render.Rule {
	var out []render.Rule
	for _, r := range lint.Rules() {
		short := r.ID()
		if doc := strings.TrimSpace(r.Fixtures().Doc); doc != "" {
			short = strings.TrimSpace(strings.TrimLeft(strings.SplitN(doc, "\n", 2)[0], "# "))
		}
		out = append(out, render.Rule{ID: r.ID(), Name: r.ID(), Short: short, Level: render.LevelError})
	}
	return out
}

// sarifFindings converts the active lint findings; the statement text feeds the
// fingerprint. Ignored findings are left out of SARIF: the suppression was
// reviewed in the migration itself, and the --json result keeps them with
// their reason.
func sarifFindings(p plan.Plan, fs []lint.Finding) []render.Finding {
	fs = lint.Active(fs)
	sql := map[int]string{}
	for _, s := range p.Statements {
		sql[s.N] = s.SQL
	}
	out := make([]render.Finding, 0, len(fs))
	for _, f := range fs {
		level := render.LevelError
		if f.Severity == lint.Warning {
			level = render.LevelWarning
		}
		stmt := sql[f.Statement]
		if stmt == "" {
			stmt = fmt.Sprintf("line %d", f.Line)
		}
		msg := f.Message
		if f.Fix != "" {
			msg += ". Fix: " + f.Fix
		}
		out = append(out, render.Finding{RuleID: f.Rule, Level: level, Message: msg, File: filepath.ToSlash(f.File), StartLine: f.Line, Statement: stmt})
	}
	return out
}

// labOptions are the flags shared by commands that touch the lab.
type labOptions struct {
	dsn, template, queries string
	labConfig              string
	port, pgVersion        int
	budgets                []string
	holdMS                 int
	changeID               string
	workload               string // declared workload file (rehearse --workload); empty: probes only
}

func (o *labOptions) register(c *cobra.Command) {
	o.registerLab(c)
	c.Flags().StringVar(&o.queries, "queries", "", "previous-version query catalog directory for ATK-001 (default $"+EnvQueries+")")
	c.Flags().StringArrayVar(&o.budgets, "budget", nil, "stall budget in ms: N, or table=N (v0.1 applies one budget to every table)")
	c.Flags().IntVar(&o.pgVersion, "pg-version", 0, "expected Postgres major version of the lab (0: any)")
	c.Flags().IntVar(&o.holdMS, "hold-ms", 0, "ATK-005a reader hold in ms (default: catalog default)")
	c.Flags().StringVar(&o.changeID, "cr", "CR-1", "change request id recorded in the proof")
}

// registerLab registers only the flags that locate the lab (rehearse, prove, doctor).
func (o *labOptions) registerLab(c *cobra.Command) {
	c.Flags().StringVar(&o.dsn, "lab-dsn", "", "lab admin DSN: maintenance database postgres on 127.0.0.1/localhost (default $"+EnvLabDSN+")")
	c.Flags().IntVar(&o.port, "lab-port", 0, "allowed lab port (default $"+golden.LabPortEnv+" or 55432)")
	c.Flags().StringVar(&o.template, "template", "", "lab template database (default $"+EnvTemplate+" or "+defaultTemplate+")")
	c.Flags().StringVar(&o.labConfig, "lab-config", "", "lab config with the least-privilege role credentials (default $"+golden.EnvLabConfig+" or ~/.config/pgairlock/lab.json)")
}

// changeIDPattern is the change id pattern of schema/proof.v1.json (change.id).
var changeIDPattern = regexp.MustCompile(`^CR-[1-9][0-9]*$`)

// validateChangeID refuses a --cr value the proof schema would reject later.
func validateChangeID(id string) error {
	if !changeIDPattern.MatchString(id) {
		return fmt.Errorf("--cr %q: want a change request id CR-<n> with n >= 1 (e.g. CR-1)", id)
	}
	return nil
}

func (o *labOptions) resolve(d *Deps) {
	if o.dsn == "" {
		o.dsn = d.Getenv(EnvLabDSN)
	}
	if o.dsn == "" {
		o.dsn = golden.DefaultDSN
	}
	if o.template == "" {
		o.template = d.Getenv(EnvTemplate)
	}
	if o.template == "" {
		o.template = defaultTemplate
	}
	if o.queries == "" {
		o.queries = d.Getenv(EnvQueries)
	}
}

// budgetMS folds --budget values into the single budget the v0.1 engine applies.
func (o *labOptions) budgetMS() (int64, error) {
	var v int64
	for _, b := range o.budgets {
		_, num, hasTable := strings.Cut(b, "=")
		if !hasTable {
			num = b
		}
		var n int64
		if _, err := fmt.Sscan(num, &n); err != nil || n <= 0 {
			return 0, fmt.Errorf("--budget %q: want N or table=N with N > 0 (milliseconds)", b)
		}
		if v != 0 && n != v {
			return 0, fmt.Errorf("--budget: v0.1 applies one budget to every table; got %d and %d", v, n)
		}
		v = n
	}
	return v, nil
}

// labError is a lab failure with its envelope code.
type labError struct {
	code string
	err  error
}

func (e *labError) Error() string { return e.err.Error() }

// connectLab validates the DSN before connecting: only the maintenance database
// on 127.0.0.1/localhost and the lab port. Anything else is a policy refusal.
func connectLab(ctx context.Context, o *labOptions) (*pgx.Conn, error) {
	cfg, err := pgx.ParseConfig(o.dsn)
	if err != nil {
		return nil, &labError{envelope.CodeUsage, fmt.Errorf("invalid lab DSN: %v", err)}
	}
	port, err := golden.LabPort(o.port)
	if err != nil {
		return nil, &labError{envelope.CodeUsage, err}
	}
	if err := golden.CheckLabConfig(cfg, port); err != nil {
		return nil, &labError{envelope.CodePolicyRefused, fmt.Errorf("not a lab target: %v", err)}
	}
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return nil, &labError{envelope.CodeEnvironment, fmt.Errorf("cannot connect to the lab: %v", err)}
	}
	if o.pgVersion > 0 {
		var num int
		if err := conn.QueryRow(ctx, "SELECT current_setting('server_version_num')::int").Scan(&num); err != nil {
			conn.Close(ctx)
			return nil, &labError{envelope.CodeEnvironment, err}
		}
		if num/10000 != o.pgVersion {
			conn.Close(ctx)
			return nil, &labError{envelope.CodeEnvironment, fmt.Errorf("lab runs Postgres %d, expected %d", num/10000, o.pgVersion)}
		}
	}
	return conn, nil
}

func loadQueries(dir string) ([]attack.Query, error) {
	if dir == "" {
		return nil, nil
	}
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

// runRehearsal runs the engine pipeline on the lab.
func runRehearsal(ctx context.Context, o *labOptions, fwd rehearse.File, undo *rehearse.File) (rehearse.Result, error) {
	return rehearseOnLab(ctx, o, rehearse.Options{Forward: fwd, Undo: undo})
}

// runSourceRehearsal rehearses a migration source's execution script; it
// writes manifest and proof v2.
func runSourceRehearsal(ctx context.Context, o *labOptions, src *source.Result) (rehearse.Result, error) {
	return rehearseOnLab(ctx, o, rehearse.Options{Source: src})
}

// overlayManifest sets the manifest inputs the engine leaves to its caller.
// Without a declared workload the engine records qps 0 and concurrency 0,
// which the manifest schema rejects (concurrency >= 1): the probes-only
// workload is recorded as concurrency 1.
func overlayManifest(m *proof.Manifest) {
	if m.Concurrency < 1 {
		m.Concurrency = 1
	}
}

// rehearseOnLab runs the engine pipeline on the lab with what (Forward and
// Undo, or Source) and the lab options. A script (Source) runs under a
// manifest computed first, overlaid and checked against manifest.v2.json, so
// the proof's manifest_sha names a schema-valid manifest.
func rehearseOnLab(ctx context.Context, o *labOptions, what rehearse.Options) (rehearse.Result, error) {
	if err := validateChangeID(o.changeID); err != nil { // every caller (CLI, MCP) before the lab is touched
		return rehearse.Result{}, &labError{envelope.CodeUsage, err}
	}
	budget, err := o.budgetMS()
	if err != nil {
		return rehearse.Result{}, &labError{envelope.CodeUsage, err}
	}
	queries, err := loadQueries(o.queries)
	if err != nil {
		return rehearse.Result{}, &labError{envelope.CodeUsage, fmt.Errorf("query catalog: %v", err)}
	}
	var wl *workload.Config
	if o.workload != "" {
		c, err := workload.Load(o.workload)
		if err != nil {
			return rehearse.Result{}, &labError{envelope.CodeUsage, fmt.Errorf("--workload %s: %v", o.workload, err)}
		}
		wl = &c
	}
	admin, err := connectLab(ctx, o) // refuses non-lab targets before anything else
	if err != nil {
		return rehearse.Result{}, err
	}
	defer admin.Close(context.Background())
	// Migrations never run as the lab admin: the least-privilege lab roles come
	// from the lab config written by `pgairlock lab init`.
	labCfgPath := o.labConfig
	if labCfgPath == "" {
		labCfgPath = golden.DefaultLabConfigPath()
	}
	lc, err := golden.LoadLabConfig(labCfgPath)
	if err != nil {
		return rehearse.Result{}, &labError{envelope.CodeEnvironment, fmt.Errorf("lab roles not configured (%s): run pgairlock lab init: %v", labCfgPath, err)}
	}
	// Startup sweep before the run's lease: drop clones a crashed run recorded.
	// A busy lease is not an error here; Run waits for it.
	if err := rehearse.Sweep(ctx, admin, nil); err != nil && !errors.Is(err, clone.ErrLeaseTimeout) {
		return rehearse.Result{}, &labError{envelope.CodeEnvironment, fmt.Errorf("startup clone sweep: %v", err)}
	}
	ro := what
	ro.Roles = engineadapter.RolesFrom(lc)
	ro.Admin, ro.Template, ro.ChangeID = admin, o.template, o.changeID
	ro.BudgetMS, ro.HoldMS, ro.OldQueries, ro.Workload = budget, o.holdMS, queries, wl
	if ro.Source != nil {
		m, err := rehearse.Manifest(ctx, ro)
		if err != nil {
			return rehearse.Result{}, engineError(o, "manifest", err)
		}
		overlayManifest(&m)
		b, err := json.Marshal(m)
		if err == nil {
			err = schema.Validate("manifest.v2.json", b)
		}
		if err != nil {
			return rehearse.Result{}, &labError{envelope.CodeEnvironment, fmt.Errorf("the manifest does not satisfy schema/manifest.v2.json: %v", err)}
		}
		ro.Manifest = &m
	}
	res, err := rehearse.Run(ctx, ro)
	if err != nil {
		return res, engineError(o, "rehearsal", err)
	}
	return res, nil
}

// engineError maps an engine failure to its envelope code.
func engineError(o *labOptions, step string, err error) error {
	if errors.Is(err, clone.ErrNotLabTemplate) {
		return &labError{envelope.CodePolicyRefused, fmt.Errorf("%q is not a prepared lab template (datistemplate): %v", o.template, err)}
	}
	return &labError{envelope.CodeEnvironment, fmt.Errorf("%s failed: %v", step, err)}
}

func labFail(err error) envelope.Envelope {
	var le *labError
	if !errors.As(err, &le) {
		return failEnv(envelope.CodeEnvironment, err.Error(), "Check the lab and retry.")
	}
	switch le.code {
	case envelope.CodePolicyRefused:
		return failEnv(le.code, le.err.Error(), "Point --lab-dsn at the local lab (maintenance database postgres on 127.0.0.1) and --template at a prepared lab template.",
			"pgairlock only rehearses on clones of a lab template; it never connects to other databases.")
	case envelope.CodeUsage:
		return failEnv(le.code, le.err.Error(), "Fix the flags and retry.")
	default:
		msg := le.err.Error()
		switch {
		case strings.Contains(msg, "sentinel row"):
			return failEnv(le.code, msg, "Add a sentinel row with primary key id = 0 to every table the migration touches, in the template, then retry.",
				"ALTER DATABASE <template> ALLOW_CONNECTIONS true; insert the row; ALTER DATABASE <template> ALLOW_CONNECTIONS false.")
		case strings.Contains(msg, "lab roles not configured"):
			return failEnv(le.code, msg, "Run pgairlock lab init once on this lab (it creates the least-privilege roles), then retry.")
		default:
			return failEnv(le.code, msg, "Start the lab Postgres and build the template (pgairlock lab init), then retry.")
		}
	}
}

func readRehearseFile(path string) (rehearse.File, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return rehearse.File{}, err
	}
	return rehearse.File{Name: filepath.Base(path), SQL: string(b)}, nil
}

// exitForVerdict maps a proof verdict (recomputed by code) to the exit code.
func exitForVerdict(p proof.Proof) int { return envelope.ExitCodeForVerdict(proof.ComputeVerdict(p)) }
