//go:build integration

package golden_test

import (
	"context"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/pgairlock/pgairlock/lab/golden"
	"github.com/pgairlock/pgairlock/lab/labtest"
)

// The lab roles are least privilege and their passwords live only in a 0600 config file.
func TestEnsureRolesLeastPrivilege(t *testing.T) {
	dsn := os.Getenv("PGAIRLOCK_TEST_DSN")
	if dsn == "" {
		t.Skip("PGAIRLOCK_TEST_DSN not set")
	}
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close(ctx)
	path := labtest.RolesConfigPath()
	cfg, err := golden.EnsureRoles(ctx, admin, path)
	if err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(path)
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("config file mode %v, want 0600 (err %v)", st.Mode().Perm(), err)
	}
	if cfg.Rehearse.User != golden.RehearseRole || cfg.Probe.User != golden.ProbeRole || len(cfg.Rehearse.Password) < 24 || cfg.Rehearse.Password == cfg.Probe.Password {
		t.Fatalf("config = %+v", cfg)
	}
	for _, role := range []string{golden.RehearseRole, golden.ProbeRole} {
		var super, createdb, createrole, repl, bypass, login bool
		if err := admin.QueryRow(ctx, `SELECT rolsuper, rolcreatedb, rolcreaterole, rolreplication, rolbypassrls, rolcanlogin
			FROM pg_roles WHERE rolname = $1`, role).Scan(&super, &createdb, &createrole, &repl, &bypass, &login); err != nil {
			t.Fatal(err)
		}
		if super || createdb || createrole || repl || bypass || !login {
			t.Errorf("%s: super=%v createdb=%v createrole=%v replication=%v bypassrls=%v login=%v", role, super, createdb, createrole, repl, bypass, login)
		}
		var dangerous int
		if err := admin.QueryRow(ctx, `SELECT count(*) FROM pg_auth_members m JOIN pg_roles r ON r.oid = m.roleid
			WHERE m.member = (SELECT oid FROM pg_roles WHERE rolname = $1)`, role).Scan(&dangerous); err != nil {
			t.Fatal(err)
		}
		if dangerous != 0 {
			t.Errorf("%s is a member of %d roles, want none", role, dangerous)
		}
	}
	// Idempotent: a second run keeps the stored passwords and they still log in.
	again, err := golden.EnsureRoles(ctx, admin, path)
	if err != nil || again != cfg {
		t.Fatalf("second run changed the config: %+v vs %+v (%v)", again, cfg, err)
	}
	lc := admin.Config().Copy()
	lc.User, lc.Password = cfg.Rehearse.User, cfg.Rehearse.Password
	c, err := pgx.ConnectConfig(ctx, lc)
	if err != nil {
		t.Fatalf("rehearse role cannot log in with the stored password: %v", err)
	}
	_ = c.Close(ctx)
}
