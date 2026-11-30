//go:build integration

package clone

import (
	"context"
	"errors"
	"testing"
)

func TestSweepRecoversCreateBeforeOIDRecorded(t *testing.T) {
	ctx := context.Background()
	a := adminConn(t)
	template := ensureTinyTemplate(t, a)
	cfg := testConfig(t, "create-crash")
	crash := errors.New("crash after CREATE commits")
	cfg.Hooks.AfterCreate = func() error { return crash }
	l, err := Acquire(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	name := cloneName(t, "create_crash")
	_, err = l.CreateClone(ctx, template, name)
	l.Release()
	if !errors.Is(err, crash) {
		t.Fatalf("create = %v", err)
	}
	cleanupDB(t, a, name)
	if !dbExists(t, a, name) {
		t.Fatal("crash injection did not leave a database")
	}
	cfg.Holder = "recovery"
	cfg.Hooks = Hooks{}
	if err := Sweep(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	if dbExists(t, a, name) {
		t.Fatal("sweep missed committed CREATE without recorded OID")
	}
}
