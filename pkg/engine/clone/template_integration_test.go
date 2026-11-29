//go:build integration

package clone

import (
	"context"
	"fmt"
	"math/rand/v2"
	"testing"

	"github.com/jackc/pgx/v5"
)

// Round-5 #82: the template setup never drops a database it did not create.
// A name that exists already (here a non-template database) makes the setup
// fail, and the database survives.
func TestTemplateSetupKeepsForeignDatabases(t *testing.T) {
	a := adminConn(t)
	ctx := context.Background()
	foreign := fmt.Sprintf("pgairlock_lease_tpl_foreign_%08x", rand.Uint32())
	if _, err := a.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{foreign}.Sanitize()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = a.Exec(context.Background(), "ALTER DATABASE "+pgx.Identifier{foreign}.Sanitize()+" IS_TEMPLATE false")
		_, _ = a.Exec(context.Background(), "DROP DATABASE IF EXISTS "+pgx.Identifier{foreign}.Sanitize()+" WITH (FORCE)")
	})
	var oid int64
	if err := a.QueryRow(ctx, "SELECT oid::bigint FROM pg_database WHERE datname = $1", foreign).Scan(&oid); err != nil {
		t.Fatal(err)
	}
	if err := createTinyTemplate(ctx, a, foreign); err == nil {
		t.Error("the template setup accepted a name that already exists")
	}
	var now int64
	if err := a.QueryRow(ctx, "SELECT oid::bigint FROM pg_database WHERE datname = $1", foreign).Scan(&now); err != nil || now != oid {
		t.Fatalf("the template setup dropped a database it did not create (oid %d, now %d, err %v)", oid, now, err)
	}
}
