package store

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/pgairlock/pgairlock/internal/policy"
	"github.com/pgairlock/pgairlock/pkg/proof"
)

// SweepEngineUpgrade recomputes each eligible proof before serving requests.
// It also handles the first startup and interrupted sweeps; matching proofs
// are unchanged, regardless of the previously recorded fingerprint.
func (s *Store) SweepEngineUpgrade(ctx context.Context, engineVersion string) (int, error) {
	if engineVersion == "" {
		return 0, errors.New("store: engine version is required")
	}
	s.engineVersion = engineVersion
	inputs := proof.Manifest{EngineVersion: engineVersion}
	if s.opts.EngineOverlay != nil {
		s.opts.EngineOverlay(&inputs)
	}
	fingerprint, err := inputs.ManifestSHA()
	if err != nil {
		return 0, err
	}
	swept := 0
	err = s.inTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO server_state (id, engine_version) VALUES (1, $1) ON CONFLICT (id) DO NOTHING`,
			engineVersion); err != nil {
			return err
		}
		var stateID int
		if err := tx.QueryRow(ctx, `SELECT id FROM server_state WHERE id = 1 FOR UPDATE`).Scan(&stateID); err != nil {
			return err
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
				// Recompute using all change inputs, including transformation declarations.
				c, err = getChange(ctx, tx, c.ID, false)
				if err != nil {
					return err
				}
				var rev int64
				if err := tx.QueryRow(ctx, `SELECT inputs_rev FROM projects WHERE id=$1`, projectID).Scan(&rev); err != nil {
					return err
				}
				stale, err := s.proofOutdated(ctx, tx, c, rev)
				if err != nil {
					return err
				}
				if !stale {
					continue
				}
				won, err := markStale(ctx, tx, c)
				if err != nil {
					return err
				}
				if !won {
					continue // a competing writer won; first load will recheck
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
		_, err = tx.Exec(ctx, `UPDATE server_state SET engine_version = $1, engine_inputs_sha=$2, updated_at = now() WHERE id = 1 AND (engine_version IS DISTINCT FROM $1 OR engine_inputs_sha IS DISTINCT FROM $2)`, engineVersion, fingerprint)
		return err
	})
	if err != nil {
		return 0, err
	}
	return swept, nil
}

// proofOutdated is called under the project lock, before any stale write.
func (s *Store) proofOutdated(ctx context.Context, q Querier, c Change, rev int64) (bool, error) {
	var raw []byte
	var recordedRev int64
	var sha string
	if err := q.QueryRow(ctx, `SELECT inputs_rev, manifest_sha, manifest FROM proofs WHERE cr_id=$1 AND proof_digest=$2`, c.ID, c.ProofDigest).Scan(&recordedRev, &sha, &raw); err != nil {
		return false, err
	}
	var m proof.Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return false, err
	}
	cur, err := s.currentManifest(ctx, q, c, m)
	if err != nil {
		return false, err
	}
	currentSHA, err := cur.ManifestSHA()
	return recordedRev != rev || currentSHA != sha, err
}
