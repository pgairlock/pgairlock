//go:build integration

package rehearse_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/pgairlock/pgairlock/lab/golden"
	"github.com/pgairlock/pgairlock/pkg/engine/attack"
	"github.com/pgairlock/pgairlock/pkg/engine/clone"
	"github.com/pgairlock/pgairlock/pkg/engine/probe"
	"github.com/pgairlock/pgairlock/pkg/proof"
)

// A-AC4, A-AC4b, #289: ATK-005b breaks on its bad fixture (plain CREATE INDEX)
// and holds on its good one (CONCURRENTLY), pass^3 on fresh clones. The plan
// requires it only for the plain build, so the attack is run directly.
func TestATK005b_Fixtures(t *testing.T) {
	atk, ok := attack.Get("ATK-005b")
	if !ok {
		t.Fatal("ATK-005b is not registered")
	}
	a := admin(t, golden.ScenarioOptions)
	fx := atk.Fixtures()
	run := func(t *testing.T, name, sql string, want proof.AttackStatus) {
		n := 0
		at := atk.Run(context.Background(), attack.Env{
			BudgetMS: 200, Observer: a, Probe: probe.Options{Interval: probe.DefaultInterval},
			ProbeConfig: func(c *pgx.ConnConfig) *pgx.ConnConfig { return c },
			Add:         func(proof.Observation) string { n++; return fmt.Sprintf("O-%d", n) },
			NewClone: func(ctx context.Context, purpose string) (*pgx.ConnConfig, func() error, error) {
				db := clone.Prefix + purpose + "_" + name
				if _, err := clone.CreateFromTemplate(ctx, a, golden.ScenarioOptions.Database, db); err != nil {
					return nil, nil, err
				}
				cfg := a.Config().Copy()
				cfg.Database = db
				return cfg, func() error { return clone.Drop(ctx, a, db) }, nil
			},
			Migrate: func(ctx context.Context, c *pgx.Conn) attack.Migration {
				_, err := c.Exec(ctx, sql, pgx.QueryExecModeSimpleProtocol)
				if err != nil {
					return attack.Migration{Error: err.Error()}
				}
				return attack.Migration{Completed: true, SQLState: "00000"}
			},
		}, "public.customer_interactions")
		t.Logf("%s: %s", at.Status, at.Report)
		if at.Status != want {
			t.Errorf("got %s, want %s", at.Status, want)
		}
	}
	for i := 1; i <= 3; i++ {
		t.Run(fmt.Sprintf("bad_%d", i), func(t *testing.T) { run(t, fmt.Sprintf("bad_%d", i), fx.Bad, proof.AttackBroke) })
		t.Run(fmt.Sprintf("good_%d", i), func(t *testing.T) { run(t, fmt.Sprintf("good_%d", i), fx.Good, proof.AttackHeld) })
	}
}
