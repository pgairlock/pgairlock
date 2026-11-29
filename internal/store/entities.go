package store

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	RoleDeveloper = "developer"
	RoleDBA       = "dba"

	KindLabGolden = "lab_golden"
	KindLabTarget = "lab_target"
	KindOther     = "other"

	ScopeHuman        = "human"
	ScopeAgentPropose = "agent:propose"
)

type Team struct {
	ID   int64
	Name string
}

type User struct {
	ID           int64
	Email        string
	PasswordHash string
	DisabledAt   *time.Time
}

type Project struct {
	ID        int64
	TeamID    int64
	Name      string
	InputsRev int64
	Version   int64
}

// Connection is an environment of a project. Reads never return the DSN.
type Connection struct {
	ID               int64
	ProjectID        int64
	Env              string
	Kind             string
	DSNMasked        string
	SystemIdentifier string
}

type ConnectionInput struct {
	ProjectID        int64
	Env, Kind, DSN   string
	SystemIdentifier string
}

type Token struct {
	ID        int64
	OwnerID   int64
	ProjectID int64
	Scope     string
	Name      string
	ExpiresAt time.Time
	RevokedAt *time.Time
}

type TokenInput struct {
	OwnerID, ProjectID int64
	Scope, Name        string
	Hash               []byte // SHA-256 of the token value; the value is never stored
	ExpiresAt          time.Time
}

// AuditEntry mirrors audit_log. It never holds DSNs, secrets or token values.
type AuditEntry struct {
	ID           int64
	At           time.Time
	ActorUser    *int64
	ActorToken   *int64
	ActorKind    string
	ActorName    string
	Action       string
	ResourceKind string
	ResourceID   string
	ProjectID    *int64
	TeamID       *int64
	ChangeID     *int64
	BeforeStatus string
	AfterStatus  string
	ProofDigest  string
	Reason       string
	Result       string
	ErrorCode    string
	RequestID    string
}

func emptyNil(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// audit appends one entry. actor fills the actor columns.
func audit(ctx context.Context, q Querier, a Actor, e AuditEntry) error {
	if e.Result == "" {
		e.Result = "allowed"
	}
	var user, token *int64
	switch a.Kind {
	case ActorUser:
		user = nullable(a.UserID)
	case ActorToken:
		user, token = nullable(a.UserID), nullable(a.TokenID)
	}
	_, err := q.Exec(ctx, `INSERT INTO audit_log (actor_user, actor_token, actor_kind, actor_name, action, resource_kind,
		resource_id, project_id, team_id, cr_id, before_status, after_status, proof_digest, reason, result, error_code, request_id)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17)`,
		user, token, string(a.Kind), a.Name, e.Action, e.ResourceKind, e.ResourceID, e.ProjectID, e.TeamID, e.ChangeID,
		emptyNil(e.BeforeStatus), emptyNil(e.AfterStatus), emptyNil(e.ProofDigest), emptyNil(e.Reason), e.Result,
		emptyNil(e.ErrorCode), emptyNil(a.RequestID))
	return err
}

// Audit reads audit entries, oldest first.
func (s *Store) Audit(ctx context.Context, f AuditFilter) ([]AuditEntry, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, at, actor_user, actor_token, actor_kind, actor_name, action, resource_kind,
		resource_id, project_id, team_id, cr_id, coalesce(before_status,''), coalesce(after_status,''),
		coalesce(proof_digest,''), coalesce(reason,''), result, coalesce(error_code,''), coalesce(request_id,'')
		FROM audit_log WHERE ($1::bigint = 0 OR cr_id = $1) AND ($2::bigint = 0 OR project_id = $2) ORDER BY id`,
		f.ChangeID, f.ProjectID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (AuditEntry, error) {
		var e AuditEntry
		err := r.Scan(&e.ID, &e.At, &e.ActorUser, &e.ActorToken, &e.ActorKind, &e.ActorName, &e.Action, &e.ResourceKind,
			&e.ResourceID, &e.ProjectID, &e.TeamID, &e.ChangeID, &e.BeforeStatus, &e.AfterStatus, &e.ProofDigest,
			&e.Reason, &e.Result, &e.ErrorCode, &e.RequestID)
		return e, err
	})
}

// AuditFilter selects audit entries; zero fields match everything.
type AuditFilter struct {
	ChangeID  int64
	ProjectID int64
}

// RecordAudit appends an entry, e.g. for a request refused before reaching the store.
func (s *Store) RecordAudit(ctx context.Context, a Actor, e AuditEntry) error {
	return audit(ctx, s.pool, a, e)
}

func id(n int64) string { return strconv.FormatInt(n, 10) }

func (s *Store) CreateTeam(ctx context.Context, a Actor, name string) (Team, error) {
	t := Team{Name: name}
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `INSERT INTO teams (name) VALUES ($1) RETURNING id`, name).Scan(&t.ID); err != nil {
			return err
		}
		return audit(ctx, tx, a, AuditEntry{Action: "team.create", ResourceKind: "team", ResourceID: id(t.ID), TeamID: &t.ID})
	})
	return t, err
}

func (s *Store) TeamByName(ctx context.Context, name string) (Team, error) {
	t := Team{Name: name}
	err := s.pool.QueryRow(ctx, `SELECT id FROM teams WHERE name = $1`, name).Scan(&t.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return t, ErrNotFound
	}
	return t, err
}

func (s *Store) CreateUser(ctx context.Context, a Actor, email, passwordHash string) (User, error) {
	u := User{Email: email, PasswordHash: passwordHash}
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `INSERT INTO users (email, password_hash) VALUES ($1, $2) RETURNING id`,
			email, passwordHash).Scan(&u.ID); err != nil {
			return err
		}
		return audit(ctx, tx, a, AuditEntry{Action: "user.create", ResourceKind: "user", ResourceID: id(u.ID)})
	})
	return u, err
}

func (s *Store) UserByEmail(ctx context.Context, email string) (User, error) {
	u := User{Email: email}
	err := s.pool.QueryRow(ctx, `SELECT id, password_hash, disabled_at FROM users WHERE email = $1`, email).
		Scan(&u.ID, &u.PasswordHash, &u.DisabledAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return u, ErrNotFound
	}
	return u, err
}

// AddMember grants role in team (replacing an existing role).
func (s *Store) AddMember(ctx context.Context, a Actor, userID, teamID int64, role string) error {
	if role != RoleDeveloper && role != RoleDBA {
		return fmt.Errorf("store: role must be %s or %s", RoleDeveloper, RoleDBA)
	}
	return s.inTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO memberships (user_id, team_id, role) VALUES ($1, $2, $3)
			ON CONFLICT (user_id, team_id) DO UPDATE SET role = EXCLUDED.role`, userID, teamID, role); err != nil {
			return err
		}
		return audit(ctx, tx, a, AuditEntry{Action: "member.add", ResourceKind: "membership",
			ResourceID: fmt.Sprintf("%d/%d:%s", userID, teamID, role), TeamID: &teamID})
	})
}

// RemoveMember revokes the user's role in team. Roles are read per request, so
// this takes effect on the next request.
func (s *Store) RemoveMember(ctx context.Context, a Actor, userID, teamID int64) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM memberships WHERE user_id = $1 AND team_id = $2`, userID, teamID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return audit(ctx, tx, a, AuditEntry{Action: "member.remove", ResourceKind: "membership",
			ResourceID: fmt.Sprintf("%d/%d", userID, teamID), TeamID: &teamID})
	})
}

// Roles returns the user's role per team id, excluding disabled users.
func (s *Store) Roles(ctx context.Context, userID int64) (map[int64]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT m.team_id, m.role FROM memberships m JOIN users u ON u.id = m.user_id
		WHERE m.user_id = $1 AND u.disabled_at IS NULL`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]string{}
	for rows.Next() {
		var t int64
		var r string
		if err := rows.Scan(&t, &r); err != nil {
			return nil, err
		}
		out[t] = r
	}
	return out, rows.Err()
}

func (s *Store) CreateProject(ctx context.Context, a Actor, teamID int64, name string) (Project, error) {
	p := Project{TeamID: teamID, Name: name}
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `INSERT INTO projects (team_id, name) VALUES ($1, $2) RETURNING id, inputs_rev, version`, teamID, name).
			Scan(&p.ID, &p.InputsRev, &p.Version); err != nil {
			return err
		}
		return audit(ctx, tx, a, AuditEntry{Action: "project.create", ResourceKind: "project", ResourceID: id(p.ID),
			ProjectID: &p.ID, TeamID: &teamID})
	})
	return p, duplicateProject(err)
}

func (s *Store) GetProject(ctx context.Context, projectID int64) (Project, error) {
	p := Project{ID: projectID}
	err := s.pool.QueryRow(ctx, `SELECT team_id, name, inputs_rev, version FROM projects WHERE id = $1 AND deleted_at IS NULL`, projectID).
		Scan(&p.TeamID, &p.Name, &p.InputsRev, &p.Version)
	if errors.Is(err, pgx.ErrNoRows) {
		return p, ErrNotFound
	}
	return p, err
}

func (s *Store) CreateConnection(ctx context.Context, a Actor, in ConnectionInput) (Connection, error) {
	if s.opts.Sealer == nil {
		return Connection{}, errors.New("store: no sealer configured for connection secrets")
	}
	sealed, err := s.opts.Sealer.Seal([]byte(in.DSN))
	if err != nil {
		return Connection{}, err
	}
	c := Connection{ProjectID: in.ProjectID, Env: in.Env, Kind: in.Kind, DSNMasked: MaskDSN(in.DSN), SystemIdentifier: in.SystemIdentifier}
	err = s.inTx(ctx, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `INSERT INTO connections (project_id, env, kind, dsn_enc, dsn_masked, system_identifier)
			VALUES ($1,$2,$3,$4,$5,$6) RETURNING id`, in.ProjectID, in.Env, in.Kind, sealed, c.DSNMasked,
			emptyNil(in.SystemIdentifier)).Scan(&c.ID); err != nil {
			return duplicateEnv(err)
		}
		return audit(ctx, tx, a, AuditEntry{Action: "connection.create", ResourceKind: "connection", ResourceID: id(c.ID),
			ProjectID: &in.ProjectID})
	})
	return c, err
}

// ListConnections returns a project's connections with masked DSNs.
func (s *Store) ListConnections(ctx context.Context, projectID int64) ([]Connection, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, project_id, env, kind, dsn_masked, coalesce(system_identifier,'')
		FROM connections WHERE project_id = $1 ORDER BY id`, projectID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Connection, error) {
		var c Connection
		err := r.Scan(&c.ID, &c.ProjectID, &c.Env, &c.Kind, &c.DSNMasked, &c.SystemIdentifier)
		return c, err
	})
}

// ConnectionDSN decrypts a DSN for the engine. Never return it to a client.
func (s *Store) ConnectionDSN(ctx context.Context, connID int64) (string, error) {
	var sealed []byte
	if err := s.pool.QueryRow(ctx, `SELECT dsn_enc FROM connections WHERE id = $1`, connID).Scan(&sealed); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", ErrNotFound
		}
		return "", err
	}
	if s.opts.Sealer == nil {
		return "", errors.New("store: no sealer configured")
	}
	b, err := s.opts.Sealer.Open(sealed)
	return string(b), err
}

func (s *Store) CreateToken(ctx context.Context, a Actor, in TokenInput) (Token, error) {
	if in.Scope != ScopeHuman && in.Scope != ScopeAgentPropose {
		return Token{}, fmt.Errorf("store: scope must be %s or %s", ScopeHuman, ScopeAgentPropose)
	}
	if in.ExpiresAt.IsZero() {
		return Token{}, errors.New("store: token expiry is required")
	}
	t := Token{OwnerID: in.OwnerID, ProjectID: in.ProjectID, Scope: in.Scope, Name: in.Name, ExpiresAt: in.ExpiresAt}
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `INSERT INTO api_tokens (owner_id, project_id, scope, name, token_hash, expires_at)
			VALUES ($1,$2,$3,$4,$5,$6) RETURNING id`, in.OwnerID, in.ProjectID, in.Scope, in.Name, in.Hash, in.ExpiresAt).
			Scan(&t.ID); err != nil {
			return err
		}
		return audit(ctx, tx, a, AuditEntry{Action: "token.create", ResourceKind: "token", ResourceID: id(t.ID),
			ProjectID: &in.ProjectID, Reason: in.Scope})
	})
	return t, err
}

// TokenByHash returns a token by its hash, whether or not it is expired or revoked.
func (s *Store) TokenByHash(ctx context.Context, hash []byte) (Token, error) {
	var t Token
	err := s.pool.QueryRow(ctx, `SELECT id, owner_id, project_id, scope, name, expires_at, revoked_at
		FROM api_tokens WHERE token_hash = $1`, hash).Scan(&t.ID, &t.OwnerID, &t.ProjectID, &t.Scope, &t.Name, &t.ExpiresAt, &t.RevokedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return t, ErrNotFound
	}
	return t, err
}

// SetBudget sets a lock budget: a manifest-input mutation (approval spec).
func (s *Store) SetBudget(ctx context.Context, a Actor, projectID int64, invariant string, ms int) error {
	return s.inTx(ctx, func(tx pgx.Tx) error { return s.SetBudgetTx(ctx, tx, a, projectID, invariant, ms) })
}

// SetBudgetTx is SetBudget inside the caller's transaction.
func (s *Store) SetBudgetTx(ctx context.Context, tx pgx.Tx, a Actor, projectID int64, invariant string, ms int) error {
	return s.mutateInputs(ctx, tx, a, projectID, "budget.set", func() error {
		_, err := tx.Exec(ctx, `INSERT INTO lock_budgets (project_id, invariant, budget_ms) VALUES ($1,$2,$3)
			ON CONFLICT (project_id, invariant) DO UPDATE SET budget_ms = EXCLUDED.budget_ms, updated_at = now()`,
			projectID, invariant, ms)
		return err
	})
}

// Budgets returns the project's lock budgets by invariant id.
func budgets(ctx context.Context, q Querier, projectID int64) (map[string]int64, error) {
	rows, err := q.Query(ctx, `SELECT invariant, budget_ms FROM lock_budgets WHERE project_id = $1`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var k string
		var v int64
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, rows.Err()
}

// ProjectByName finds a project of a team by name.
func (s *Store) ProjectByName(ctx context.Context, teamID int64, name string) (Project, error) {
	p := Project{TeamID: teamID, Name: name}
	err := s.pool.QueryRow(ctx, `SELECT id, inputs_rev, version FROM projects WHERE team_id = $1 AND name = $2 AND deleted_at IS NULL`, teamID, name).
		Scan(&p.ID, &p.InputsRev, &p.Version)
	if errors.Is(err, pgx.ErrNoRows) {
		return p, ErrNotFound
	}
	return p, err
}

// ListTeams returns all teams by name.
func (s *Store) ListTeams(ctx context.Context) ([]Team, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, name FROM teams ORDER BY name`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Team])
}
