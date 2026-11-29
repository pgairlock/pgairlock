//go:build integration

package app

import (
	"context"
	"testing"

	"github.com/pgairlock/pgairlock/internal/store"
	"github.com/pgairlock/pgairlock/internal/store/storetest"
)

// On startup the app records the engine's version and, when it changed,
// stales the changes with a proof (store.SweepEngineUpgrade, P-AC26). An
// engine that reports no version (UnavailableEngine) skips the sweep.
func TestApp_SweepEngineUpgradeOnStartup(t *testing.T) {
	ctx := context.Background()
	dsn := storetest.NewDatabase(t)
	if err := store.Migrate(ctx, dsn); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(ctx, dsn, store.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	if n, ran, err := New(st, UnavailableEngine{}).SweepEngineUpgrade(ctx); err != nil || ran || n != 0 {
		t.Fatalf("unversioned engine: n=%d ran=%v err=%v", n, ran, err)
	}
	e := &FakeEngine{Version: "fake-1"}
	if _, ran, err := New(st, e).SweepEngineUpgrade(ctx); err != nil || !ran {
		t.Fatalf("versioned engine: ran=%v err=%v", ran, err)
	}
	// The recorded version is now fake-1: the store sweeps nothing for it again.
	if n, err := st.SweepEngineUpgrade(ctx, "fake-1"); err != nil || n != 0 {
		t.Fatalf("version not recorded: n=%d err=%v", n, err)
	}
}
