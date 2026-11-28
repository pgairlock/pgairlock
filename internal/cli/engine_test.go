package cli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/pgairlock/pgairlock/internal/app"
	"github.com/pgairlock/pgairlock/internal/engineadapter"
	"github.com/pgairlock/pgairlock/lab/golden"
)

func TestServeEngineFromEnv(t *testing.T) {
	none, err := serveEngine(func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := none.(app.UnavailableEngine); !ok {
		t.Fatalf("without %s serve must refuse rehearsals, got %T", engineadapter.EnvLabDSN, none)
	}

	cfg := filepath.Join(t.TempDir(), "lab.json")
	env := map[string]string{
		engineadapter.EnvLabDSN:      "postgres://postgres:lab@127.0.0.1:55432/postgres",
		engineadapter.EnvLabTemplate: "pgairlock_golden",
		golden.EnvLabConfig:          cfg,
	}
	// Fail closed: a lab DSN without the least-privilege roles' config does not start.
	if _, err := serveEngine(func(k string) string { return env[k] }); err == nil {
		t.Fatal("serve must refuse a lab DSN without lab roles")
	}
	if err := os.WriteFile(cfg, []byte(`{"rehearse":{"user":"pgairlock_rehearse","password":"x"},"probe":{"user":"pgairlock_probe","password":"y"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	real, err := serveEngine(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := real.(*engineadapter.Engine); !ok {
		t.Fatalf("with a lab DSN serve must use the real engine, got %T", real)
	}
}

// --adversary overrides PGAIRLOCK_ADVERSARY and needs a lab; it is off by default.
func TestServeEngine_AdversaryFlag(t *testing.T) {
	get := withAdversaryFlag(func(k string) string {
		if k == engineadapter.EnvAdversary {
			return "openrouter:openai/from-env"
		}
		return ""
	}, "openrouter:openai/from-flag")
	if got := get(engineadapter.EnvAdversary); got != "openrouter:openai/from-flag" {
		t.Fatalf("flag did not override the environment: %q", got)
	}
	if got := withAdversaryFlag(func(string) string { return "x" }, "")(engineadapter.EnvAdversary); got != "x" {
		t.Fatalf("an empty flag must keep the environment: %q", got)
	}
	if _, err := serveEngine(func(k string) string {
		if k == engineadapter.EnvAdversary {
			return "openrouter:openai/x"
		}
		return ""
	}); err == nil {
		t.Fatal("an adversary without a lab was accepted")
	}
}
