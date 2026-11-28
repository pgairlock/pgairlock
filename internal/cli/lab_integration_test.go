//go:build integration

package cli

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/pgairlock/pgairlock/lab/golden"
	"github.com/pgairlock/pgairlock/lab/labtest"
)

func TestMain(m *testing.M) { labtest.Main(m) }

func TestLabInit_BuildsTemplateAndRoles(t *testing.T) {
	dsn := os.Getenv("PGAIRLOCK_TEST_DSN")
	if dsn == "" {
		t.Skip("PGAIRLOCK_TEST_DSN not set")
	}
	pc, err := pgx.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(golden.LabPortEnv, fmt.Sprint(pc.Port))
	// The shared test config: every integration package uses the same role passwords.
	cfg := labtest.RolesConfigPath()
	var out, errb bytes.Buffer
	code := Run(context.Background(), []string{"lab", "init", "--dsn", dsn, "--template", "pgairlock_golden_cli", "--rows", "500",
		"--customers", "10", "--force", "--lab-config", cfg}, Deps{Stdout: &out, Stderr: &errb, OSUser: "op", Getenv: func(string) string { return "" }, Stdin: io.NopCloser(&bytes.Buffer{})})
	if code != 0 {
		t.Fatalf("exit %d: %s %s", code, out.String(), errb.String())
	}
	lc, err := golden.LoadLabConfig(cfg)
	if err != nil || lc.Rehearse.User != golden.RehearseRole {
		t.Fatalf("lab config: %+v %v", lc, err)
	}
	if st, _ := os.Stat(cfg); st.Mode().Perm() != 0o600 {
		t.Fatalf("config mode %v", st.Mode().Perm())
	}
	a, err := pgx.Connect(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close(context.Background())
	var tmpl bool
	if err := a.QueryRow(context.Background(), `SELECT datistemplate FROM pg_database WHERE datname = 'pgairlock_golden_cli'`).Scan(&tmpl); err != nil || !tmpl {
		t.Fatalf("template not built: %v %v", tmpl, err)
	}
	_, _ = a.Exec(context.Background(), "ALTER DATABASE pgairlock_golden_cli IS_TEMPLATE false")
	_, _ = a.Exec(context.Background(), "DROP DATABASE pgairlock_golden_cli")
}
