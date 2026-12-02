//go:build integration

package rehearse

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/pgairlock/pgairlock/pkg/engine/plan"
	"github.com/pgairlock/pgairlock/pkg/engine/source"
	"github.com/pgairlock/pgairlock/pkg/engine/source/flyway"
)

// M-AC3 on the engine path: Flyway fixtures (behaviour checked with Flyway
// 13.13.0, see the testdata README) run as Flyway runs them.
func TestAdapterFlyway_TransactionMode(t *testing.T) {
	ctx := context.Background()
	td := filepath.Join("..", "source", "flyway", "testdata")
	load := func(dir, conf string) plan.Plan {
		t.Helper()
		o := source.Options{Dir: filepath.Join(td, dir), ToolVersion: "13.13.0"}
		if conf != "" {
			o.ConfigFile = filepath.Join(td, conf)
		}
		r, err := flyway.Adapter{}.Load(o)
		if err != nil {
			t.Fatal(err)
		}
		return plan.BuildScript(r.Script, plan.Options{})
	}
	cases := []struct {
		name, dir, conf string
		completed       bool
		sqlstate        string
		origin          string
		executed        int
	}{
		// A lone CREATE INDEX CONCURRENTLY is non-transactional: it succeeds.
		{name: "cic", dir: "cic", completed: true, executed: 2},
		// REINDEX INDEX CONCURRENTLY is not in Flyway's list: it runs in a transaction and fails.
		{name: "reindex", dir: "reindex", sqlstate: "25001", origin: "V2__reindex.sql:1", executed: 2},
		// executeInTransaction=false in V2__reindex.sql.conf: it succeeds.
		{name: "reindex_conf", dir: "reindex_conf", completed: true, executed: 3},
		// mixed=true: the whole script runs without a transaction.
		{name: "mixed_true", dir: "mixed", conf: "mixed/mixed-true.conf", completed: true, executed: 2},
		// group=true, mixed=true: the whole group runs without a transaction.
		{name: "group_mixed", dir: "group", conf: "group/group-mixed.conf", completed: true, executed: 3},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			conn := scratchDBNamed(t, "pgairlock_clone_it_flyway_"+c.name)
			m := migrate(ctx, conn, load(c.dir, c.conf))
			if m.Completed != c.completed || m.Executed != c.executed || (!c.completed && (m.SQLState != c.sqlstate || m.Origin != c.origin)) {
				t.Fatalf("%+v, want completed=%v executed=%d sqlstate=%q origin=%q", m, c.completed, c.executed, c.sqlstate, c.origin)
			}
		})
	}
}
