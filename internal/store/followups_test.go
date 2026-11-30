//go:build integration

package store

import (
	"github.com/pgairlock/pgairlock/internal/policy"
	"github.com/pgairlock/pgairlock/pkg/proof"
	"testing"
)

func TestRegistryUpgradeSameEngine(t *testing.T) {
	for _, kind := range []string{"rule", "attack"} {
		t.Run(kind, func(t *testing.T) {
			f := newFx(t)
			if _, err := f.s.SweepEngineUpgrade(f.ctx, "0.1.0"); err != nil {
				t.Fatal(err)
			}
			c, p := f.rehearsed(t, userActor(f.D), proof.VerdictGreen)
			if _, err := f.s.Decide(f.ctx, userActor(f.B), approveReq(c, p, f.envA)); err != nil {
				t.Fatal(err)
			}
			f.s.opts.EngineOverlay = func(m *proof.Manifest) {
				if kind == "rule" {
					m.Rules = []proof.ComponentRef{{ID: "PGA001", Version: "2"}}
				} else {
					m.AttackRegistry = []proof.ComponentRef{{ID: "ATK-001", Version: "2"}}
				}
			}
			if n, err := f.s.SweepEngineUpgrade(f.ctx, "0.1.0"); err != nil || n != 1 {
				t.Fatalf("registry upgrade: %d %v", n, err)
			}
			if f.status(t, c.ID) != policy.Stale {
				t.Fatal("registry change kept approval live")
			}
			if n, err := f.s.SweepEngineUpgrade(f.ctx, "0.1.0"); err != nil || n != 0 {
				t.Fatalf("repeat: %d %v", n, err)
			}
		})
	}
}

func TestGetChangeFirstLoadFreshness(t *testing.T) {
	for _, kind := range []string{"registry", "budget"} {
		t.Run(kind, func(t *testing.T) {
			f := newFx(t)
			c, p := f.rehearsed(t, userActor(f.D), proof.VerdictGreen)
			if _, err := f.s.Decide(f.ctx, userActor(f.B), approveReq(c, p, f.envA)); err != nil {
				t.Fatal(err)
			}
			if kind == "registry" {
				f.s.opts.EngineOverlay = func(m *proof.Manifest) { m.Rules = []proof.ComponentRef{{ID: "new-rule", Version: "1"}} }
			} else {
				// Simulate an interrupted external input update that missed invalidation.
				if _, err := f.s.pool.Exec(f.ctx, `UPDATE lock_budgets SET budget_ms=201 WHERE project_id=$1`, c.ProjectID); err != nil {
					t.Fatal(err)
				}
			}
			for range 2 {
				got, err := f.s.GetChange(f.ctx, c.ID)
				if err != nil || got.Status != policy.Stale {
					t.Fatalf("first load: %+v %v", got, err)
				}
			}
			aps, err := f.s.Approvals(f.ctx, c.ID)
			if err != nil || len(aps) != 1 || aps[0].SupersededAt == nil {
				t.Fatalf("approvals: %+v %v", aps, err)
			}
			var n int
			if err := f.s.pool.QueryRow(f.ctx, `SELECT count(*) FROM audit_log WHERE cr_id=$1 AND actor_kind='system' AND after_status='stale'`, c.ID).Scan(&n); err != nil || n != 1 {
				t.Fatalf("system transitions: %d %v", n, err)
			}
		})
	}
}

func TestAutomaticTransitionsUseSystemActor(t *testing.T) {
	for _, kind := range []string{"decision", "connection", "budget"} {
		t.Run(kind, func(t *testing.T) {
			f := newFx(t)
			c, p := f.rehearsed(t, userActor(f.D), proof.VerdictGreen)
			actor := userActor(f.B)
			actor.RequestID = "system-transition-test"
			if kind == "decision" {
				f.s.opts.EngineOverlay = func(m *proof.Manifest) { m.EngineVersion = "new" }
				_, err := f.s.Decide(f.ctx, actor, approveReq(c, p, f.envA))
				wantCode(t, err, policy.CodeProofStale)
			} else {
				if _, err := f.s.Decide(f.ctx, actor, approveReq(c, p, f.envA)); err != nil {
					t.Fatal(err)
				}
				if kind == "connection" {
					dsn := "postgres://postgres:lab@127.0.0.1:55432/changed"
					if _, _, err := f.s.UpdateConnection(f.ctx, actor, f.envA.ID, ConnectionPatch{DSN: &dsn}); err != nil {
						t.Fatal(err)
					}
				} else if err := f.s.SetBudget(f.ctx, actor, f.PA.ID, budgetKey, 201); err != nil {
					t.Fatal(err)
				}
			}
			var n int
			err := f.s.pool.QueryRow(f.ctx, `SELECT count(*) FROM audit_log WHERE cr_id=$1 AND after_status='stale' AND actor_kind='system' AND actor_name='system' AND actor_user IS NULL AND actor_token IS NULL AND request_id=$2`, c.ID, actor.RequestID).Scan(&n)
			if err != nil || n != 1 {
				t.Fatalf("system transition rows: %d %v", n, err)
			}
		})
	}
}
