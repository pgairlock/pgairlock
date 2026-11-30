package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/pgairlock/pgairlock/internal/policy"
	"github.com/pgairlock/pgairlock/pkg/proof"
)

// ErrDuplicateEnv is an environment name already used in the project.
var ErrDuplicateEnv = errors.New("store: an environment with this name already exists in the project")

func duplicateEnv(err error) error {
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.Code == "23505" {
		return ErrDuplicateEnv
	}
	return err
}

// ChangeMeta edits draft metadata and declarations; nil fields are unchanged.
type ChangeMeta struct {
	ExpectedTransformations *[]proof.Transformation
	Title                   *string
	Intent                  *string
}

// draftWrite locks the project row (shared) and the change row, checks the
// version (proof_changed) and the drafts-only rule, runs fn, bumps the version
// and writes the audit row. Lock order: project, then change (approval spec).
// A change that ever had a proof is not a draft, whatever its status.
func (s *Store) draftWrite(ctx context.Context, a Actor, crID, expectedVersion int64, action string, allowed func(policy.Status, bool) error,
	fn func(tx pgx.Tx, c Change) error) (Change, error) {
	var out Change
	var refusal error
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		if _, err := lockProjectOf(ctx, tx, crID); err != nil {
			return err
		}
		c, err := getChange(ctx, tx, crID, true)
		if err != nil {
			return err
		}
		deny := func(err error) error {
			refusal = err
			return audit(ctx, tx, a, AuditEntry{Action: action, ResourceKind: "change", ResourceID: id(crID), ProjectID: &c.ProjectID, TeamID: &c.TeamID, ChangeID: &crID, BeforeStatus: string(c.Status), Result: "denied", ErrorCode: err.(*policy.Error).Code})
		}
		role, visible, err := actorRole(ctx, tx, a, c.ProjectID, c.TeamID)
		if err != nil {
			return err
		}
		if err := policy.CheckDraftActor(visible, a.Kind == ActorToken && a.Agent, c.AuthorOwner == a.UserID, role == RoleDBA, action == "change.delete"); err != nil {
			return deny(err)
		}
		if c.Version != expectedVersion {
			return deny(policy.Refuse(policy.CodeProofChanged))
		}
		var hadProof bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM proofs WHERE cr_id = $1)`, crID).Scan(&hadProof); err != nil {
			return err
		}
		if err := allowed(c.Status, hadProof); err != nil {
			return deny(err)
		}
		if err := fn(tx, c); err != nil {
			return err
		}
		out = c
		out.Version++
		return audit(ctx, tx, a, AuditEntry{Action: action, ResourceKind: "change", ResourceID: id(crID), ProjectID: &c.ProjectID,
			TeamID: &c.TeamID, ChangeID: &crID, BeforeStatus: string(c.Status), AfterStatus: string(c.Status)})
	})
	if err == nil {
		err = refusal
	}
	return out, err
}

// UpdateChangeMeta edits draft metadata and declarations. Drafts have never had a proof.
func (s *Store) UpdateChangeMeta(ctx context.Context, a Actor, crID, expectedVersion int64, m ChangeMeta) (Change, error) {
	if m.ExpectedTransformations != nil {
		if err := proof.ValidateTransformations(*m.ExpectedTransformations); err != nil {
			return Change{}, err
		}
	}
	var updated Change
	_, err := s.draftWrite(ctx, a, crID, expectedVersion, "change.update", policy.CanEditMetadata, func(tx pgx.Tx, c Change) error {
		if m.Intent != nil {
			if err := policy.ValidateIntent(*m.Intent); err != nil {
				return err
			}
		}
		tag, err := tx.Exec(ctx, `UPDATE change_requests SET title = coalesce($2, title), intent = coalesce($3, intent),
			expected_transformations = coalesce($5, expected_transformations),
			version = version + 1, updated_at = now() WHERE id = $1 AND version = $4`, crID, m.Title, m.Intent, c.Version, m.ExpectedTransformations)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return policy.Refuse(policy.CodeProofChanged)
		}
		updated, err = getChange(ctx, tx, crID, false)
		return err
	})
	return updated, err
}

// DeleteChange soft-deletes a draft (draft or linted). Afterwards every read answers not found.
func (s *Store) DeleteChange(ctx context.Context, a Actor, crID, expectedVersion int64) error {
	_, err := s.draftWrite(ctx, a, crID, expectedVersion, "change.delete", policy.CanDeleteDraft, func(tx pgx.Tx, c Change) error {
		tag, err := tx.Exec(ctx, `UPDATE change_requests SET deleted_at = now(), version = version + 1, updated_at = now()
			WHERE id = $1 AND version = $2 AND deleted_at IS NULL`, crID, c.Version)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return policy.Refuse(policy.CodeProofChanged)
		}
		return nil
	})
	return err
}

// GetConnection reads a connection (masked DSN) and its project's team.
func (s *Store) GetConnection(ctx context.Context, connID int64) (Connection, int64, error) {
	var c Connection
	var teamID int64
	err := s.pool.QueryRow(ctx, `SELECT c.id, c.project_id, c.env, c.kind, c.dsn_masked, coalesce(c.system_identifier,''), p.team_id
		FROM connections c JOIN projects p ON p.id = c.project_id WHERE c.id = $1 AND p.deleted_at IS NULL`, connID).
		Scan(&c.ID, &c.ProjectID, &c.Env, &c.Kind, &c.DSNMasked, &c.SystemIdentifier, &teamID)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, 0, ErrNotFound
	}
	return c, teamID, err
}

// ConnectionPatch changes an environment; nil fields are unchanged. The DSN is
// sealed and never returned.
type ConnectionPatch struct {
	Env              *string
	DSN              *string
	SystemIdentifier *string
}

// UpdateConnection applies p and returns how many approvals it revoked. A new
// DSN revokes every live (not yet executed) approval bound to the environment:
// the change goes stale through the CAS stale write and each revoked approval
// gets an approval.revoke audit row. A name or system identifier edit alone
// revokes nothing; approvals keep the system identifier they recorded.
func (s *Store) UpdateConnection(ctx context.Context, a Actor, connID int64, p ConnectionPatch) (Connection, int, error) {
	var sealed []byte
	var masked *string
	if p.DSN != nil {
		if s.opts.Sealer == nil {
			return Connection{}, 0, errors.New("store: no sealer configured for connection secrets")
		}
		var err error
		if sealed, err = s.opts.Sealer.Seal([]byte(*p.DSN)); err != nil {
			return Connection{}, 0, err
		}
		m := MaskDSN(*p.DSN)
		masked = &m
	}
	var out Connection
	revoked := 0
	err := s.connectionWrite(ctx, a, connID, "connection.update", func(tx pgx.Tx) error {
		// Lock order: project row (FOR UPDATE, as an input mutation; decisions hold it FOR SHARE), then change rows.
		var projectID, teamID int64
		err := tx.QueryRow(ctx, `SELECT p.id, p.team_id FROM projects p WHERE p.id = (SELECT project_id FROM connections WHERE id = $1)
			FOR UPDATE OF p`, connID).Scan(&projectID, &teamID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		dsnChanged := false
		if p.DSN != nil {
			var old []byte
			if err := tx.QueryRow(ctx, `SELECT dsn_enc FROM connections WHERE id=$1`, connID).Scan(&old); err != nil {
				return err
			}
			plain, err := s.opts.Sealer.Open(old)
			if err != nil {
				return err
			}
			dsnChanged = string(plain) != *p.DSN
		}
		err = tx.QueryRow(ctx, `UPDATE connections c SET dsn_revision=c.dsn_revision+CASE WHEN $6 THEN 1 ELSE 0 END, env = coalesce($2, c.env), dsn_enc = coalesce($3, c.dsn_enc),
			dsn_masked = coalesce($4, c.dsn_masked), system_identifier = CASE WHEN $5::text IS NULL THEN c.system_identifier
			ELSE nullif($5::text, '') END WHERE c.id = $1
			RETURNING c.id, c.env, c.kind, c.dsn_masked, coalesce(c.system_identifier,'')`,
			connID, p.Env, sealed, masked, p.SystemIdentifier, dsnChanged).
			Scan(&out.ID, &out.Env, &out.Kind, &out.DSNMasked, &out.SystemIdentifier)
		if err != nil {
			return duplicateEnv(err)
		}
		out.ProjectID = projectID
		if err := audit(ctx, tx, a, AuditEntry{Action: "connection.update", ResourceKind: "connection", ResourceID: id(connID),
			ProjectID: &projectID, TeamID: &teamID}); err != nil {
			return err
		}
		if !policy.ConnectionEditRevokesApprovals(p.Env != nil, dsnChanged, p.SystemIdentifier != nil) {
			return nil
		}
		revoked, err = revokeApprovalsOn(ctx, tx, a, connID, projectID, teamID)
		return err
	})
	return out, revoked, err
}

type liveApproval struct{ id, crID int64 }

// revokeApprovalsOn supersedes the live approvals bound to an environment: each
// change goes stale through the CAS stale write (which supersedes its approvals
// and marks its proofs stale), with one approval.revoke audit row per approval.
func revokeApprovalsOn(ctx context.Context, tx pgx.Tx, a Actor, connID, projectID, teamID int64) (int, error) {
	rows, err := tx.Query(ctx, `SELECT a.id, a.cr_id FROM approvals a WHERE a.environment_id = $1 AND a.superseded_at IS NULL
		AND a.decision IN ('approved', 'approved_with_exception') ORDER BY a.cr_id, a.id`, connID)
	if err != nil {
		return 0, err
	}
	live, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (liveApproval, error) {
		var l liveApproval
		return l, r.Scan(&l.id, &l.crID)
	})
	if err != nil {
		return 0, err
	}
	revoked := 0
	staled := map[int64]policy.Status{}
	for _, l := range live {
		before, done := staled[l.crID]
		if !done {
			c, err := getChange(ctx, tx, l.crID, true)
			if err != nil {
				return revoked, err
			}
			if !policy.ApprovalRevocable(c.Status) {
				continue // executed (deployed) or already left the approved state
			}
			won, err := markStale(ctx, tx, c)
			if err != nil {
				return revoked, err
			}
			if !won {
				return revoked, policy.Refuse(policy.CodeProofChanged)
			}
			before = c.Status
			staled[l.crID] = before
		}
		crID := l.crID
		if err := audit(ctx, tx, Actor{Kind: ActorSystem, Name: "system", RequestID: a.RequestID}, AuditEntry{Action: "approval.revoke", ResourceKind: "approval", ResourceID: id(l.id), ProjectID: &projectID,
			TeamID: &teamID, ChangeID: &crID, BeforeStatus: string(before), AfterStatus: string(policy.Stale),
			Reason: "connection_dsn_changed"}); err != nil {
			return revoked, err
		}
		revoked++
	}
	return revoked, nil
}

// DeleteConnection removes an environment no approval points at
// (approvals are never deleted): otherwise connection_in_use.
func (s *Store) DeleteConnection(ctx context.Context, a Actor, connID int64) error {
	return s.connectionWrite(ctx, a, connID, "connection.delete", func(tx pgx.Tx) error {
		var projectID, teamID int64
		err := tx.QueryRow(ctx, `SELECT c.project_id, p.team_id FROM connections c JOIN projects p ON p.id = c.project_id
			WHERE c.id = $1 FOR UPDATE OF c`, connID).Scan(&projectID, &teamID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		var used bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM approvals WHERE environment_id = $1)`, connID).Scan(&used); err != nil {
			return err
		}
		if used {
			return policy.Refuse(policy.CodeConnectionInUse)
		}
		if _, err := tx.Exec(ctx, `DELETE FROM connections WHERE id = $1`, connID); err != nil {
			return err
		}
		return audit(ctx, tx, a, AuditEntry{Action: "connection.delete", ResourceKind: "connection", ResourceID: id(connID),
			ProjectID: &projectID, TeamID: &teamID})
	})
}

// DeleteBudget removes a lock budget: a manifest-input mutation like SetBudget
// (inputs_rev + 1, the project's proofs stale through the same CAS stale write).
func (s *Store) DeleteBudget(ctx context.Context, a Actor, projectID int64, invariant string) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		return s.mutateInputs(ctx, tx, a, projectID, "budget.delete", func() error {
			tag, err := tx.Exec(ctx, `DELETE FROM lock_budgets WHERE project_id = $1 AND invariant = $2`, projectID, invariant)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 {
				return ErrNotFound
			}
			return nil
		})
	})
}

// ErrDuplicateProject is a project name already used in the team.
var ErrDuplicateProject = errors.New("store: a project with this name already exists in the team")

func duplicateProject(err error) error {
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.Code == "23505" && pe.ConstraintName == "projects_team_id_name_key" {
		return ErrDuplicateProject
	}
	return err
}

// UpdateProject renames a project using a compare-and-set and audits the winner.
func (s *Store) UpdateProject(ctx context.Context, a Actor, projectID, expectedVersion int64, name string) (Project, error) {
	var p Project
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `UPDATE projects SET name=$3, version=version+1
   WHERE id=$1 AND version=$2 AND deleted_at IS NULL
   RETURNING id, team_id, name, inputs_rev, version`, projectID, expectedVersion, name).
			Scan(&p.ID, &p.TeamID, &p.Name, &p.InputsRev, &p.Version)
		if errors.Is(err, pgx.ErrNoRows) {
			return policy.Refuse(policy.CodeProofChanged)
		}
		if err != nil {
			return duplicateProject(err)
		}
		return audit(ctx, tx, a, AuditEntry{Action: "project.update", ResourceKind: "project", ResourceID: id(p.ID), ProjectID: &p.ID, TeamID: &p.TeamID})
	})
	return p, err
}

// DeleteProject retains history and refuses projects with live, non-terminal changes.
func (s *Store) DeleteProject(ctx context.Context, a Actor, projectID int64) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		var teamID int64
		err := tx.QueryRow(ctx, `SELECT team_id FROM projects WHERE id=$1 AND deleted_at IS NULL FOR UPDATE`, projectID).Scan(&teamID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		var active bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM change_requests WHERE project_id=$1 AND deleted_at IS NULL AND status NOT IN ('rejected','deployed'))`, projectID).Scan(&active); err != nil {
			return err
		}
		if active {
			return policy.Refuse(policy.CodeInvalidTransition)
		}
		if _, err := tx.Exec(ctx, `UPDATE projects SET deleted_at=now(), version=version+1 WHERE id=$1`, projectID); err != nil {
			return err
		}
		return audit(ctx, tx, a, AuditEntry{Action: "project.delete", ResourceKind: "project", ResourceID: id(projectID), ProjectID: &projectID, TeamID: &teamID})
	})
}

// actorRole reads current membership and token project scope inside the write transaction.
func actorRole(ctx context.Context, q Querier, a Actor, projectID, teamID int64) (string, bool, error) {
	var role string
	if a.Kind != ActorUser && a.Kind != ActorToken {
		return "", false, nil
	}
	err := q.QueryRow(ctx, `SELECT m.role FROM memberships m JOIN users u ON u.id=m.user_id WHERE m.user_id=$1 AND m.team_id=$2 AND u.disabled_at IS NULL`, a.UserID, teamID).Scan(&role)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	return role, role != "" && (a.Kind != ActorToken || a.TokenProject == projectID), err
}

// connectionWrite authorizes under the project lock and commits policy refusal audits.
func (s *Store) connectionWrite(ctx context.Context, a Actor, connID int64, action string, fn func(pgx.Tx) error) error {
	var refusal error
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		var projectID, teamID int64
		err := tx.QueryRow(ctx, `SELECT p.id,p.team_id FROM projects p WHERE p.id=(SELECT project_id FROM connections WHERE id=$1) AND p.deleted_at IS NULL FOR UPDATE OF p`, connID).Scan(&projectID, &teamID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		role, visible, err := actorRole(ctx, tx, a, projectID, teamID)
		if err != nil {
			return err
		}
		refusal = policy.CheckConnectionActor(visible, a.Kind == ActorToken && a.Agent, role == RoleDBA)
		if refusal == nil {
			refusal = fn(tx)
		}
		if refusal == nil {
			return nil
		}
		var pe *policy.Error
		if !errors.As(refusal, &pe) {
			return refusal
		}
		return audit(ctx, tx, a, AuditEntry{Action: action, ResourceKind: "connection", ResourceID: id(connID), ProjectID: &projectID, TeamID: &teamID, Result: "denied", ErrorCode: pe.Code})
	})
	if err != nil {
		return err
	}
	return refusal
}
