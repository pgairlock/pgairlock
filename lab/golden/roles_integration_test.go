//go:build integration

package golden_test

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/pgairlock/pgairlock/lab/golden"
	"github.com/pgairlock/pgairlock/lab/labtest"
)

// The lab roles are least privilege and their passwords live only in a 0600
// config file. The test runs the product's role setup on roles of its own
// (labtest.Roles), never on the shared lab roles.
func TestEnsureRolesLeastPrivilege(t *testing.T) {
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, labtest.DSN(t))
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close(ctx)
	cfg, path := labtest.Roles(t, admin)
	st, err := os.Stat(path)
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("config file mode %v, want 0600 (err %v)", st.Mode().Perm(), err)
	}
	if !strings.HasPrefix(cfg.Rehearse.User, labtest.TestRolePrefix) || !strings.HasPrefix(cfg.Probe.User, labtest.TestRolePrefix) ||
		len(cfg.Rehearse.Password) < 24 || cfg.Rehearse.Password == cfg.Probe.Password {
		t.Fatalf("config = %+v", cfg)
	}
	check := func() {
		t.Helper()
		for _, role := range []string{cfg.Rehearse.User, cfg.Probe.User} {
			var super, createdb, createrole, repl, bypass, inherit, login bool
			if err := admin.QueryRow(ctx, `SELECT rolsuper, rolcreatedb, rolcreaterole, rolreplication, rolbypassrls, rolinherit, rolcanlogin
			FROM pg_roles WHERE rolname = $1`, role).Scan(&super, &createdb, &createrole, &repl, &bypass, &inherit, &login); err != nil {
				t.Fatal(err)
			}
			if super || createdb || createrole || repl || bypass || inherit || !login {
				t.Errorf("%s: super=%v createdb=%v createrole=%v replication=%v bypassrls=%v inherit=%v login=%v",
					role, super, createdb, createrole, repl, bypass, inherit, login)
			}
			var member int
			if err := admin.QueryRow(ctx, `SELECT count(*) FROM pg_auth_members m JOIN pg_roles r ON r.oid = m.roleid
			WHERE m.member = (SELECT oid FROM pg_roles WHERE rolname = $1)`, role).Scan(&member); err != nil {
				t.Fatal(err)
			}
			if member != 0 {
				t.Errorf("%s is a member of %d roles, want none", role, member)
			}
		}
	}
	check()
	// Repair: a widened role is narrowed again by the next run.
	reh := pgx.Identifier{cfg.Rehearse.User}.Sanitize()
	for _, sql := range []string{"ALTER ROLE " + reh + " CREATEDB INHERIT", "GRANT pg_monitor TO " + reh} {
		if _, err := admin.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	// Idempotent: a second run keeps the stored names and passwords and they still log in.
	again, err := golden.EnsureRoles(ctx, admin, path)
	if err != nil || again != cfg {
		t.Fatalf("second run changed the config: %+v vs %+v (%v)", again, cfg, err)
	}
	check()
	for _, c := range []golden.Credential{cfg.Rehearse, cfg.Probe} {
		lc := admin.Config().Copy()
		lc.User, lc.Password = c.User, c.Password
		conn, err := pgx.ConnectConfig(ctx, lc)
		if err != nil {
			t.Fatalf("%s cannot log in with the stored password: %v", c.User, err)
		}
		_ = conn.Close(ctx)
	}
}
