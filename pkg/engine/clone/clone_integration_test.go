//go:build integration

package clone_test

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/pgairlock/pgairlock/lab/golden"
	"github.com/pgairlock/pgairlock/pkg/engine/clone"
)

func admin(t *testing.T) *pgx.Conn {
	t.Helper()
	dsn := os.Getenv("PGAIRLOCK_TEST_DSN")
	if dsn == "" {
		t.Skip("PGAIRLOCK_TEST_DSN not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	c, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close(context.Background()) })
	if err := golden.EnsureTestTemplate(ctx, c); err != nil {
		t.Fatal(err)
	}
	return c
}

func TestCreateFromTemplateAndDrop(t *testing.T) {
	a := admin(t)
	ctx := context.Background()
	name := clone.Prefix + "it_create"
	_ = clone.Drop(ctx, a, name)

	c, err := clone.CreateFromTemplate(ctx, a, golden.TestTemplate, name)
	if err != nil {
		t.Fatal(err)
	}
	if c.Duration <= 0 {
		t.Fatalf("creation duration not recorded: %+v", c)
	}
	cfg := a.Config().Copy()
	cfg.Database = name
	cc, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	var n int64
	if err := cc.QueryRow(ctx, `SELECT count(*) FROM customer_interactions`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if want := int64(golden.TestOptions.Interactions + 1); n != want {
		t.Fatalf("rows = %d, want %d", n, want)
	}
	var sentinel string
	if err := cc.QueryRow(ctx, `SELECT kind FROM customer_interactions WHERE id = $1`, golden.SentinelID).Scan(&sentinel); err != nil || sentinel != "sentinel" {
		t.Fatalf("sentinel row missing: %q %v", sentinel, err)
	}

	// Drop must not terminate our session: it fails while the clone is in use.
	if err := clone.Drop(ctx, a, name); err == nil {
		t.Fatal("drop of an in-use clone must fail (no pg_terminate_backend)")
	}
	_ = cc.Close(ctx)
	if err := clone.Drop(ctx, a, name); err != nil {
		t.Fatal(err)
	}
	var exists bool
	_ = a.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = $1)`, name).Scan(&exists)
	if exists {
		t.Fatal("clone still exists after drop")
	}
}

func TestRefusesNonTemplate(t *testing.T) {
	a := admin(t)
	_, err := clone.CreateFromTemplate(context.Background(), a, "postgres", clone.Prefix+"it_refuse")
	if !errors.Is(err, clone.ErrNotLabTemplate) {
		t.Fatalf("err = %v, want source_not_lab_template", err)
	}
	_, err = clone.CreateFromTemplate(context.Background(), a, "does_not_exist", clone.Prefix+"it_refuse")
	if !errors.Is(err, clone.ErrNotLabTemplate) {
		t.Fatalf("err = %v, want source_not_lab_template", err)
	}
}

func TestRefusesNameWithoutPrefix(t *testing.T) {
	a := admin(t)
	if _, err := clone.CreateFromTemplate(context.Background(), a, golden.TestTemplate, "postgres2"); !errors.Is(err, clone.ErrBadName) {
		t.Fatalf("err = %v", err)
	}
	if err := clone.Drop(context.Background(), a, "postgres"); !errors.Is(err, clone.ErrBadName) {
		t.Fatalf("err = %v", err)
	}
}

func TestOneCloneAtATime(t *testing.T) {
	a := admin(t)
	ctx := context.Background()
	n1, n2 := clone.Prefix+"it_lease1", clone.Prefix+"it_lease2"
	if _, err := clone.CreateFromTemplate(ctx, a, golden.TestTemplate, n1); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = clone.Drop(ctx, a, n1) })

	// Same session: refused.
	if _, err := clone.CreateFromTemplate(ctx, a, golden.TestTemplate, n2); !errors.Is(err, clone.ErrLeaseBusy) {
		t.Fatalf("same session: err = %v, want clone_lease_busy", err)
	}
	// Other session: refused.
	b, err := pgx.ConnectConfig(ctx, a.Config())
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close(ctx)
	if _, err := clone.CreateFromTemplate(ctx, b, golden.TestTemplate, n2); !errors.Is(err, clone.ErrLeaseBusy) {
		t.Fatalf("other session: err = %v, want clone_lease_busy", err)
	}
	if err := clone.Drop(ctx, a, n1); err != nil {
		t.Fatal(err)
	}
	if _, err := clone.CreateFromTemplate(ctx, b, golden.TestTemplate, n2); err != nil {
		t.Fatalf("after release: %v", err)
	}
	if err := clone.Drop(ctx, b, n2); err != nil {
		t.Fatal(err)
	}
}

func TestCleanupStale(t *testing.T) {
	a := admin(t)
	ctx := context.Background()
	prefix := clone.Prefix + "it_stale_"
	for _, n := range []string{prefix + "a", prefix + "b"} {
		if _, err := a.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{n}.Sanitize()+" TEMPLATE "+golden.TestTemplate); err != nil {
			t.Fatal(err)
		}
	}
	dropped, err := clone.CleanupStale(ctx, a, prefix)
	if err != nil {
		t.Fatal(err)
	}
	if len(dropped) != 2 {
		t.Fatalf("dropped = %v", dropped)
	}
	if _, err := clone.CleanupStale(ctx, a, "pgairlock_golden"); !errors.Is(err, clone.ErrBadName) {
		t.Fatalf("prefix outside clone namespace must be refused: %v", err)
	}
}
