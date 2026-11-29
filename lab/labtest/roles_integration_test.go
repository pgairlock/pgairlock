//go:build integration

package labtest_test

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/pgairlock/pgairlock/lab/golden"
	"github.com/pgairlock/pgairlock/lab/labtest"
)

func TestMain(m *testing.M) { labtest.Main(m) }

// authState is what a test could change about a shared lab role: whether it
// exists, its stored password hash and its attributes.
func authState(t *testing.T, admin *pgx.Conn, role string) string {
	t.Helper()
	var s string
	err := admin.QueryRow(context.Background(), `SELECT coalesce((SELECT concat_ws('|', rolpassword, rolsuper, rolinherit, rolcreaterole,
		rolcreatedb, rolcanlogin, rolreplication, rolbypassrls) FROM pg_authid WHERE rolname = $1), 'absent')`, role).Scan(&s)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// The role helper never alters the shared lab roles (pgairlock_rehearse,
// pgairlock_probe): their passwords stay what ~/.config/pgairlock/lab.json
// says, so a running console demo keeps working while the tests run. The
// test roles it creates are dropped when the test ends (t.Cleanup, so also
// when it fails), even when they still own a database.
func TestRolesNeverAlterSharedLabRoles(t *testing.T) {
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, labtest.DSN(t))
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close(ctx)
	before := map[string]string{}
	for _, r := range []string{golden.RehearseRole, golden.ProbeRole} {
		before[r] = authState(t, admin, r)
	}
	var cfg golden.LabConfig
	leftover := fmt.Sprintf("pgairlock_test_leftover_%d", os.Getpid())
	t.Cleanup(func() { _, _ = admin.Exec(ctx, "DROP DATABASE IF EXISTS "+pgx.Identifier{leftover}.Sanitize()) })
	t.Run("helper", func(t *testing.T) {
		cfg, _ = labtest.Roles(t, admin)
		for _, u := range []string{cfg.Rehearse.User, cfg.Probe.User} {
			if u == golden.RehearseRole || u == golden.ProbeRole {
				t.Errorf("helper handed out the shared lab role %s", u)
			}
			if authState(t, admin, u) == "absent" {
				t.Errorf("test role %s was not created", u)
			}
		}
		// What a failed rehearsal can leave behind: a clone owned by the rehearse
		// role with CONNECT granted to the probe role. Cleanup must still drop both roles.
		db := pgx.Identifier{leftover}.Sanitize()
		for _, sql := range []string{"CREATE DATABASE " + db + " OWNER " + pgx.Identifier{cfg.Rehearse.User}.Sanitize(),
			"GRANT CONNECT ON DATABASE " + db + " TO " + pgx.Identifier{cfg.Probe.User}.Sanitize()} {
			if _, err := admin.Exec(ctx, sql); err != nil {
				t.Fatal(err)
			}
		}
	})
	for r, want := range before {
		if got := authState(t, admin, r); got != want {
			t.Errorf("shared lab role %s changed: %q, was %q", r, got, want)
		}
	}
	for _, u := range []string{cfg.Rehearse.User, cfg.Probe.User} {
		if u == golden.RehearseRole || u == golden.ProbeRole {
			continue
		}
		if got := authState(t, admin, u); got != "absent" {
			t.Errorf("test role %s still exists after the test: %s", u, got)
		}
	}
}
