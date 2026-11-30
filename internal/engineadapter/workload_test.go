package engineadapter

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/pgairlock/pgairlock/internal/store"
)

// PGAIRLOCK_WORKLOAD names a declared workload file: serve loads it strictly
// and every rehearsal (and manifest) records it.
func TestWorkloadFromEnv(t *testing.T) {
	if wl, err := workloadFromEnv(env(nil)); wl != nil || err != nil {
		t.Fatalf("unset: %+v %v", wl, err)
	}
	if _, err := workloadFromEnv(env(map[string]string{EnvWorkload: "does-not-exist.yaml"})); err == nil {
		t.Fatal("a missing workload file must fail serve startup")
	}
	wl, err := workloadFromEnv(env(map[string]string{EnvWorkload: "../../lab/workload.yaml"}))
	if err != nil || wl == nil || wl.Seed != 42 {
		t.Fatalf("lab/workload.yaml: %+v %v", wl, err)
	}
	e := New(Config{DSN: "unused", Workload: wl, Connect: func(context.Context, string) (*pgx.Conn, error) { return nil, nil }})
	o, _, err := e.options(context.Background(), change(store.File{Kind: "V", Name: "V1.sql", Body: []byte("SELECT 1;")}))
	if err != nil {
		t.Fatal(err)
	}
	if o.Workload != wl {
		t.Fatalf("options lost the workload: %+v", o.Workload)
	}
}
