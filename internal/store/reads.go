package store

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/pgairlock/pgairlock/pkg/proof"
)

// ListProjects returns the projects of the given teams.
func (s *Store) ListProjects(ctx context.Context, teamIDs []int64) ([]Project, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, team_id, name, inputs_rev, version FROM projects WHERE team_id = ANY($1) AND deleted_at IS NULL ORDER BY id`, teamIDs)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Project])
}

// ListChanges returns a project's change requests, newest first.
func (s *Store) ListChanges(ctx context.Context, projectID int64) ([]Change, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+changeCols+` FROM change_requests c JOIN projects p ON p.id = c.project_id
		WHERE c.project_id = $1 AND c.deleted_at IS NULL AND p.deleted_at IS NULL ORDER BY c.id DESC`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Change
	for rows.Next() {
		c, err := scanChange(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// ChangeFiles returns the migration files of a change, V first.
func (s *Store) ChangeFiles(ctx context.Context, crID int64) ([]File, error) {
	if _, err := getChange(ctx, s.pool, crID, false); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `SELECT kind, name, body, transactional FROM migration_files WHERE cr_id = $1
		ORDER BY CASE kind WHEN 'V' THEN 0 ELSE 1 END`, crID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[File])
}

// CurrentProof returns the proof the change's proof_digest points at and the
// source (golden) schema hash recorded with it, which an approval must echo.
func (s *Store) CurrentProof(ctx context.Context, crID int64) (proof.Proof, string, error) {
	var raw []byte
	var source string
	err := s.pool.QueryRow(ctx, `SELECT p.json, p.source_schema_sha FROM proofs p
		JOIN change_requests c ON c.proof_digest = p.proof_digest WHERE c.id = $1`, crID).Scan(&raw, &source)
	if errors.Is(err, pgx.ErrNoRows) {
		return proof.Proof{}, "", ErrNotFound
	}
	if err != nil {
		return proof.Proof{}, "", err
	}
	var p proof.Proof
	return p, source, json.Unmarshal(raw, &p)
}

// Budgets returns a project's lock budgets by invariant id.
func (s *Store) Budgets(ctx context.Context, projectID int64) (map[string]int64, error) {
	return budgets(ctx, s.pool, projectID)
}

// GetToken returns a token by id (no secret is stored).
func (s *Store) GetToken(ctx context.Context, tokenID int64) (Token, error) {
	var t Token
	err := s.pool.QueryRow(ctx, `SELECT id, owner_id, project_id, scope, name, expires_at, revoked_at FROM api_tokens WHERE id = $1`,
		tokenID).Scan(&t.ID, &t.OwnerID, &t.ProjectID, &t.Scope, &t.Name, &t.ExpiresAt, &t.RevokedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return t, ErrNotFound
	}
	return t, err
}
