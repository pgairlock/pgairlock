//go:build integration

package store

import (
	"github.com/pgairlock/pgairlock/internal/policy"
	"github.com/pgairlock/pgairlock/pkg/proof"
	"testing"
)

func TestFirstLoadRepairsConnectionRevision(t *testing.T) {
	f := newFx(t)
	c, p := f.rehearsed(t, userActor(f.D), proof.VerdictGreen)
	if _, err := f.s.Decide(f.ctx, userActor(f.B), approveReq(c, p, f.envA)); err != nil {
		t.Fatal(err)
	}
	// Simulate a changed connection whose eager invalidation was missed.
	if _, err := f.s.pool.Exec(f.ctx, `UPDATE connections SET dsn_revision=dsn_revision+1 WHERE id=$1`, f.envA.ID); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		got, err := f.s.GetChange(f.ctx, c.ID)
		if err != nil || got.Status != policy.Stale {
			t.Fatalf("connection freshness: %+v %v", got, err)
		}
	}
	var n int
	if err := f.s.pool.QueryRow(f.ctx, `SELECT count(*) FROM audit_log WHERE cr_id=$1 AND action='approval.revoke' AND actor_kind='system' AND reason='connection_dsn_changed'`, c.ID).Scan(&n); err != nil || n != 1 {
		t.Fatalf("revocations: %d %v", n, err)
	}
}
