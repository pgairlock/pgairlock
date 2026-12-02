package api

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/pgairlock/pgairlock/internal/app"
	"github.com/pgairlock/pgairlock/internal/auth"
	"github.com/pgairlock/pgairlock/internal/migsource"
	"github.com/pgairlock/pgairlock/internal/policy"
	"github.com/pgairlock/pgairlock/internal/store"
	"github.com/pgairlock/pgairlock/pkg/proof"
)

// --- views ---

type ProjectView struct {
	ID        int64  `json:"id"`
	TeamID    int64  `json:"team_id"`
	Name      string `json:"name"`
	InputsRev int64  `json:"inputs_rev"`
	Version   int64  `json:"version"`
}

func projectView(p store.Project) ProjectView {
	return ProjectView{ID: p.ID, TeamID: p.TeamID, Name: p.Name, InputsRev: p.InputsRev, Version: p.Version}
}

type ConnectionView struct {
	ID               int64  `json:"id"`
	Env              string `json:"env"`
	Kind             string `json:"kind"`
	DSN              string `json:"dsn" doc:"masked; the secret is never returned"`
	SystemIdentifier string `json:"system_identifier,omitempty"`
}

// ConnectionUpdateView is a connection after an edit and the number of live
// approvals the edit revoked (a new DSN revokes those bound to the environment).
type ConnectionUpdateView struct {
	ConnectionView
	RevokedApprovals int `json:"revoked_approvals"`
}

type ChangeView struct {
	ExpectedTransformations []proof.Transformation `json:"expected_transformations,omitempty"`
	ID                      int64                  `json:"id"`
	ProjectID               int64                  `json:"project_id"`
	Title                   string                 `json:"title"`
	Intent                  string                 `json:"intent,omitempty" doc:"why, in the author's words; not a manifest input"`
	Status                  string                 `json:"status"`
	Version                 int64                  `json:"version"`
	ManifestSHA             string                 `json:"manifest_sha,omitempty"`
	ProofDigest             string                 `json:"proof_digest,omitempty"`
	AuthorUser              *int64                 `json:"author_user,omitempty"`
	AuthorToken             *int64                 `json:"author_token,omitempty"`
	AuthorOwner             int64                  `json:"author_owner" doc:"the author, or the owner of the token that authored it (R02)"`
	UpdatedAt               time.Time              `json:"updated_at"`
	Findings                []app.Finding          `json:"findings,omitempty"`
}

func changeView(c store.Change) ChangeView {
	return ChangeView{ExpectedTransformations: c.ExpectedTransformations, ID: c.ID, ProjectID: c.ProjectID, Title: c.Title, Intent: c.Intent, Status: string(c.Status), Version: c.Version,
		ManifestSHA: c.ManifestSHA, ProofDigest: c.ProofDigest, AuthorUser: c.AuthorUser, AuthorToken: c.AuthorToken, AuthorOwner: c.AuthorOwner, UpdatedAt: c.UpdatedAt}
}

type FileBody struct {
	Kind          string `json:"kind" enum:"V,U"`
	Name          string `json:"name" minLength:"1"`
	SQL           string `json:"sql" minLength:"1"`
	Transactional bool   `json:"transactional" doc:"Client value is ignored; derived from the file header. The server stores and returns false when the trimmed first line is -- pgairlock:no-transaction, true otherwise. A leading UTF-8 BOM is ignored."`
}

func toFiles(in []FileBody) []store.File {
	out := make([]store.File, len(in))
	for i, f := range in {
		out[i] = store.File{Kind: f.Kind, Name: f.Name, Body: []byte(f.SQL), Transactional: f.Transactional}
	}
	return out
}

// SourceBody is a migration source: a tool's layout sent as files (migration
// sources spec), read with the same code as the CLI's --from/--dir.
type SourceBody struct {
	Tool        string            `json:"tool" minLength:"1" doc:"migration tool, as the CLI's --from: drizzle, flyway or prisma"`
	Files       map[string]string `json:"files" doc:"path → content of the project's files, relative to a virtual root; relative slash-separated paths only (no absolute path, '..', '.', empty or .git element, backslash or NUL)"`
	ToolVersion string            `json:"tool_version,omitempty" doc:"as --tool-version: the version of the tool that runs the migrations"`
	Pending     string            `json:"pending,omitempty" doc:"as --pending: all (default) or after:<id>"`
	PrismaParse string            `json:"prisma_parse,omitempty" doc:"as --prisma-parse (tool prisma): split or whole; a declared fact, the proof is at best amber"`
	Dir         string            `json:"dir,omitempty" doc:"the migrations directory under the virtual root, as --dir (default the root); lockfiles are found from it upwards to the root"`
}

// SourceFromBody is the store form of a REST migration source.
func SourceFromBody(in SourceBody) store.Source {
	return app.SourceFrom(migsource.Spec{Tool: in.Tool, ToolVersion: in.ToolVersion, Pending: in.Pending, PrismaParse: in.PrismaParse, Dir: in.Dir}, in.Files)
}

// SourceView is a change's stored migration source with the sha of each file.
type SourceView struct {
	SourceBody
	SHA map[string]string `json:"sha" doc:"path → sha256 of the file bytes, as the manifest's source.files record the files the tool reads"`
}

func sourceView(src *store.Source) *SourceView {
	if src == nil {
		return nil
	}
	v := &SourceView{SourceBody: SourceBody{Tool: src.Tool, ToolVersion: src.ToolVersion, Pending: src.Pending, PrismaParse: src.PrismaParse,
		Dir: src.Dir, Files: map[string]string{}}, SHA: map[string]string{}}
	for p, b := range src.Files {
		v.Files[p], v.SHA[p] = string(b), proof.FileSHA(b)
	}
	return v
}

// FileView is a stored migration file with the sha its manifest records.
type FileView struct {
	FileBody
	SHA string `json:"sha"`
}

func fileViews(in []store.File) []FileView {
	out := make([]FileView, len(in))
	for i, f := range in {
		out[i] = FileView{FileBody: FileBody{Kind: f.Kind, Name: f.Name, SQL: string(f.Body), Transactional: f.Transactional}, SHA: proof.FileSHA(f.Body)}
	}
	return out
}

// --- inputs ---

type idPath struct {
	ID int64 `path:"id"`
}

type versionBody struct {
	ExpectedVersion int64 `json:"expected_version" minimum:"1"`
}

type decisionBody struct {
	ProofDigest           string `json:"proof_digest,omitempty"`
	ManifestSHA           string `json:"manifest_sha,omitempty"`
	EnvironmentID         int64  `json:"environment_id,omitempty"`
	ExpectedFromSchemaSHA string `json:"expected_from_schema_sha,omitempty"`
	ExpectedVersion       int64  `json:"expected_version" minimum:"1"`
	Reason                string `json:"reason,omitempty"`
	Comment               string `json:"comment,omitempty"`
}

type decisionInput struct {
	ID             int64  `path:"id"`
	IdempotencyKey string `header:"Idempotency-Key" maxLength:"200"`
	Body           decisionBody
}

type LoginData struct {
	CSRFToken string    `json:"csrf_token" doc:"send as X-CSRF-Token on unsafe requests"`
	ExpiresAt time.Time `json:"expires_at"`
}

type MeData struct {
	UserID       int64             `json:"user_id"`
	Kind         string            `json:"kind"`
	Scope        string            `json:"scope,omitempty"`
	TokenProject int64             `json:"token_project,omitempty"`
	Roles        map[string]string `json:"roles" doc:"team id → role"`
	CSRFToken    string            `json:"csrf_token,omitempty"`
}

type TokenData struct {
	ID        int64     `json:"id"`
	Scope     string    `json:"scope"`
	ProjectID int64     `json:"project_id"`
	ExpiresAt time.Time `json:"expires_at"`
	Token     string    `json:"token" doc:"shown once; only its hash is stored"`
}

type DecisionView struct {
	ChangeID   int64  `json:"change_id"`
	Status     string `json:"status"`
	Version    int64  `json:"version"`
	ApprovalID int64  `json:"approval_id"`
}

type ProofView struct {
	Proof           proof.Proof `json:"proof"`
	SourceSchemaSHA string      `json:"source_schema_sha" doc:"echo as expected_from_schema_sha when approving"`
}

type AuditView struct {
	At         time.Time `json:"at"`
	ActorKind  string    `json:"actor_kind"`
	ActorUser  *int64    `json:"actor_user,omitempty"`
	ActorToken *int64    `json:"actor_token,omitempty"`
	Action     string    `json:"action"`
	ChangeID   *int64    `json:"change_id,omitempty"`
	Before     string    `json:"before_status,omitempty"`
	After      string    `json:"after_status,omitempty"`
	Result     string    `json:"result"`
	ErrorCode  string    `json:"error_code,omitempty"`
	Reason     string    `json:"reason,omitempty"`
}

func reg[I, O any](s *Server, method, path, id, summary string, status int, h func(context.Context, *I) (*O, error)) {
	huma.Register(s.api, huma.Operation{OperationID: id, Method: method, Path: path, Summary: summary, DefaultStatus: status},
		func(ctx context.Context, in *I) (*O, error) {
			out, err := h(ctx, in)
			if err != nil {
				return nil, s.fail(ctx, err)
			}
			return out, nil
		})
}

func (s *Server) routes() {
	// sessions
	type loginIn struct {
		Body struct {
			Email    string `json:"email" format:"email"`
			Password string `json:"password" minLength:"1"`
		}
	}
	type loginOut struct {
		SetCookie http.Cookie `header:"Set-Cookie"`
		Body      Env[LoginData]
	}
	reg(s, http.MethodPost, "/sessions", "login", "Log in (session cookie)", 200, func(ctx context.Context, in *loginIn) (*loginOut, error) {
		value, exp, err := s.app.Login(ctx, in.Body.Email, in.Body.Password)
		if err != nil {
			return nil, err
		}
		c := auth.SessionCookie(value, exp)
		c.Secure = !s.opts.InsecureCookies
		return &loginOut{SetCookie: *c, Body: ok(ctx, LoginData{CSRFToken: csrfToken(value), ExpiresAt: exp}, "").Body}, nil
	})
	type logoutOut struct {
		SetCookie http.Cookie `header:"Set-Cookie"`
		Body      Env[struct{}]
	}
	reg(s, http.MethodDelete, "/sessions/current", "logout", "Log out", 200, func(ctx context.Context, _ *struct{}) (*logoutOut, error) {
		if p := principal(ctx); p.IsAgent() {
			return nil, s.app.DenyAgentRoute(ctx, p, http.MethodDelete, "/sessions/current")
		}
		v, _ := ctx.Value(keySession).(string)
		if v == "" {
			return nil, &app.InputError{Msg: "not a session"}
		}
		if err := s.app.Logout(ctx, v); err != nil {
			return nil, err
		}
		c := auth.ClearSessionCookie()
		c.Secure = !s.opts.InsecureCookies
		return &logoutOut{SetCookie: *c, Body: ok(ctx, struct{}{}, "").Body}, nil
	})
	reg(s, http.MethodGet, "/me", "me", "The authenticated principal", 200, func(ctx context.Context, _ *struct{}) (*Resp[MeData], error) {
		p := principal(ctx)
		d := MeData{UserID: p.UserID, Kind: string(p.Kind), Scope: p.Scope, TokenProject: p.TokenProject, Roles: map[string]string{}}
		for t, r := range p.Roles {
			d.Roles[fmt.Sprint(t)] = r
		}
		if v, _ := ctx.Value(keySession).(string); v != "" {
			d.CSRFToken = csrfToken(v)
		}
		return ok(ctx, d, ""), nil
	})

	// projects
	reg(s, http.MethodGet, "/projects", "list-projects", "Projects of the caller's teams", 200, func(ctx context.Context, _ *struct{}) (*Resp[[]ProjectView], error) {
		ps, err := s.app.ListProjects(ctx, principal(ctx))
		out := []ProjectView{}
		for _, p := range ps {
			out = append(out, projectView(p))
		}
		return ok(ctx, out, ""), err
	})
	type createProjectIn struct {
		Body struct {
			TeamID int64  `json:"team_id"`
			Name   string `json:"name" minLength:"1"`
		}
	}
	reg(s, http.MethodPost, "/projects", "create-project", "Create a project", 201, func(ctx context.Context, in *createProjectIn) (*Resp[ProjectView], error) {
		p, err := s.app.CreateProject(ctx, principal(ctx), in.Body.TeamID, in.Body.Name)
		return ok(ctx, projectView(p), ""), err
	})
	reg(s, http.MethodGet, "/projects/{id}", "get-project", "Read a project", 200, func(ctx context.Context, in *idPath) (*Resp[ProjectView], error) {
		p, err := s.app.GetProject(ctx, principal(ctx), in.ID)
		return ok(ctx, projectView(p), ""), err
	})

	type patchProjectIn struct {
		ID   int64 `path:"id"`
		Body struct {
			ExpectedVersion int64  `json:"expected_version" minimum:"1"`
			Name            string `json:"name"`
		}
	}
	reg(s, http.MethodPatch, "/projects/{id}", "update-project", "Rename a project with optimistic version checking", 200, func(ctx context.Context, in *patchProjectIn) (*Resp[ProjectView], error) {
		p, err := s.app.UpdateProject(ctx, principal(ctx), in.ID, in.Body.ExpectedVersion, in.Body.Name)
		return ok(ctx, projectView(p), ""), err
	})
	reg(s, http.MethodDelete, "/projects/{id}", "delete-project", "Soft delete a project with no non-terminal changes", 200, func(ctx context.Context, in *idPath) (*Resp[struct{}], error) {
		return ok(ctx, struct{}{}, ""), s.app.DeleteProject(ctx, principal(ctx), in.ID)
	})

	// connections
	reg(s, http.MethodGet, "/projects/{id}/connections", "list-connections", "Environments (DSN masked)", 200, func(ctx context.Context, in *idPath) (*Resp[[]ConnectionView], error) {
		cs, err := s.app.ListConnections(ctx, principal(ctx), in.ID)
		out := []ConnectionView{}
		for _, c := range cs {
			out = append(out, ConnectionView{ID: c.ID, Env: c.Env, Kind: c.Kind, DSN: c.DSNMasked, SystemIdentifier: c.SystemIdentifier})
		}
		return ok(ctx, out, ""), err
	})
	type createConnIn struct {
		ID   int64 `path:"id"`
		Body struct {
			Env              string `json:"env" minLength:"1"`
			Kind             string `json:"kind" enum:"lab_golden,lab_target,other"`
			DSN              string `json:"dsn" minLength:"1" doc:"encrypted at rest; never returned"`
			SystemIdentifier string `json:"system_identifier,omitempty"`
		}
	}
	reg(s, http.MethodPost, "/projects/{id}/connections", "create-connection", "Add an environment (DBA)", 201, func(ctx context.Context, in *createConnIn) (*Resp[ConnectionView], error) {
		c, err := s.app.CreateConnection(ctx, principal(ctx), store.ConnectionInput{ProjectID: in.ID, Env: in.Body.Env, Kind: in.Body.Kind,
			DSN: in.Body.DSN, SystemIdentifier: in.Body.SystemIdentifier})
		return ok(ctx, ConnectionView{ID: c.ID, Env: c.Env, Kind: c.Kind, DSN: c.DSNMasked, SystemIdentifier: c.SystemIdentifier}, ""), err
	})

	// budgets
	reg(s, http.MethodGet, "/projects/{id}/budgets", "list-budgets", "Lock budgets (ms per invariant)", 200, func(ctx context.Context, in *idPath) (*Resp[map[string]int64], error) {
		b, err := s.app.Budgets(ctx, principal(ctx), in.ID)
		return ok(ctx, b, ""), err
	})
	type setBudgetIn struct {
		ID        int64  `path:"id"`
		Invariant string `path:"invariant"`
		Body      struct {
			BudgetMS int `json:"budget_ms" minimum:"1"`
		}
	}
	reg(s, http.MethodPut, "/projects/{id}/budgets/{invariant}", "set-budget", "Set a lock budget (DBA); makes proofs of the project stale", 200,
		func(ctx context.Context, in *setBudgetIn) (*Resp[map[string]int64], error) {
			p := principal(ctx)
			if err := s.app.SetBudget(ctx, p, in.ID, in.Invariant, in.Body.BudgetMS); err != nil {
				return nil, err
			}
			b, err := s.app.Budgets(ctx, p, in.ID)
			return ok(ctx, b, ""), err
		})

	// changes
	reg(s, http.MethodGet, "/projects/{id}/changes", "list-changes", "Change requests of a project", 200, func(ctx context.Context, in *idPath) (*Resp[[]ChangeView], error) {
		cs, err := s.app.ListChanges(ctx, principal(ctx), in.ID)
		out := []ChangeView{}
		for _, c := range cs {
			out = append(out, changeView(c))
		}
		return ok(ctx, out, ""), err
	})
	type createChangeIn struct {
		IdempotencyKey string `header:"Idempotency-Key" maxLength:"200" doc:"Optional retry key scoped to the owner and project route. The same body replays the original 201 change snapshot; a different body returns 409 idempotency_key_reused. The response body, including creation diagnostics, is replayed unchanged."`
		ID             int64  `path:"id"`
		Body           struct {
			ExpectedTransformations []proof.Transformation `json:"expected_transformations,omitempty"`
			Title                   string                 `json:"title,omitempty"`
			Intent                  string                 `json:"intent,omitempty" maxLength:"2000"`
			Files                   []FileBody             `json:"files,omitempty" maxItems:"2" doc:"the V file and optional U file; omit when source is set"`
			Source                  *SourceBody            `json:"source,omitempty" doc:"a migration tool's layout instead of files (manifest and proof v2)"`
		}
	}
	reg(s, http.MethodPost, "/projects/{id}/changes", "create-change", "Propose a change (V and optional U file, or a migration source)", 201, func(ctx context.Context, in *createChangeIn) (*Resp[ChangeView], error) {
		var c store.Change
		var err error
		if b := in.Body; b.Source != nil {
			if len(b.Files) > 0 {
				return nil, &app.InputError{Msg: "send files or source, not both"}
			}
			c, err = s.app.CreateSourceChange(ctx, principal(ctx), in.ID, b.Title, b.Intent, SourceFromBody(*b.Source), in.IdempotencyKey, b.ExpectedTransformations...)
		} else {
			c, err = s.app.CreateChange(ctx, principal(ctx), in.ID, b.Title, b.Intent, toFiles(b.Files), in.IdempotencyKey, b.ExpectedTransformations...)
		}
		out := ok(ctx, changeView(c), fmt.Sprintf("pgairlock lint CR-%d", c.ID))
		if in.IdempotencyKey != "" {
			out.Body.Diagnostics.RequestID = c.CreationRequestID
			out.Body.Diagnostics.DurationMS = 0
		}
		return out, err
	})
	reg(s, http.MethodGet, "/changes/{id}", "get-change", "Read a change request", 200, func(ctx context.Context, in *idPath) (*Resp[ChangeView], error) {
		c, err := s.app.GetChange(ctx, principal(ctx), in.ID)
		return ok(ctx, changeView(c), ""), err
	})
	reg(s, http.MethodGet, "/changes/{id}/files", "get-change-files", "Migration files of a change", 200, func(ctx context.Context, in *idPath) (*Resp[[]FileView], error) {
		fs, err := s.app.ChangeFiles(ctx, principal(ctx), in.ID)
		return ok(ctx, fileViews(fs), ""), err
	})
	reg(s, http.MethodGet, "/changes/{id}/source", "get-change-source", "Migration source of a change (null for a single-file change)", 200, func(ctx context.Context, in *idPath) (*Resp[*SourceView], error) {
		src, err := s.app.ChangeSource(ctx, principal(ctx), in.ID)
		return ok(ctx, sourceView(src), ""), err
	})
	type editIn struct {
		ID   int64 `path:"id"`
		Body struct {
			ExpectedVersion int64       `json:"expected_version" minimum:"1"`
			Files           []FileBody  `json:"files,omitempty" maxItems:"2" doc:"the V file and optional U file of a single-file change"`
			Source          *SourceBody `json:"source,omitempty" doc:"the migration source of a source change"`
		}
	}
	reg(s, http.MethodPut, "/changes/{id}/files", "edit-change", "Replace the files or the migration source (a change with a proof becomes stale)", 200, func(ctx context.Context, in *editIn) (*Resp[ChangeView], error) {
		var c store.Change
		var err error
		if b := in.Body; b.Source != nil {
			if len(b.Files) > 0 {
				return nil, &app.InputError{Msg: "send files or source, not both"}
			}
			c, err = s.app.EditChangeSource(ctx, principal(ctx), in.ID, b.ExpectedVersion, SourceFromBody(*b.Source))
		} else {
			c, err = s.app.EditChange(ctx, principal(ctx), in.ID, b.ExpectedVersion, toFiles(b.Files))
		}
		return ok(ctx, changeView(c), ""), err
	})
	type stepIn struct {
		ID   int64 `path:"id"`
		Body versionBody
	}
	reg(s, http.MethodPost, "/changes/{id}/lint", "lint-change", "Lint a change", 200, func(ctx context.Context, in *stepIn) (*Resp[ChangeView], error) {
		c, findings, err := s.app.Lint(ctx, principal(ctx), in.ID, in.Body.ExpectedVersion)
		v := changeView(c)
		v.Findings = findings
		return ok(ctx, v, fmt.Sprintf("pgairlock rehearse CR-%d", c.ID)), err
	})
	type rehearseIn struct {
		ID           int64  `path:"id"`
		AuthorFamily string `header:"X-Pgairlock-Author-Family" doc:"model family of the agent that authored the change (e.g. anthropic); the adversary model must differ"`
		Body         versionBody
	}
	reg(s, http.MethodPost, "/changes/{id}/rehearse", "rehearse-change", "Rehearse on a clone and record the proof", 200, func(ctx context.Context, in *rehearseIn) (*Resp[ChangeView], error) {
		ctx, err := app.WithAuthorFamily(ctx, in.AuthorFamily)
		if err != nil {
			return nil, err
		}
		c, err := s.app.Rehearse(ctx, principal(ctx), in.ID, in.Body.ExpectedVersion)
		return ok(ctx, changeView(c), ""), err
	})
	reg(s, http.MethodGet, "/changes/{id}/proof", "get-proof", "The current Change Proof", 200, func(ctx context.Context, in *idPath) (*Resp[ProofView], error) {
		p, src, err := s.app.GetProof(ctx, principal(ctx), in.ID)
		return ok(ctx, ProofView{Proof: p, SourceSchemaSHA: src}, ""), err
	})
	decide := func(act policy.Action) func(context.Context, *decisionInput) (*Resp[DecisionView], error) {
		return func(ctx context.Context, in *decisionInput) (*Resp[DecisionView], error) {
			b := in.Body
			res, err := s.app.Decide(ctx, principal(ctx), store.DecisionRequest{Action: act, ChangeID: in.ID, ProofDigest: b.ProofDigest,
				ManifestSHA: b.ManifestSHA, EnvironmentID: b.EnvironmentID, ExpectedFromSchemaSHA: b.ExpectedFromSchemaSHA,
				ExpectedVersion: b.ExpectedVersion, Reason: b.Reason, Comment: b.Comment, IdempotencyKey: in.IdempotencyKey})
			return ok(ctx, DecisionView{ChangeID: res.ChangeID, Status: string(res.Status), Version: res.Version, ApprovalID: res.ApprovalID}, ""), err
		}
	}
	reg(s, http.MethodPost, "/changes/{id}/approve", "approve-change", "Approve a green proof (DBA, not the author)", 200, decide(policy.Approve))
	reg(s, http.MethodPost, "/changes/{id}/approve-with-exception", "approve-change-with-exception",
		"Approve an amber proof with a reason (DBA, not the author); the proof stays amber", 200, decide(policy.ApproveWithException))
	reg(s, http.MethodPost, "/changes/{id}/reject", "reject-change", "Reject a rehearsed change (DBA)", 200, decide(policy.Reject))

	// drafts: title, intent and delete (author or DBA, draft or linted only)
	type patchChangeIn struct {
		ID   int64 `path:"id"`
		Body struct {
			ExpectedTransformations *[]proof.Transformation `json:"expected_transformations,omitempty" doc:"unchanged when absent; empty array clears declarations"`
			ExpectedVersion         int64                   `json:"expected_version" minimum:"1"`
			Title                   *string                 `json:"title,omitempty" doc:"unchanged when absent"`
			Intent                  *string                 `json:"intent,omitempty" maxLength:"2000" doc:"unchanged when absent"`
		}
	}
	reg(s, http.MethodPatch, "/changes/{id}", "update-change", "Edit draft metadata or expected transformations (author or DBA)", 200,
		func(ctx context.Context, in *patchChangeIn) (*Resp[ChangeView], error) {
			c, err := s.app.UpdateChangeMeta(ctx, principal(ctx), in.ID, in.Body.ExpectedVersion, store.ChangeMeta{ExpectedTransformations: in.Body.ExpectedTransformations, Title: in.Body.Title, Intent: in.Body.Intent})
			return ok(ctx, changeView(c), ""), err
		})
	type deleteChangeIn struct {
		ID              int64 `path:"id"`
		ExpectedVersion int64 `query:"expected_version" minimum:"1" required:"true"`
	}
	reg(s, http.MethodDelete, "/changes/{id}", "delete-change", "Delete a draft (author or DBA; draft or linted only)", 200,
		func(ctx context.Context, in *deleteChangeIn) (*Resp[struct{}], error) {
			return ok(ctx, struct{}{}, ""), s.app.DeleteChange(ctx, principal(ctx), in.ID, in.ExpectedVersion)
		})

	// connection update and delete (DBA); the DSN is never returned
	type patchConnIn struct {
		ID   int64 `path:"id"`
		Body struct {
			Env              *string `json:"env,omitempty" minLength:"1"`
			DSN              *string `json:"dsn,omitempty" minLength:"1" doc:"encrypted at rest; never returned"`
			SystemIdentifier *string `json:"system_identifier,omitempty" doc:"empty clears it"`
		}
	}
	reg(s, http.MethodPatch, "/connections/{id}", "update-connection", "Change an environment (DBA); a new DSN revokes its live approvals", 200,
		func(ctx context.Context, in *patchConnIn) (*Resp[ConnectionUpdateView], error) {
			c, revoked, err := s.app.UpdateConnection(ctx, principal(ctx), in.ID, store.ConnectionPatch{Env: in.Body.Env, DSN: in.Body.DSN,
				SystemIdentifier: in.Body.SystemIdentifier})
			return ok(ctx, ConnectionUpdateView{ConnectionView: ConnectionView{ID: c.ID, Env: c.Env, Kind: c.Kind, DSN: c.DSNMasked,
				SystemIdentifier: c.SystemIdentifier}, RevokedApprovals: revoked}, ""), err
		})
	reg(s, http.MethodDelete, "/connections/{id}", "delete-connection", "Remove an environment no approval points at (DBA)", 200,
		func(ctx context.Context, in *idPath) (*Resp[struct{}], error) {
			return ok(ctx, struct{}{}, ""), s.app.DeleteConnection(ctx, principal(ctx), in.ID)
		})

	type budgetPath struct {
		ID        int64  `path:"id"`
		Invariant string `path:"invariant"`
	}
	reg(s, http.MethodDelete, "/projects/{id}/budgets/{invariant}", "delete-budget", "Remove a lock budget (DBA); makes proofs of the project stale", 200,
		func(ctx context.Context, in *budgetPath) (*Resp[map[string]int64], error) {
			p := principal(ctx)
			if err := s.app.DeleteBudget(ctx, p, in.ID, in.Invariant); err != nil {
				return nil, err
			}
			b, err := s.app.Budgets(ctx, p, in.ID)
			return ok(ctx, b, ""), err
		})

	// tokens and audit
	type createTokenIn struct {
		ID   int64 `path:"id"`
		Body struct {
			Scope          string `json:"scope" enum:"human,agent:propose"`
			Name           string `json:"name,omitempty"`
			ExpiresInHours int    `json:"expires_in_hours" minimum:"1" maximum:"2160"`
		}
	}
	reg(s, http.MethodPost, "/projects/{id}/tokens", "create-token", "Create an API token owned by the caller", 201, func(ctx context.Context, in *createTokenIn) (*Resp[TokenData], error) {
		exp := time.Now().Add(time.Duration(in.Body.ExpiresInHours) * time.Hour)
		t, value, err := s.app.CreateToken(ctx, principal(ctx), in.ID, in.Body.Scope, in.Body.Name, exp)
		return ok(ctx, TokenData{ID: t.ID, Scope: t.Scope, ProjectID: t.ProjectID, ExpiresAt: t.ExpiresAt, Token: value}, ""), err
	})
	reg(s, http.MethodDelete, "/tokens/{id}", "revoke-token", "Revoke a token (owner, or a DBA of the team)", 200, func(ctx context.Context, in *idPath) (*Resp[struct{}], error) {
		return ok(ctx, struct{}{}, ""), s.app.RevokeToken(ctx, principal(ctx), in.ID)
	})
	reg(s, http.MethodGet, "/projects/{id}/audit", "list-audit", "Audit log of a project (DBA)", 200, func(ctx context.Context, in *idPath) (*Resp[[]AuditView], error) {
		es, err := s.app.Audit(ctx, principal(ctx), in.ID)
		out := []AuditView{}
		for _, e := range es {
			out = append(out, AuditView{At: e.At, ActorKind: e.ActorKind, ActorUser: e.ActorUser, ActorToken: e.ActorToken, Action: e.Action,
				ChangeID: e.ChangeID, Before: e.BeforeStatus, After: e.AfterStatus, Result: e.Result, ErrorCode: e.ErrorCode, Reason: e.Reason})
		}
		return ok(ctx, out, ""), err
	})
}
