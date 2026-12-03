//go:build integration

package cli

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/pgairlock/pgairlock/lab/golden"
	"github.com/pgairlock/pgairlock/lab/labtest"
)

func TestMain(m *testing.M) { labtest.Main(m) }

func TestLabInit_BuildsTemplateAndRoles(t *testing.T) {
	dsn := labtest.DSN(t)
	pc, err := pgx.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(golden.LabPortEnv, fmt.Sprint(pc.Port))
	// lab init repairs the roles named in an existing config file: this test's
	// own roles, never the shared lab roles.
	admin, err := pgx.Connect(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close(context.Background())
	want, cfg := labtest.Roles(t, admin)
	var out, errb bytes.Buffer
	code := Run(context.Background(), []string{"lab", "init", "--dsn", dsn, "--template", "pgairlock_golden_cli", "--force", "--lab-config", cfg}, Deps{Stdout: &out, Stderr: &errb, OSUser: "op", Getenv: func(string) string { return "" }, Stdin: io.NopCloser(&bytes.Buffer{})})
	if code != 0 {
		t.Fatalf("exit %d: %s %s", code, out.String(), errb.String())
	}
	defer func() {
		if _, err := admin.Exec(context.Background(), "ALTER DATABASE pgairlock_golden_cli IS_TEMPLATE false"); err != nil {
			t.Error(err)
		}
		if _, err := admin.Exec(context.Background(), "DROP DATABASE pgairlock_golden_cli"); err != nil {
			t.Error(err)
		}
	}()
	lc, err := golden.LoadLabConfig(cfg)
	if err != nil || lc != want {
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
	// Use the actual CLI defaults above, rather than a reduced test fixture.
	readLabTemplate(t, a, "pgairlock_golden_cli", func(c *pgx.Conn) {
		for table, minimum := range map[string]int64{"customers": 50_000, "customer_interactions": 2_000_000} {
			var count int64
			err := c.QueryRow(context.Background(), "SELECT count(*) FROM "+pgx.Identifier{table}.Sanitize()+" WHERE id <> $1", golden.SentinelID).Scan(&count)
			if err != nil || count < minimum {
				t.Fatalf("%s rows = %d (%v), want at least %d", table, count, err, minimum)
			}
		}
	})
}

// Read the sealed template briefly, restoring its connection policy afterwards.
func readLabTemplate(t *testing.T, admin *pgx.Conn, db string, read func(*pgx.Conn)) {
	t.Helper()
	ctx := context.Background()
	ident := pgx.Identifier{db}.Sanitize()
	if _, err := admin.Exec(ctx, "ALTER DATABASE "+ident+" ALLOW_CONNECTIONS true"); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, err := admin.Exec(ctx, "ALTER DATABASE "+ident+" ALLOW_CONNECTIONS false"); err != nil {
			t.Error(err)
		}
	}()
	cfg := admin.Config().Copy()
	cfg.Database = db
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	read(conn)
}

func TestLabInitRefusesWithoutForceAndPreservesTemplate(t *testing.T) {
	ctx := context.Background()
	dsn := labtest.DSN(t)
	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close(ctx)
	t.Setenv(golden.LabPortEnv, fmt.Sprint(admin.Config().Port))
	const db = "pgairlock_golden_cli_refusal"
	// Never replace a pre-existing database during test setup.
	if _, err := golden.Generate(ctx, admin, golden.Options{Database: db, Customers: 10, Interactions: 100, Seed: 42}); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, err := admin.Exec(ctx, "ALTER DATABASE "+db+" IS_TEMPLATE false"); err != nil {
			t.Error(err)
		}
		if _, err := admin.Exec(ctx, "DROP DATABASE "+db); err != nil {
			t.Error(err)
		}
	}()
	snapshot := func() (uint32, string) {
		var oid uint32
		var template, allow bool
		if err := admin.QueryRow(ctx, "SELECT oid, datistemplate, datallowconn FROM pg_database WHERE datname=$1", db).Scan(&oid, &template, &allow); err != nil {
			t.Fatal(err)
		}
		if !template || allow {
			t.Fatalf("template flags = %v/%v, want true/false", template, allow)
		}
		var digest string
		readLabTemplate(t, admin, db, func(c *pgx.Conn) {
			if err := c.QueryRow(ctx, `SELECT md5(
    (SELECT string_agg(c::text, '|' ORDER BY id) FROM customers c) ||
    (SELECT string_agg(i::text, '|' ORDER BY id) FROM customer_interactions i))`).Scan(&digest); err != nil {
				t.Fatal(err)
			}
		})
		return oid, digest
	}
	oid, digest := snapshot()
	_, cfg := labtest.Roles(t, admin)
	var out, errb bytes.Buffer
	code := Run(ctx, []string{"lab", "init", "--dsn", dsn, "--template", db,
		"--rows", "200", "--customers", "20", "--seed", "99", "--lab-config", cfg},
		Deps{Stdout: &out, Stderr: &errb, OSUser: "op", Getenv: func(string) string { return "" }})
	if code == 0 || !strings.Contains(errb.String(), golden.ErrExists.Error()) {
		t.Fatalf("exit %d, stdout %q, stderr %q; want nonzero and refusal", code, out.String(), errb.String())
	}
	if afterOID, afterDigest := snapshot(); afterOID != oid || afterDigest != digest {
		t.Fatalf("refusal changed template: OID %d -> %d, digest %s -> %s", oid, afterOID, digest, afterDigest)
	}
}

// Issue #277: plain lab init repairs the roles and the config beside a sealed template and leaves the
// template alone; an unsealed (incomplete) one is refused before anything changes.
func TestLabInitRepairsRolesOnlyBesideSealedTemplate(t *testing.T) {
	ctx := context.Background()
	dsn := labtest.DSN(t)
	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close(ctx)
	t.Setenv(golden.LabPortEnv, fmt.Sprint(admin.Config().Port))
	const db = "pgairlock_golden_cli_repair"
	exec := func(sql string) {
		t.Helper()
		if _, err := admin.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	// Never replace a pre-existing database during test setup.
	if _, err := golden.Generate(ctx, admin, golden.Options{Database: db, Customers: 10, Interactions: 100, Seed: 42}); err != nil {
		t.Fatal(err)
	}
	defer func() {
		exec("ALTER DATABASE " + db + " IS_TEMPLATE false")
		exec("DROP DATABASE " + db)
	}()
	for _, tc := range []struct {
		name, alter string
		repaired    bool
	}{
		{"sealed", "IS_TEMPLATE true ALLOW_CONNECTIONS false", true},
		{"not a template", "IS_TEMPLATE false ALLOW_CONNECTIONS false", false},
		{"accepts connections", "IS_TEMPLATE true ALLOW_CONNECTIONS true", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			exec("ALTER DATABASE " + db + " " + tc.alter)
			want, cfg := labtest.Roles(t, admin)
			exec("ALTER ROLE " + pgx.Identifier{want.Rehearse.User}.Sanitize() + " CREATEDB PASSWORD 'other'")
			if err := os.Chmod(cfg, 0o644); err != nil {
				t.Fatal(err)
			}
			// xmin changes with every ALTER DATABASE, the OID with a rebuild.
			state := func() (s string) {
				t.Helper()
				if err := admin.QueryRow(ctx, "SELECT oid::text || '/' || xmin::text FROM pg_database WHERE datname = $1", db).Scan(&s); err != nil {
					t.Fatal(err)
				}
				return s
			}
			before := state()
			var out, errb bytes.Buffer
			code := Run(ctx, []string{"lab", "init", "--dsn", dsn, "--template", db, "--lab-config", cfg},
				Deps{Stdout: &out, Stderr: &errb, OSUser: "op", Getenv: func(string) string { return "" }})
			if after := state(); after != before {
				t.Errorf("template changed: %s -> %s", before, after)
			}
			if tc.repaired != (code == 0) {
				t.Fatalf("exit %d, want repaired=%v: %s%s", code, tc.repaired, out.String(), errb.String())
			}
			if !tc.repaired && !strings.Contains(errb.String(), golden.ErrExists.Error()) {
				t.Errorf("stderr %q, want the refusal to name --force", errb.String())
			}
			if lc, err := golden.LoadLabConfig(cfg); err != nil || lc != want {
				t.Errorf("config = %+v (%v), want its roles and passwords kept", lc, err)
			}
			st, err := os.Stat(cfg)
			if err != nil {
				t.Fatal(err)
			}
			if got := st.Mode().Perm() == 0o600; got != tc.repaired {
				t.Errorf("config mode %v, want repaired=%v", st.Mode().Perm(), tc.repaired)
			}
			if p := roleProblem(ctx, pgxLab{admin}, want.Rehearse); (p == "") != tc.repaired {
				t.Errorf("role problem = %q, want repaired=%v", p, tc.repaired)
			}
		})
	}
}
