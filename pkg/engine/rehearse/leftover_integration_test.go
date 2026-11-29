//go:build integration

package rehearse_test

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/pgairlock/pgairlock/lab/golden"
	"github.com/pgairlock/pgairlock/pkg/engine/clone"
	"github.com/pgairlock/pgairlock/pkg/engine/rehearse"
)

// A leftover clone of this change (e.g. from a killed run) is not recorded as
// ours: Run reports it and stops before rehearsing, and never drops it.
func TestRehearse_LeftoverCloneStopsTheRunAndIsKept(t *testing.T) {
	opts := golden.TestOptions
	a := admin(t, opts)
	ctx := context.Background()
	left := fmt.Sprintf("%scrleft_x%08x", clone.Prefix, rand.Uint32())
	if _, err := a.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{left}.Sanitize()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = a.Exec(context.Background(), "DROP DATABASE IF EXISTS "+pgx.Identifier{left}.Sanitize()+" WITH (FORCE)")
	})
	o := rehearse.Options{
		Admin: a, Roles: roles(t, a), Template: opts.Database, ChangeID: "CR-LEFT", FixtureSeed: int64(opts.Seed),
		Forward: rehearse.File{Name: "V1__idx.sql", SQL: "CREATE INDEX ON customers (name);"},
	}
	_, err := rehearse.Run(ctx, o)
	if !errors.Is(err, rehearse.ErrLeftovers) || err == nil || !strings.Contains(err.Error(), left) {
		t.Fatalf("Run: err = %v, want ErrLeftovers naming %s", err, left)
	}
	if _, err := rehearse.Manifest(ctx, o); !errors.Is(err, rehearse.ErrLeftovers) {
		t.Fatalf("Manifest: err = %v, want ErrLeftovers", err)
	}
	var exists bool
	if err := a.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = $1)", left).Scan(&exists); err != nil || !exists {
		t.Fatalf("leftover %s was dropped (exists=%v err=%v)", left, exists, err)
	}
}
