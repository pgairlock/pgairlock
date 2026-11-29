package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/pgairlock/pgairlock/internal/policy"
)

// SweepEngineUpgrade runs on server startup, before requests are served
// (approval spec, P-AC26). It records engineVersion in server_state. When a
// different version was recorded, every change with a proof (rehearsed_*,
// approved, approved_with_exception; never an executed one) gets the stale
// write (CAS on its loaded status, version and proof digest; live approvals
// superseded; proofs marked stale, their inputs_rev untouched) and one system
// audit row. It returns how many changes went stale. The very first start
// records the version and changes nothing (there is no earlier version to
// compare). A start with the recorded version writes nothing.
func (s *Store) SweepEngineUpgrade(ctx context.Context, engineVersion string) (int, error) {
	if engineVersion == "" {
		return 0, errors.New("store: engine version is required")
	}
	swept := 0
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO server_state (id, engine_version) VALUES (1, $1) ON CONFLICT (id) DO NOTHING`,
			engineVersion); err != nil {
			return err
		}
		var recorded string
		if err := tx.QueryRow(ctx, `SELECT engine_version FROM server_state WHERE id = 1 FOR UPDATE`).Scan(&recorded); err != nil {
			return err
		}
		if recorded == engineVersion {
			return nil
		}
		rows, err := tx.Query(ctx, `SELECT id FROM projects ORDER BY id`)
		if err != nil {
			return err
		}
		projects, err := pgx.CollectRows(rows, pgx.RowTo[int64])
		if err != nil {
			return err
		}
		system := Actor{Kind: ActorSystem, Name: "system"}
		for _, projectID := range projects {
			// Lock order: project row, then its change rows (as an input mutation).
			var teamID int64
			if err := tx.QueryRow(ctx, `SELECT team_id FROM projects WHERE id = $1 FOR UPDATE`, projectID).Scan(&teamID); err != nil {
				return err
			}
			rows, err := tx.Query(ctx, `SELECT id, status, version, coalesce(proof_digest, '') FROM change_requests
				WHERE project_id = $1 ORDER BY id FOR UPDATE`, projectID)
			if err != nil {
				return err
			}
			var list []Change
			for rows.Next() {
				var c Change
				var st string
				if err := rows.Scan(&c.ID, &st, &c.Version, &c.ProofDigest); err != nil {
					rows.Close()
					return err
				}
				c.Status = policy.Status(st)
				list = append(list, c)
			}
			rows.Close()
			if err := rows.Err(); err != nil {
				return err
			}
			for _, c := range list {
				if !policy.HasProof(c.Status) {
					continue
				}
				won, err := markStale(ctx, tx, c)
				if err != nil {
					return err
				}
				if !won {
					return policy.Refuse(policy.CodeProofChanged) // cannot happen while the rows are locked
				}
				crID, pid := c.ID, projectID
				if err := audit(ctx, tx, system, AuditEntry{Action: "change.engine_upgrade", ResourceKind: "change", ResourceID: id(crID),
					ProjectID: &pid, TeamID: &teamID, ChangeID: &crID, BeforeStatus: string(c.Status),
					AfterStatus: string(policy.Stale), Reason: "engine_upgrade"}); err != nil {
					return err
				}
				swept++
			}
		}
		_, err = tx.Exec(ctx, `UPDATE server_state SET engine_version = $1, updated_at = now() WHERE id = 1`, engineVersion)
		return err
	})
	if err != nil {
		return 0, err
	}
	return swept, nil
}
