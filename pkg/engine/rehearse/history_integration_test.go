//go:build integration

package rehearse_test

import (
	"context"
	"reflect"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/pgairlock/pgairlock/lab/golden"
	"github.com/pgairlock/pgairlock/lab/labtest"
	"github.com/pgairlock/pgairlock/pkg/engine/rehearse"
	"github.com/pgairlock/pgairlock/pkg/engine/source"
)

// FlywayHistoryDDL is flyway_schema_history as Flyway 13 creates it on PostgreSQL.
const FlywayHistoryDDL = `CREATE TABLE flyway_schema_history (
  installed_rank int PRIMARY KEY, version varchar(50), description varchar(200) NOT NULL,
  type varchar(20) NOT NULL, script varchar(1000) NOT NULL, checksum int,
  installed_by varchar(100) NOT NULL, installed_on timestamp NOT NULL DEFAULT now(),
  execution_time int NOT NULL, success boolean NOT NULL);
`

func historyClones(t *testing.T, a *pgx.Conn) []string {
	t.Helper()
	rows, err := a.Query(context.Background(), `SELECT datname FROM pg_database WHERE left(datname, length($1)) = $1`, rehearse.HistoryClonePrefix)
	if err != nil {
		t.Fatal(err)
	}
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	return names
}

func allowsConnections(t *testing.T, a *pgx.Conn, db string) bool {
	t.Helper()
	var allow bool
	if err := a.QueryRow(context.Background(), `SELECT datallowconn FROM pg_database WHERE datname = $1`, db).Scan(&allow); err != nil {
		t.Fatal(err)
	}
	return allow
}

// M-AC8: the history is read on a fresh clone under the lease, the clone is
// dropped, and the template keeps datallowconn = false.
func TestPendingHistory_DisposableClone(t *testing.T) {
	a := admin(t, golden.TestOptions)
	tpl := labtest.ScratchTemplate(t, a, golden.TestTemplate, FlywayHistoryDDL+`
INSERT INTO flyway_schema_history VALUES
  (1, '1', 'one', 'SQL', 'V1__one.sql', -1030005526, 'postgres', now(), 5, true),
  (2, NULL, 'view', 'SQL', 'R__view.sql', NULL, 'postgres', now(), 3, false);`)
	ctx := context.Background()
	table := source.HistoryTable{Tool: "flyway", Schema: "public", Table: "flyway_schema_history"}
	h, err := rehearse.ReadHistory(ctx, a, tpl, table, nil)
	if err != nil {
		t.Fatal(err)
	}
	sum := int32(-1030005526)
	want := []source.FlywayApplied{
		{InstalledRank: 1, Version: "1", Description: "one", Type: "SQL", Script: "V1__one.sql", Checksum: &sum, Success: true},
		{InstalledRank: 2, Description: "view", Type: "SQL", Script: "R__view.sql"},
	}
	if h.Missing || h.Table != table || !reflect.DeepEqual(h.Flyway, want) {
		t.Errorf("history %+v, want rows %+v", h, want)
	}
	if left := historyClones(t, a); len(left) > 0 {
		t.Errorf("history clones left behind: %v", left)
	}
	if allowsConnections(t, a, tpl) {
		t.Errorf("template %s accepts connections after the read", tpl)
	}

	// No history table: nothing is applied.
	h, err = rehearse.ReadHistory(ctx, a, golden.TestTemplate, table, nil)
	if err != nil || !h.Missing || len(h.Flyway) > 0 {
		t.Errorf("without a history table: %+v, %v; want Missing", h, err)
	}
	// The golden template's public schema has tables: Flyway would refuse it (review of #305).
	if !h.NonEmptySchema {
		t.Errorf("golden template without a history table: NonEmptySchema = false, want true")
	}
	// Not a lab template: refused by the clone protocol, nothing is left.
	if _, err := rehearse.ReadHistory(ctx, a, "postgres", table, nil); err == nil {
		t.Error("reading from a database that is not a lab template: want an error")
	}
	if left := historyClones(t, a); len(left) > 0 {
		t.Errorf("history clones left behind: %v", left)
	}
}
