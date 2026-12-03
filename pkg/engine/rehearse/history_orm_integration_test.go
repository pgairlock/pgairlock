//go:build integration

package rehearse_test

import (
	"context"
	"reflect"
	"testing"

	"github.com/pgairlock/pgairlock/lab/golden"
	"github.com/pgairlock/pgairlock/lab/labtest"
	"github.com/pgairlock/pgairlock/pkg/engine/rehearse"
	"github.com/pgairlock/pgairlock/pkg/engine/source"
)

// The tables as Prisma 7 and drizzle-orm 0.45 create them.
func TestPendingHistory_PrismaDrizzle(t *testing.T) {
	const prismaDDL = ` (id VARCHAR(36) PRIMARY KEY NOT NULL, checksum VARCHAR(64) NOT NULL, finished_at TIMESTAMPTZ,
  migration_name VARCHAR(255) NOT NULL, logs TEXT, rolled_back_at TIMESTAMPTZ, started_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  applied_steps_count INTEGER NOT NULL DEFAULT 0);`
	const drizzleDDL = ` (id SERIAL PRIMARY KEY, hash text NOT NULL, created_at bigint);`
	a := admin(t, golden.TestOptions)
	ctx := context.Background()
	prisma := source.HistoryTable{Tool: "prisma", Schema: "public", Table: "_prisma_migrations"}
	drizzle := source.HistoryTable{Tool: "drizzle", Schema: "drizzle", Table: "__drizzle_migrations"}
	read := func(tpl string, table source.HistoryTable) source.History {
		t.Helper()
		h, err := rehearse.ReadHistory(ctx, a, tpl, table, nil)
		if err != nil {
			t.Fatal(err)
		}
		return h
	}

	tpl := labtest.ScratchTemplate(t, a, golden.TestTemplate, `CREATE TABLE _prisma_migrations`+prismaDDL+`
INSERT INTO _prisma_migrations (id, checksum, migration_name, started_at, finished_at, rolled_back_at) VALUES
  ('b', '', '2_b', '2026-01-02', NULL, now()), ('a', '', '1_a', '2026-01-01', now(), NULL), ('c', '', '3_c', '2026-01-03', NULL, NULL);
CREATE SCHEMA drizzle; CREATE TABLE drizzle.__drizzle_migrations`+drizzleDDL+`
INSERT INTO drizzle.__drizzle_migrations (hash, created_at) VALUES ('x', 1764662400000), ('y', NULL);
CREATE TABLE marker (); -- no columns: not a history table, and no reason to fail`)
	ms := int64(1764662400000)
	if h, want := read(tpl, prisma), (source.History{Table: prisma, Prisma: []source.PrismaApplied{
		{Name: "1_a", Finished: true}, {Name: "2_b", RolledBack: true}, {Name: "3_c"}}}); !reflect.DeepEqual(h, want) {
		t.Errorf("prisma: %+v, want %+v", h, want)
	}
	if h, want := read(tpl, drizzle), (source.History{Table: drizzle, Drizzle: []*int64{&ms, nil}}); !reflect.DeepEqual(h, want) {
		t.Errorf("drizzle: %+v, want %+v", h, want)
	}

	// Tables moved by the project's configuration are found, not ignored.
	moved := labtest.ScratchTemplate(t, a, golden.TestTemplate, `CREATE SCHEMA app; CREATE TABLE app._prisma_migrations`+prismaDDL+`
CREATE TABLE app.my_history`+drizzleDDL)
	if h := read(moved, prisma); !h.Missing || !h.NonEmptySchema || !reflect.DeepEqual(h.Others, []string{"app._prisma_migrations"}) {
		t.Errorf("moved prisma table: %+v", h)
	}
	if h := read(moved, drizzle); !h.Missing || !reflect.DeepEqual(h.Others, []string{"app.my_history"}) {
		t.Errorf("moved drizzle table: %+v", h)
	}
	if left := historyClones(t, a); len(left) > 0 {
		t.Errorf("history clones left behind: %v", left)
	}
	if allowsConnections(t, a, tpl) {
		t.Errorf("template %s accepts connections after the read", tpl)
	}
}
