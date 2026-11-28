package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/pgairlock/pgairlock/internal/policy"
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

// ChangeMeta is a title and intent edit; nil fields are unchanged.
type ChangeMeta struct {
	Title  *string
	Intent *string
}

// draftWrite locks the project row (shared) and the change row, checks the
// version (proof_changed) and the drafts-only rule, runs fn, bumps the version
// and writes the audit row. Lock order: project, then change (approval spec).
func (s *Store) draftWrite(ctx context.Context, a Actor, crID, expectedVersion int64, action string, allowed func(policy.Status) error,
	fn func(tx pgx.Tx, c Change) error) (Change, error) {
	var out Change
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		if _, err := lockProjectOf(ctx, tx, crID); err != nil {
			return err
		}
		c, err := getChange(ctx, tx, crID, true)
		if err != nil {
			return err
		}
		if c.Version != expectedVersion {
			return policy.Refuse(policy.CodeProofChanged)
		}
		if err := allowed(c.Status); err != nil {
			return err
		}
		if err := fn(tx, c); err != nil {
			return err
		}
		out = c
		out.Version++
		return audit(ctx, tx, a, AuditEntry{Action: action, ResourceKind: "change", ResourceID: id(crID), ProjectID: &c.ProjectID,
			TeamID: &c.TeamID, ChangeID: &crID, BeforeStatus: string(c.Status), AfterStatus: string(c.Status)})
	})
	return out, err
}

// UpdateChangeMeta edits the title and intent of a draft. They are not manifest
// inputs: the status is unchanged and no proof is affected.
func (s *Store) UpdateChangeMeta(ctx context.Context, a Actor, crID, expectedVersion int64, m ChangeMeta) (Change, error) {
	var updated Change
	_, err := s.draftWrite(ctx, a, crID, expectedVersion, "change.update", policy.CanEditMetadata, func(tx pgx.Tx, c Change) error {
		tag, err := tx.Exec(ctx, `UPDATE change_requests SET title = coalesce($2, title), intent = coalesce($3, intent),
			version = version + 1, updated_at = now() WHERE id = $1 AND version = $4`, crID, m.Title, m.Intent, c.Version)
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
		FROM connections c JOIN projects p ON p.id = c.project_id WHERE c.id = $1`, connID).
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

// UpdateConnection applies p. Approvals keep the system identifier they recorded.
func (s *Store) UpdateConnection(ctx context.Context, a Actor, connID int64, p ConnectionPatch) (Connection, error) {
	var sealed []byte
	var masked *string
	if p.DSN != nil {
		if s.opts.Sealer == nil {
			return Connection{}, errors.New("store: no sealer configured for connection secrets")
		}
		var err error
		if sealed, err = s.opts.Sealer.Seal([]byte(*p.DSN)); err != nil {
			return Connection{}, err
		}
		m := MaskDSN(*p.DSN)
		masked = &m
	}
	var out Connection
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		var projectID, teamID int64
		err := tx.QueryRow(ctx, `UPDATE connections c SET env = coalesce($2, c.env), dsn_enc = coalesce($3, c.dsn_enc),
			dsn_masked = coalesce($4, c.dsn_masked), system_identifier = CASE WHEN $5::text IS NULL THEN c.system_identifier
			ELSE nullif($5::text, '') END FROM projects p WHERE c.id = $1 AND p.id = c.project_id
			RETURNING c.id, c.project_id, c.env, c.kind, c.dsn_masked, coalesce(c.system_identifier,''), p.team_id`,
			connID, p.Env, sealed, masked, p.SystemIdentifier).
			Scan(&out.ID, &projectID, &out.Env, &out.Kind, &out.DSNMasked, &out.SystemIdentifier, &teamID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return duplicateEnv(err)
		}
		out.ProjectID = projectID
		return audit(ctx, tx, a, AuditEntry{Action: "connection.update", ResourceKind: "connection", ResourceID: id(connID),
			ProjectID: &projectID, TeamID: &teamID})
	})
	return out, err
}

// DeleteConnection removes an environment no approval points at
// (approvals are never deleted): otherwise connection_in_use.
func (s *Store) DeleteConnection(ctx context.Context, a Actor, connID int64) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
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
