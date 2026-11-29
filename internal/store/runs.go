package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/pgairlock/pgairlock/internal/policy"
)

// RunHeartbeatInterval is the cadence used by the app to renew a run slot.
const RunHeartbeatInterval = 10 * time.Second

// RunHeartbeatStaleAfter allows two missed heartbeats before releasing a slot.
const RunHeartbeatStaleAfter = 3 * RunHeartbeatInterval

// StartRun records a rehearsal run of change crID started by token tokenID at
// now, unless the token is at its run limits. The token row is locked for the
// count, so two concurrent starts cannot both take the last slot. A run that
// has no fresh heartbeat no longer holds a slot.
func (s *Store) StartRun(ctx context.Context, crID, tokenID int64, now time.Time, l policy.RunLimits) (int64, error) {
	var id int64
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT 1 FROM api_tokens WHERE id = $1 FOR UPDATE`, tokenID); err != nil {
			return err
		}
		var running, lastHour int
		if err := tx.QueryRow(ctx, `SELECT
				count(*) FILTER (WHERE finished_at IS NULL AND COALESCE(last_heartbeat_at, started_at) > $2),
				count(*) FILTER (WHERE started_at > $3)
			FROM runs WHERE token_id = $1`,
			tokenID, now.Add(-RunHeartbeatStaleAfter), now.Add(-policy.RunWindow)).Scan(&running, &lastHour); err != nil {
			return err
		}
		if err := policy.CheckRunLimits(running, lastHour, l); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `INSERT INTO runs (cr_id, kind, token_id, started_at, last_heartbeat_at) VALUES ($1, 'rehearse', $2, $3, $3) RETURNING id`,
			crID, tokenID, now).Scan(&id)
	})
	return id, err
}

// FinishRun marks run id finished at now, releasing its concurrency slot.
func (s *Store) FinishRun(ctx context.Context, id int64, now time.Time) error {
	_, err := s.pool.Exec(ctx, `UPDATE runs SET finished_at = $2 WHERE id = $1 AND finished_at IS NULL`, id, now)
	return err
}

// HeartbeatRun renews an unfinished run. Completed runs cannot be revived.
func (s *Store) HeartbeatRun(ctx context.Context, id int64, now time.Time) error {
	_, err := s.pool.Exec(ctx, `UPDATE runs SET last_heartbeat_at = $2 WHERE id = $1 AND finished_at IS NULL`, id, now)
	return err
}
