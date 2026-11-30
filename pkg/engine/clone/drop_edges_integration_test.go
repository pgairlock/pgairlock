//go:build integration

package clone

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// A cooperating name reuser holds the name lock across replacement. The
// dropper must check identity only after obtaining that same lock.
func TestDropWaitsForNameLockAndRechecksOID(t *testing.T) {
	ctx := context.Background()
	a := adminConn(t)
	template := ensureTinyTemplate(t, a)
	cfg := testConfig(t, "drop-edge")
	l, err := Acquire(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Release()
	name := cloneName(t, "drop_edge")
	if _, err := l.CreateClone(ctx, template, name); err != nil {
		t.Fatal(err)
	}
	cleanupDB(t, a, name)
	if _, err := a.Exec(ctx, "SELECT pg_advisory_lock(hashtextextended($1, 102))", name); err != nil {
		t.Fatal(err)
	}
	defer a.Exec(ctx, "SELECT pg_advisory_unlock(hashtextextended($1, 102))", name)
	done := make(chan error, 1)
	go func() { done <- l.DropClone(ctx, name) }()
	select {
	case err := <-done:
		t.Fatalf("drop bypassed name lock: %v", err)
	case <-time.After(150 * time.Millisecond):
	}
	if _, err := a.Exec(ctx, "DROP DATABASE "+pgx.Identifier{name}.Sanitize()); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{name}.Sanitize()); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Exec(ctx, "SELECT pg_advisory_unlock(hashtextextended($1, 102))", name); err != nil {
		t.Fatal(err)
	}
	if err := <-done; !errors.Is(err, ErrNotLeaseHolder) {
		t.Fatalf("drop = %v", err)
	}
	if !dbExists(t, a, name) {
		t.Fatal("replacement was dropped")
	}
}
