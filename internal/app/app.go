// Package app holds the use cases shared by REST, CLI and MCP. Every use case
// takes the authenticated principal and authorizes with auth.Authorize before
// touching the store; decisions delegate to store.Decide, which enforces the
// approval policy transactionally. MCPBackend (mcp_backend.go) serves the
// propose-only MCP tools of `pgairlock serve` with these use cases.
package app

import (
	"context"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/pgairlock/pgairlock/internal/auth"
	"github.com/pgairlock/pgairlock/internal/migsource"
	"github.com/pgairlock/pgairlock/internal/policy"
	"github.com/pgairlock/pgairlock/internal/store"
	"github.com/pgairlock/pgairlock/pkg/engine/parse"
	"github.com/pgairlock/pgairlock/pkg/proof"
)

// App wires the store and the engine.
type App struct {
	st  *store.Store
	eng Engine
	Now func() time.Time
	// SessionIdle ends a console session after this long without a request
	// (default auth.DefaultSessionIdle).
	SessionIdle time.Duration
	// RunLimits caps the rehearsals of each agent:propose token (default
	// policy.DefaultRunLimits).
	RunLimits          policy.RunLimits
	runHeartbeatTicker func() (<-chan time.Time, func())
}

func New(st *store.Store, eng Engine) *App {
	if eng == nil {
		eng = UnavailableEngine{}
	}
	if overlay, ok := eng.(interface{ OverlayManifest(*proof.Manifest) }); ok {
		st.SetEngineOverlay(overlay.OverlayManifest)
	}
	return &App{st: st, eng: eng, Now: time.Now, SessionIdle: auth.DefaultSessionIdle, RunLimits: policy.DefaultRunLimits}
}

// InputError is a request the caller must fix (422 invalid_input).
type InputError struct {
	Msg    string
	Fields map[string]string
}

func (e *InputError) Error() string { return e.Msg }

func invalid(msg string) error { return &InputError{Msg: msg} }

type ctxKey struct{}

// WithRequestID attaches the request id used in audit entries.
func WithRequestID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, ctxKey{}, id)
}

func requestID(ctx context.Context) string { s, _ := ctx.Value(ctxKey{}).(string); return s }

func (a *App) actor(ctx context.Context, p auth.Principal) store.Actor {
	return p.Actor(requestID(ctx))
}

// authorize applies the scope matrix and audits every 403 (authz pipeline step 6).
func (a *App) authorize(ctx context.Context, p auth.Principal, r auth.Route, res auth.Resource) error {
	err := auth.Authorize(p, r, res)
	var pe *policy.Error
	if errors.As(err, &pe) && pe.HTTP == 403 {
		e := store.AuditEntry{Action: string(r), ResourceKind: "project", Result: "denied", ErrorCode: pe.Code}
		if res.Exists {
			e.ProjectID, e.TeamID = &res.ProjectID, &res.TeamID
		}
		if aerr := a.st.RecordAudit(ctx, a.actor(ctx, p), e); aerr != nil {
			return aerr
		}
	}
	return err
}

// DenyAgentRoute refuses an agent:propose token on a route outside its
// allowlist (authz spec, non-resource pipeline step 2: scope first, before
// routing, so it also covers paths that do not exist) and records the denied
// attempt in the audit log, like every 403.
func (a *App) DenyAgentRoute(ctx context.Context, p auth.Principal, method, path string) error {
	refusal := policy.Refuse(policy.CodeScopeDenied)
	e := store.AuditEntry{Action: "route", ResourceKind: "route", ResourceID: method + " " + path, Result: "denied", ErrorCode: refusal.Code}
	if p.TokenProject != 0 {
		if res, err := a.projectResource(ctx, p.TokenProject); err == nil && res.Exists {
			e.ProjectID, e.TeamID = &res.ProjectID, &res.TeamID
		}
	}
	if err := a.st.RecordAudit(ctx, a.actor(ctx, p), e); err != nil {
		return err
	}
	return refusal
}

func (a *App) projectResource(ctx context.Context, projectID int64) (auth.Resource, error) {
	pr, err := a.st.GetProject(ctx, projectID)
	if errors.Is(err, store.ErrNotFound) {
		return auth.Resource{}, nil
	}
	if err != nil {
		return auth.Resource{}, err
	}
	return auth.Resource{Exists: true, ProjectID: pr.ID, TeamID: pr.TeamID}, nil
}

func (a *App) authorizeProject(ctx context.Context, p auth.Principal, r auth.Route, projectID int64) error {
	res, err := a.projectResource(ctx, projectID)
	if err != nil {
		return err
	}
	return a.authorize(ctx, p, r, res)
}

func (a *App) authorizeChange(ctx context.Context, p auth.Principal, r auth.Route, changeID int64) (store.Change, error) {
	c, err := a.st.GetChange(ctx, changeID)
	if errors.Is(err, store.ErrNotFound) {
		return c, a.authorize(ctx, p, r, auth.Resource{})
	}
	if err != nil {
		return c, err
	}
	return c, a.authorize(ctx, p, r, auth.Resource{Exists: true, ProjectID: c.ProjectID, TeamID: c.TeamID})
}

// --- startup ---

// SweepEngineUpgrade runs before the server takes requests: when the engine
// reports a version, the store records it and, if it changed since the last
// start, makes every change with a proof stale (P-AC26). It returns how many
// changes went stale and whether the sweep ran (false for an unversioned
// engine).
func (a *App) SweepEngineUpgrade(ctx context.Context) (int, bool, error) {
	v, ok := a.eng.(VersionedEngine)
	if !ok || v.EngineVersion() == "" {
		return 0, false, nil
	}
	n, err := a.st.SweepEngineUpgrade(ctx, v.EngineVersion())
	return n, err == nil, err
}

// --- sessions and principals ---

// Login checks a password and opens a session; it returns the cookie value.
// Unknown user, disabled user and wrong password are the same error.
func (a *App) Login(ctx context.Context, email, password string) (string, time.Time, error) {
	u, err := a.st.UserByEmail(ctx, email)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return "", time.Time{}, err
	}
	ok := false
	if err == nil && u.DisabledAt == nil {
		ok, _ = auth.VerifyPassword(u.PasswordHash, password)
	} else {
		_, _ = auth.VerifyPassword(dummyHash, password) // same work for unknown users
	}
	if !ok {
		if err := a.st.RecordFailedLogin(ctx, requestID(ctx)); err != nil {
			return "", time.Time{}, err
		}
		return "", time.Time{}, policy.Refuse(policy.CodeUnauthenticated)
	}
	value, hash, err := auth.NewSessionToken()
	if err != nil {
		return "", time.Time{}, err
	}
	now := a.Now()
	exp := now.Add(auth.SessionLifetime)
	if err := a.st.CreateSession(ctx, u.ID, hash, now, exp); err != nil {
		return "", time.Time{}, err
	}
	return value, exp, nil
}

var dummyHash, _ = auth.HashPassword("pgairlock-timing-equalizer")

// Logout ends a session.
func (a *App) Logout(ctx context.Context, sessionValue string) error {
	return a.st.RevokeSession(ctx, auth.HashToken(sessionValue))
}

// SessionPrincipal resolves a session cookie with the user's current roles.
func (a *App) SessionPrincipal(ctx context.Context, value string) (auth.Principal, error) {
	uid, err := auth.ResolveSession(ctx, a.st, value, a.Now(), a.SessionIdle)
	if err != nil {
		return auth.Principal{}, err
	}
	roles, err := a.st.Roles(ctx, uid)
	return auth.Principal{Kind: auth.PrincipalSession, UserID: uid, Roles: roles}, err
}

// TokenPrincipal resolves a bearer token with its owner's current roles.
func (a *App) TokenPrincipal(ctx context.Context, value string) (auth.Principal, error) {
	t, err := auth.ResolveToken(ctx, a.st, value, a.Now())
	if err != nil {
		return auth.Principal{}, err
	}
	roles, err := a.st.Roles(ctx, t.OwnerID)
	return auth.TokenPrincipal(t, roles), err
}

// --- projects ---

func (a *App) ListProjects(ctx context.Context, p auth.Principal) ([]store.Project, error) {
	teams := make([]int64, 0, len(p.Roles))
	for t := range p.Roles {
		teams = append(teams, t)
	}
	all, err := a.st.ListProjects(ctx, teams)
	if err != nil || p.Kind != auth.PrincipalToken {
		return all, err
	}
	var own []store.Project
	for _, pr := range all {
		if pr.ID == p.TokenProject {
			own = append(own, pr)
		}
	}
	return own, nil
}

func (a *App) CreateProject(ctx context.Context, p auth.Principal, teamID int64, name string) (store.Project, error) {
	if strings.TrimSpace(name) == "" {
		return store.Project{}, &InputError{Msg: "project name is required", Fields: map[string]string{"name": "project name is required"}}
	}
	if p.IsAgent() {
		return store.Project{}, a.authorize(ctx, p, auth.RouteProjectWrite, auth.Resource{Exists: true, TeamID: teamID, ProjectID: p.TokenProject})
	}
	// A new project belongs to no token, so token principals cannot see the target (404).
	if err := a.authorize(ctx, p, auth.RouteProjectWrite, auth.Resource{Exists: p.Kind == auth.PrincipalSession, TeamID: teamID}); err != nil {
		return store.Project{}, err
	}
	project, err := a.st.CreateProject(ctx, a.actor(ctx, p), teamID, name)
	if errors.Is(err, store.ErrDuplicateProject) {
		return project, &InputError{Msg: "project name already exists in this team", Fields: map[string]string{"name": "project name already exists in this team"}}
	}
	return project, err
}

func (a *App) GetProject(ctx context.Context, p auth.Principal, id int64) (store.Project, error) {
	if err := a.authorizeProject(ctx, p, auth.RouteProjectRead, id); err != nil {
		return store.Project{}, err
	}
	return a.st.GetProject(ctx, id)
}

// --- connections and budgets ---

func (a *App) ListConnections(ctx context.Context, p auth.Principal, projectID int64) ([]store.Connection, error) {
	if err := a.authorizeProject(ctx, p, auth.RouteConnectionList, projectID); err != nil {
		return nil, err
	}
	return a.st.ListConnections(ctx, projectID)
}

func (a *App) CreateConnection(ctx context.Context, p auth.Principal, in store.ConnectionInput) (store.Connection, error) {
	if err := a.authorizeProject(ctx, p, auth.RouteConnectionWrite, in.ProjectID); err != nil {
		return store.Connection{}, err
	}
	switch in.Kind {
	case store.KindLabGolden, store.KindLabTarget, store.KindOther:
	default:
		return store.Connection{}, invalid("kind must be lab_golden, lab_target or other")
	}
	if in.Env == "" || in.DSN == "" {
		return store.Connection{}, invalid("env and dsn are required")
	}
	c, err := a.st.CreateConnection(ctx, a.actor(ctx, p), in)
	if errors.Is(err, store.ErrDuplicateEnv) {
		return c, invalid("an environment with this name already exists in the project")
	}
	return c, err
}

func (a *App) Budgets(ctx context.Context, p auth.Principal, projectID int64) (map[string]int64, error) {
	if err := a.authorizeProject(ctx, p, auth.RouteBudgetRead, projectID); err != nil {
		return nil, err
	}
	return a.st.Budgets(ctx, projectID)
}

func (a *App) SetBudget(ctx context.Context, p auth.Principal, projectID int64, invariant string, ms int) error {
	if err := a.authorizeProject(ctx, p, auth.RouteBudgetSet, projectID); err != nil {
		return err
	}
	parts := strings.Split(invariant, ".")
	if len(parts) != 3 || (parts[0] != "read_stall_budget" && parts[0] != "write_stall_budget") || strings.TrimSpace(parts[1]) == "" || strings.TrimSpace(parts[2]) == "" || ms < 1 {
		return invalid("budget must name read_stall_budget.schema.table or write_stall_budget.schema.table and be >= 1 ms")
	}
	return a.st.SetBudget(ctx, a.actor(ctx, p), projectID, invariant, ms)
}

// --- changes ---

// maxFileBytes limits each migration SQL body independently.
const maxFileBytes = 256 * 1024

func validFiles(files []store.File) error {
	kinds := map[string]bool{}
	for i, f := range files {
		if f.Kind != "V" && f.Kind != "U" {
			return invalid("file kind must be V or U")
		}
		if kinds[f.Kind] {
			return invalid("at most one " + f.Kind + " file")
		}
		if f.Name == "" || len(f.Body) == 0 {
			return invalid("file name and sql are required")
		}
		if len(f.Body) > maxFileBytes {
			return invalid("file sql is limited to 256 KiB")
		}
		files[i].Transactional = !parse.NoTransaction(string(f.Body))
		kinds[f.Kind] = true
	}
	if !kinds["V"] {
		return invalid("a change needs a V file")
	}
	return nil
}

// MaxIntent is the longest intent, in characters.
const MaxIntent = 2000

func validIntent(intent string) error {
	if utf8.RuneCountInString(intent) > MaxIntent {
		return invalid("intent is limited to 2000 characters")
	}
	return nil
}

func (a *App) CreateChange(ctx context.Context, p auth.Principal, projectID int64, title, intent string, files []store.File, idempotencyKey string, transformations ...proof.Transformation) (store.Change, error) {
	return a.createChange(ctx, p, store.ChangeInput{ExpectedTransformations: transformations, ProjectID: projectID, Title: title, Intent: intent, Files: files, IdempotencyKey: idempotencyKey})
}

// CreateSourceChange creates a change from a migration source (a tool's
// layout sent as files) instead of single files. The source is loaded with
// the same code as the CLI's --from/--dir before it is stored.
func (a *App) CreateSourceChange(ctx context.Context, p auth.Principal, projectID int64, title, intent string, src store.Source, idempotencyKey string, transformations ...proof.Transformation) (store.Change, error) {
	return a.createChange(ctx, p, store.ChangeInput{ExpectedTransformations: transformations, ProjectID: projectID, Title: title, Intent: intent, Source: &src, IdempotencyKey: idempotencyKey})
}

func (a *App) createChange(ctx context.Context, p auth.Principal, in store.ChangeInput) (store.Change, error) {
	if err := a.authorizeProject(ctx, p, auth.RouteChangePropose, in.ProjectID); err != nil {
		return store.Change{}, err
	}
	if err := validTransformations(in.ExpectedTransformations); err != nil {
		return store.Change{}, err
	}
	if in.IdempotencyKey != "" {
		// Fingerprint before validFiles derives the transactional flags.
		body, err := proof.CanonicalJSON(in)
		if err != nil {
			return store.Change{}, err
		}
		in.RequestBody = body
	}
	var err error
	if in.Source != nil {
		if len(in.Files) > 0 {
			return store.Change{}, invalid("a change has single files or a migration source, not both")
		}
		err = validSource(*in.Source)
	} else {
		err = validFiles(in.Files)
	}
	if err := errors.Join(err, validIntent(in.Intent)); err != nil {
		return store.Change{}, invalid(err.Error())
	}
	return a.st.CreateChange(ctx, a.actor(ctx, p), in)
}

func errIfSource(cond bool, msg string) error {
	if cond {
		return invalid(msg)
	}
	return nil
}

// SourceFrom is a migration source as REST and MCP receive it (files as
// path → text), for the store; both surfaces use it (M-AC10).
func SourceFrom(spec migsource.Spec, files map[string]string) store.Source {
	out := make(map[string][]byte, len(files))
	for p, body := range files {
		out[p] = []byte(body)
	}
	return store.Source{Spec: spec, Files: out}
}

// validSource loads the source exactly as the CLI does (migsource) and
// refuses it with the adapter's reason (file and line under the migrations
// directory) when the tool's semantics cannot be established, or when nothing
// is pending.
func validSource(src store.Source) error {
	res, err := migsource.LoadFiles(src.Spec, src.Files)
	if err != nil {
		return &InputError{Msg: err.Error(), Fields: map[string]string{"source": err.Error()}}
	}
	if len(res.Script.Statements()) == 0 {
		return invalid("the migration source has no pending migration statement; check the files and pending")
	}
	return nil
}

func validTransformations(ts []proof.Transformation) error {
	if err := proof.ValidateTransformations(ts); err != nil {
		return &InputError{Msg: err.Error(), Fields: map[string]string{"expected_transformations": err.Error()}}
	}
	return nil
}

// authorOrDBA applies the author-or-DBA rule to a loaded change, auditing a refusal.
func (a *App) authorOrDBA(ctx context.Context, p auth.Principal, r auth.Route, c store.Change) error {
	// An agent:propose token never uses its owner's DBA role (authz: owner must be the author); a human
	// token acts as its owner, DBA role included.
	err := policy.AuthorOrDBA(c.AuthorOwner == p.UserID, !p.IsAgent() && p.Roles[c.TeamID] == store.RoleDBA)
	if err != nil {
		crID := c.ID
		if aerr := a.st.RecordAudit(ctx, a.actor(ctx, p), store.AuditEntry{Action: string(r), ResourceKind: "change", ResourceID: strconv.FormatInt(c.ID, 10),
			ProjectID: &c.ProjectID, TeamID: &c.TeamID, ChangeID: &crID, Result: "denied", ErrorCode: policy.CodeAuthorOrDBARequired}); aerr != nil {
			return aerr
		}
	}
	return err
}

// UpdateChangeMeta edits the title and intent of a draft (author or DBA).
func (a *App) UpdateChangeMeta(ctx context.Context, p auth.Principal, id, expectedVersion int64, m store.ChangeMeta) (store.Change, error) {
	c, err := a.authorizeChange(ctx, p, auth.RouteChangePropose, id)
	if err != nil {
		return store.Change{}, err
	}
	if err := a.authorOrDBA(ctx, p, auth.RouteChangePropose, c); err != nil {
		return store.Change{}, err
	}
	if m.ExpectedTransformations != nil {
		if err := validTransformations(*m.ExpectedTransformations); err != nil {
			return store.Change{}, err
		}
	}
	if m.Intent != nil {
		if err := validIntent(*m.Intent); err != nil {
			return store.Change{}, err
		}
	}
	return a.st.UpdateChangeMeta(ctx, a.actor(ctx, p), id, expectedVersion, m)
}

// DeleteChange deletes a draft (author or DBA; never an agent token).
func (a *App) DeleteChange(ctx context.Context, p auth.Principal, id, expectedVersion int64) error {
	c, err := a.authorizeChange(ctx, p, auth.RouteChangeDelete, id)
	if err != nil {
		return err
	}
	if err := a.authorOrDBA(ctx, p, auth.RouteChangeDelete, c); err != nil {
		return err
	}
	return a.st.DeleteChange(ctx, a.actor(ctx, p), id, expectedVersion)
}

func (a *App) authorizeConnection(ctx context.Context, p auth.Principal, connID int64) error {
	c, team, err := a.st.GetConnection(ctx, connID)
	if errors.Is(err, store.ErrNotFound) {
		return a.authorize(ctx, p, auth.RouteConnectionWrite, auth.Resource{})
	}
	if err != nil {
		return err
	}
	return a.authorize(ctx, p, auth.RouteConnectionWrite, auth.Resource{Exists: true, ProjectID: c.ProjectID, TeamID: team})
}

// UpdateConnection changes an environment (DBA). The DSN is never returned.
func (a *App) UpdateConnection(ctx context.Context, p auth.Principal, connID int64, patch store.ConnectionPatch) (store.Connection, int, error) {
	if err := a.authorizeConnection(ctx, p, connID); err != nil {
		return store.Connection{}, 0, err
	}
	if (patch.Env != nil && *patch.Env == "") || (patch.DSN != nil && *patch.DSN == "") {
		return store.Connection{}, 0, invalid("env and dsn cannot be empty")
	}
	c, revoked, err := a.st.UpdateConnection(ctx, a.actor(ctx, p), connID, patch)
	if errors.Is(err, store.ErrDuplicateEnv) {
		return c, 0, invalid("an environment with this name already exists in the project")
	}
	return c, revoked, err
}

// DeleteConnection removes an environment (DBA) that no approval points at.
func (a *App) DeleteConnection(ctx context.Context, p auth.Principal, connID int64) error {
	if err := a.authorizeConnection(ctx, p, connID); err != nil {
		return err
	}
	return a.st.DeleteConnection(ctx, a.actor(ctx, p), connID)
}

// DeleteBudget removes a lock budget (DBA); the project's proofs become stale.
func (a *App) DeleteBudget(ctx context.Context, p auth.Principal, projectID int64, invariant string) error {
	if err := a.authorizeProject(ctx, p, auth.RouteBudgetSet, projectID); err != nil {
		return err
	}
	return a.st.DeleteBudget(ctx, a.actor(ctx, p), projectID, invariant)
}

func (a *App) ListChanges(ctx context.Context, p auth.Principal, projectID int64) ([]store.Change, error) {
	if err := a.authorizeProject(ctx, p, auth.RouteChangeRead, projectID); err != nil {
		return nil, err
	}
	return a.st.ListChanges(ctx, projectID)
}

func (a *App) GetChange(ctx context.Context, p auth.Principal, id int64) (store.Change, error) {
	return a.authorizeChange(ctx, p, auth.RouteChangeRead, id)
}

func (a *App) ChangeFiles(ctx context.Context, p auth.Principal, id int64) ([]store.File, error) {
	if _, err := a.authorizeChange(ctx, p, auth.RouteChangeRead, id); err != nil {
		return nil, err
	}
	return a.st.ChangeFiles(ctx, id)
}

// ChangeSource returns the migration source of a change (nil for single files).
func (a *App) ChangeSource(ctx context.Context, p auth.Principal, id int64) (*store.Source, error) {
	if _, err := a.authorizeChange(ctx, p, auth.RouteChangeRead, id); err != nil {
		return nil, err
	}
	return a.st.ChangeSource(ctx, id)
}

// EditChangeSource replaces the migration source of a source change.
func (a *App) EditChangeSource(ctx context.Context, p auth.Principal, id, expectedVersion int64, src store.Source) (store.Change, error) {
	if _, err := a.authorizeChange(ctx, p, auth.RouteChangePropose, id); err != nil {
		return store.Change{}, err
	}
	if files, err := a.st.ChangeFiles(ctx, id); err != nil || len(files) > 0 {
		return store.Change{}, errors.Join(err, errIfSource(len(files) > 0, "this change has single files; edit its files instead of a migration source"))
	}
	if err := validSource(src); err != nil {
		return store.Change{}, err
	}
	return a.st.EditChangeSource(ctx, a.actor(ctx, p), id, expectedVersion, src)
}

func (a *App) EditChange(ctx context.Context, p auth.Principal, id, expectedVersion int64, files []store.File) (store.Change, error) {
	if _, err := a.authorizeChange(ctx, p, auth.RouteChangePropose, id); err != nil {
		return store.Change{}, err
	}
	if src, err := a.st.ChangeSource(ctx, id); err != nil || src != nil {
		return store.Change{}, errors.Join(err, errIfSource(src != nil, "this change has a migration source; edit its source instead of its files"))
	}
	if err := validFiles(files); err != nil {
		return store.Change{}, err
	}
	return a.st.EditChange(ctx, a.actor(ctx, p), id, expectedVersion, files)
}

func (a *App) engineChange(ctx context.Context, c store.Change) (Change, error) {
	files, err := a.st.ChangeFiles(ctx, c.ID)
	if err != nil {
		return Change{}, err
	}
	src, err := a.st.ChangeSource(ctx, c.ID)
	return Change{Change: c, Files: files, Source: src}, err
}

// Lint runs the engine's linter and records the lint step.
func (a *App) Lint(ctx context.Context, p auth.Principal, id, expectedVersion int64) (store.Change, []Finding, error) {
	c, err := a.authorizeChange(ctx, p, auth.RouteChangePropose, id)
	if err != nil {
		return c, nil, err
	}
	ec, err := a.engineChange(ctx, c)
	if err != nil {
		return c, nil, err
	}
	findings, err := a.eng.Lint(ctx, ec)
	if err != nil {
		return c, nil, err
	}
	c, err = a.st.LintChange(ctx, a.actor(ctx, p), id, expectedVersion)
	return c, findings, err
}

type familyKey struct{}

var authorFamily = regexp.MustCompile(`^[a-z0-9-]{0,40}$`)

// WithAuthorFamily declares, for a rehearsal, the model family of the agent
// that authored the change (for example "anthropic"); the adversary must come
// from a different family. "" means unknown.
func WithAuthorFamily(ctx context.Context, family string) (context.Context, error) {
	if !authorFamily.MatchString(family) {
		return ctx, invalid("author family must be lowercase letters, digits or '-', at most 40 characters")
	}
	return context.WithValue(ctx, familyKey{}, family), nil
}

// Rehearse runs the engine on the current manifest and records the proof. An
// agent token is held to its run limits (a.RunLimits).
func (a *App) Rehearse(ctx context.Context, p auth.Principal, id, expectedVersion int64) (store.Change, error) {
	c, err := a.authorizeChange(ctx, p, auth.RouteChangePropose, id)
	if err != nil {
		return c, err
	}
	if p.IsAgent() {
		run, err := a.st.StartRun(ctx, id, p.TokenID, a.Now(), a.RunLimits)
		if err != nil {
			return c, err
		}
		defer func() {
			finishCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), store.RunHeartbeatInterval)
			defer cancel()
			_ = a.st.FinishRun(finishCtx, run, a.Now())
		}()
		var stop func()
		ctx, stop = a.heartbeatRun(ctx, run)
		defer stop()
	}
	ec, err := a.engineChange(ctx, c)
	if err != nil {
		return c, err
	}
	ec.AuthorFamily, _ = ctx.Value(familyKey{}).(string)
	base, err := a.eng.Manifest(ctx, ec)
	if err != nil {
		return c, err
	}
	m, err := a.st.CurrentManifest(ctx, id, base)
	if err != nil {
		return c, err
	}
	pr, err := a.eng.Rehearse(ctx, ec, m)
	if err != nil {
		return c, err
	}
	return a.st.RecordProof(ctx, a.actor(ctx, p), id, expectedVersion, pr, m)
}

// GetProof returns the current proof and its recorded source schema hash.
func (a *App) GetProof(ctx context.Context, p auth.Principal, id int64) (proof.Proof, string, error) {
	if _, err := a.authorizeChange(ctx, p, auth.RouteChangeRead, id); err != nil {
		return proof.Proof{}, "", err
	}
	pr, src, err := a.st.CurrentProof(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return pr, src, invalid("this change has no proof yet; rehearse it first")
	}
	return pr, src, err
}

// Decide approves, approves with exception or rejects. The store enforces
// visibility, scope, role, author and the binding in one transaction.
func (a *App) Decide(ctx context.Context, p auth.Principal, req store.DecisionRequest) (store.DecisionResult, error) {
	if !policy.IsDecision(req.Action) {
		return store.DecisionResult{}, invalid("unknown decision")
	}
	return a.st.Decide(ctx, a.actor(ctx, p), req)
}

// --- tokens and audit ---

// CreateToken mints a token owned by the caller for a project; the value is returned once.
func (a *App) CreateToken(ctx context.Context, p auth.Principal, projectID int64, scope, name string, expires time.Time) (store.Token, string, error) {
	if err := a.authorizeProject(ctx, p, auth.RouteTokenCreate, projectID); err != nil {
		return store.Token{}, "", err
	}
	if scope != store.ScopeHuman && scope != store.ScopeAgentPropose {
		return store.Token{}, "", invalid("scope must be human or agent:propose")
	}
	if err := auth.ValidateTokenExpiry(expires, a.Now()); err != nil {
		return store.Token{}, "", invalid(err.Error())
	}
	value, hash, err := auth.NewToken()
	if err != nil {
		return store.Token{}, "", err
	}
	t, err := a.st.CreateToken(ctx, a.actor(ctx, p), store.TokenInput{OwnerID: p.UserID, ProjectID: projectID, Scope: scope,
		Name: name, Hash: hash, ExpiresAt: expires})
	return t, value, err
}

func (a *App) RevokeToken(ctx context.Context, p auth.Principal, tokenID int64) error {
	t, err := a.st.GetToken(ctx, tokenID)
	res := auth.Resource{}
	switch {
	case errors.Is(err, store.ErrNotFound):
	case err != nil:
		return err
	default:
		pr, err := a.st.GetProject(ctx, t.ProjectID)
		if err != nil {
			return err
		}
		res = auth.Resource{Exists: true, ProjectID: t.ProjectID, TeamID: pr.TeamID, OwnerID: t.OwnerID}
	}
	if err := a.authorize(ctx, p, auth.RouteTokenRevoke, res); err != nil {
		return err
	}
	err = a.st.RevokeToken(ctx, a.actor(ctx, p), tokenID)
	if errors.Is(err, store.ErrNotFound) {
		return nil // already revoked: idempotent
	}
	return err
}

func (a *App) Audit(ctx context.Context, p auth.Principal, projectID int64) ([]store.AuditEntry, error) {
	if err := a.authorizeProject(ctx, p, auth.RouteAuditRead, projectID); err != nil {
		return nil, err
	}
	return a.st.Audit(ctx, store.AuditFilter{ProjectID: projectID})
}

func (a *App) UpdateProject(ctx context.Context, p auth.Principal, id, expectedVersion int64, name string) (store.Project, error) {
	if err := a.authorizeProject(ctx, p, auth.RouteProjectWrite, id); err != nil {
		return store.Project{}, err
	}
	if strings.TrimSpace(name) == "" {
		return store.Project{}, &InputError{Msg: "project name is required", Fields: map[string]string{"name": "project name is required"}}
	}
	project, err := a.st.UpdateProject(ctx, a.actor(ctx, p), id, expectedVersion, name)
	if errors.Is(err, store.ErrDuplicateProject) {
		return project, &InputError{Msg: "project name already exists in this team", Fields: map[string]string{"name": "project name already exists in this team"}}
	}
	return project, err
}

func (a *App) DeleteProject(ctx context.Context, p auth.Principal, id int64) error {
	if err := a.authorizeProject(ctx, p, auth.RouteProjectWrite, id); err != nil {
		return err
	}
	return a.st.DeleteProject(ctx, a.actor(ctx, p), id)
}
