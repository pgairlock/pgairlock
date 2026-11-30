package store

import (
	"context"
	"github.com/jackc/pgx/v5"
	"github.com/pgairlock/pgairlock/internal/policy"
)

// staleChangedConnection repairs a missed R10 invalidation under the project
// and change locks. Unbound rehearsals and deployed changes are unaffected.
func staleChangedConnection(ctx context.Context, tx pgx.Tx, c Change) (bool, error) {
	if !policy.ApprovalRevocable(c.Status) {
		return false, nil
	}
	rows, err := tx.Query(ctx, `SELECT a.id FROM approvals a JOIN connections e ON e.id=a.environment_id
 WHERE a.cr_id=$1 AND a.superseded_at IS NULL AND a.connection_revision<>e.dsn_revision ORDER BY a.id`, c.ID)
	if err != nil {
		return false, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil || len(ids) == 0 {
		return false, err
	}
	won, err := markStale(ctx, tx, c)
	if err != nil {
		return false, err
	}
	if !won {
		return false, policy.Refuse(policy.CodeProofChanged)
	}
	for _, approvalID := range ids {
		if err := audit(ctx, tx, Actor{Kind: ActorSystem, Name: "system"}, AuditEntry{Action: "approval.revoke", ResourceKind: "approval", ResourceID: id(approvalID),
			ProjectID: &c.ProjectID, TeamID: &c.TeamID, ChangeID: &c.ID, BeforeStatus: string(c.Status), AfterStatus: string(policy.Stale), Reason: "connection_dsn_changed"}); err != nil {
			return false, err
		}
	}
	return true, nil
}
