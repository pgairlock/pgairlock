package labtest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"path/filepath"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/pgairlock/pgairlock/lab/golden"
)

// TestRolePrefix starts the name of every role Roles creates.
const TestRolePrefix = "pgairlock_test_"

// Roles creates least-privilege lab roles for this test only, through the
// product's own golden.EnsureRolesNamed (same attributes, revoked memberships,
// generated passwords, 0600 config file), and returns their config and the
// config file path (in t.TempDir). The names are pgairlock_test_rehearse_<rand>
// and pgairlock_test_probe_<rand>: tests never alter the shared lab roles
// golden.RehearseRole and golden.ProbeRole, whose passwords live in
// ~/.config/pgairlock/lab.json. The roles are dropped when the test ends,
// whether it passes or fails; whatever they still own is reassigned to the
// admin role first.
func Roles(t testing.TB, admin *pgx.Conn) (golden.LabConfig, string) {
	t.Helper()
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	suffix := hex.EncodeToString(b)
	rehearse, probe := TestRolePrefix+"rehearse_"+suffix, TestRolePrefix+"probe_"+suffix
	connCfg := admin.Config().Copy()
	t.Cleanup(func() { dropRoles(t, connCfg, rehearse, probe) })
	path := filepath.Join(t.TempDir(), "lab.json")
	cfg, err := golden.EnsureRolesNamed(context.Background(), admin, path, rehearse, probe)
	if err != nil {
		t.Fatal(err)
	}
	return cfg, path
}

// dropRoles reassigns and drops what the roles own or were granted in every
// database that depends on them, then drops the roles. It uses its own
// connections, so it works after the test closed its admin connection.
func dropRoles(t testing.TB, cfg *pgx.ConnConfig, roles ...string) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	c, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		t.Errorf("drop test roles %v: connect: %v", roles, err)
		return
	}
	defer c.Close(ctx)
	var present []string
	rows, err := c.Query(ctx, `SELECT rolname FROM pg_roles WHERE rolname = ANY($1) ORDER BY rolname`, roles)
	if err == nil {
		present, err = pgx.CollectRows(rows, pgx.RowTo[string])
	}
	if err != nil {
		t.Errorf("drop test roles %v: %v", roles, err)
		return
	}
	if len(present) == 0 {
		return
	}
	idents := ""
	for i, r := range present {
		if i > 0 {
			idents += ", "
		}
		idents += pgx.Identifier{r}.Sanitize()
	}
	// The current database and every database holding objects or privileges of the roles.
	rows, err = c.Query(ctx, `SELECT current_database() UNION
		SELECT d.datname FROM pg_shdepend s JOIN pg_database d ON d.oid = s.dbid
		WHERE s.refclassid = 'pg_authid'::regclass AND s.refobjid IN (SELECT oid FROM pg_roles WHERE rolname = ANY($1))`, present)
	var dbs []string
	if err == nil {
		dbs, err = pgx.CollectRows(rows, pgx.RowTo[string])
	}
	if err != nil {
		t.Errorf("drop test roles %v: databases: %v", present, err)
		return
	}
	for _, db := range dbs {
		dc := cfg.Copy()
		dc.Database = db
		conn, err := pgx.ConnectConfig(ctx, dc)
		if err != nil {
			t.Errorf("drop test roles %v: connect %s: %v", present, db, err)
			continue
		}
		for _, sql := range []string{"REASSIGN OWNED BY " + idents + " TO CURRENT_USER", "DROP OWNED BY " + idents} {
			if _, err := conn.Exec(ctx, sql); err != nil {
				t.Errorf("drop test roles in %s: %s: %v", db, sql, err)
			}
		}
		_ = conn.Close(ctx)
	}
	if _, err := c.Exec(ctx, "DROP ROLE IF EXISTS "+idents); err != nil {
		t.Errorf("drop test roles: %v", err)
	}
}
