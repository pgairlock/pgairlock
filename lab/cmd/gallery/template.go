package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/pgairlock/pgairlock/pkg/engine/parse"
	"github.com/pgairlock/pgairlock/pkg/engine/plan"
)

// RowsSetting is the session setting template.sql reads its row count from:
// current_setting('pgairlock.gallery_rows')::bigint.
const RowsSetting = "pgairlock.gallery_rows"

// markerPrefix starts the comment on a complete case template; the rest is
// the recipe hash. The comment is written last, so a database without it
// (an interrupted build) is never reused.
const markerPrefix = "pgairlock gallery template recipe sha256:"

// recipeVersion changes when the build steps below change meaning.
const recipeVersion = "gallery-template/v1"

// buildLockKey serializes gallery template builders on the lab server (a
// session advisory lock; integration test binaries also hold the lab test lock).
var buildLockKey = int64(binary64("pgairlock_gallery_template"))

func binary64(s string) uint64 {
	h := sha256.Sum256([]byte(s))
	var v uint64
	for _, b := range h[:8] {
		v = v<<8 | uint64(b)
	}
	return v >> 1
}

// RecipeHash covers everything that determines the template's content.
func RecipeHash(c *Case) (string, error) {
	b, err := os.ReadFile(filepath.Join(c.Dir, "template.sql"))
	if err != nil {
		return "", err
	}
	h := sha256.New()
	fmt.Fprintf(h, "%s\n%s\n%d\n", recipeVersion, c.Template.Name, c.Template.Rows)
	h.Write(b)
	return hex.EncodeToString(h.Sum(nil)), nil
}

// TemplateResult reports what EnsureTemplate did.
type TemplateResult struct {
	Built    bool
	Duration time.Duration
	Hash     string
}

// EnsureTemplate makes the case template available, following the golden
// template rules: reuse only a database marked datistemplate, not accepting
// connections, whose comment is this recipe's marker; otherwise drop it and
// build into a temporary database, check the probe prerequisites, rename,
// mark it a template and write the marker last. admin is connected to the
// lab maintenance database as the lab admin.
func EnsureTemplate(ctx context.Context, admin *pgx.Conn, c *Case) (TemplateResult, error) {
	start := time.Now()
	hash, err := RecipeHash(c)
	if err != nil {
		return TemplateResult{}, err
	}
	res := TemplateResult{Hash: hash}
	if _, err := admin.Exec(ctx, "SELECT pg_advisory_lock($1)", buildLockKey); err != nil {
		return res, err
	}
	defer func() { _, _ = admin.Exec(context.Background(), "SELECT pg_advisory_unlock($1)", buildLockKey) }()

	name := c.Template.Name
	var isTemplate, allowConn bool
	var comment *string
	err = admin.QueryRow(ctx, `SELECT datistemplate, datallowconn, shobj_description(oid, 'pg_database') FROM pg_database WHERE datname = $1`, name).
		Scan(&isTemplate, &allowConn, &comment)
	switch {
	case err == nil && isTemplate && !allowConn && comment != nil && *comment == markerPrefix+hash:
		res.Duration = time.Since(start)
		return res, nil
	case err == nil:
		if err := dropDatabase(ctx, admin, name); err != nil {
			return res, err
		}
	case !errors.Is(err, pgx.ErrNoRows):
		return res, err
	}
	build := name + "__build"
	if err := dropDatabase(ctx, admin, build); err != nil {
		return res, err
	}
	if err := exec(ctx, admin, "CREATE DATABASE "+ident(build)+" TEMPLATE template0"); err != nil {
		return res, err
	}
	if err := load(ctx, admin, build, c); err != nil {
		_ = dropDatabase(context.Background(), admin, build)
		return res, err
	}
	for _, sql := range []string{
		"ALTER DATABASE " + ident(build) + " RENAME TO " + ident(name),
		"ALTER DATABASE " + ident(name) + " IS_TEMPLATE true ALLOW_CONNECTIONS false",
		"COMMENT ON DATABASE " + ident(name) + " IS " + quote(markerPrefix+hash), // last: the marker
	} {
		if err := exec(ctx, admin, sql); err != nil {
			return res, err
		}
	}
	res.Built, res.Duration = true, time.Since(start)
	return res, nil
}

// load runs template.sql in the build database, vacuums it and checks the
// probe prerequisites on every table the variants touch.
func load(ctx context.Context, admin *pgx.Conn, db string, c *Case) error {
	recipe, err := os.ReadFile(filepath.Join(c.Dir, "template.sql"))
	if err != nil {
		return err
	}
	cfg := admin.Config().Copy()
	cfg.Database = db
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return err
	}
	defer conn.Close(context.Background())
	if err := exec(ctx, conn, "SET "+RowsSetting+" = "+quote(strconv.FormatInt(c.Template.Rows, 10))); err != nil {
		return err
	}
	if err := exec(ctx, conn, string(recipe)); err != nil {
		return fmt.Errorf("gallery case %s: template.sql: %w", c.ID, err)
	}
	if err := exec(ctx, conn, "VACUUM ANALYZE"); err != nil {
		return err
	}
	tables, err := touchedTables(c)
	if err != nil {
		return err
	}
	return CheckProbePrerequisites(ctx, conn, c.ID, tables)
}

// touchedTables are the subjects of every statement of the case's migration files.
func touchedTables(c *Case) ([]string, error) {
	var out []string
	for _, v := range []*Variant{c.Incident, c.Fixed} {
		files := []string{v.File}
		if v.Undo != nil {
			files = append(files, *v.Undo)
		}
		for _, f := range files {
			b, err := os.ReadFile(filepath.Join(c.Dir, f))
			if err != nil {
				return nil, err
			}
			for _, s := range plan.Build(parse.ParseFile(f, string(b))).Subjects() {
				if !slices.Contains(out, s) {
					out = append(out, s)
				}
			}
		}
	}
	return out, nil
}

// CheckProbePrerequisites requires, on every subject that is an existing
// table, an integer-compatible single-column primary key id and the
// sentinel row id = 0 the probes read and update. Subjects that do not
// resolve to a table (indexes, tables the migration creates) are skipped.
func CheckProbePrerequisites(ctx context.Context, conn *pgx.Conn, caseID string, subjects []string) error {
	var errs []error
	for _, s := range subjects {
		var oid *uint32
		if err := conn.QueryRow(ctx, `SELECT c.oid FROM pg_class c WHERE c.oid = to_regclass($1) AND c.relkind IN ('r', 'p')`, s).Scan(&oid); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				continue
			}
			return err
		}
		var pkOK bool
		err := conn.QueryRow(ctx, `
SELECT EXISTS (
  SELECT 1 FROM pg_index i
  JOIN pg_attribute a ON a.attrelid = i.indrelid AND a.attnum = i.indkey[0]
  WHERE i.indrelid = $1 AND i.indisprimary AND i.indnkeyatts = 1
    AND a.attname = 'id' AND a.atttypid IN ('int2'::regtype, 'int4'::regtype, 'int8'::regtype))`, *oid).Scan(&pkOK)
		if err != nil {
			return err
		}
		if !pkOK {
			errs = append(errs, fmt.Errorf("gallery case %s: table %s has no integer primary key id (probe prerequisite)", caseID, s))
			continue
		}
		var sentinel bool
		if err := conn.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM "+qualified(s)+" WHERE id = 0)").Scan(&sentinel); err != nil {
			return err
		}
		if !sentinel {
			errs = append(errs, fmt.Errorf("gallery case %s: table %s has no sentinel row id = 0 (probe prerequisite)", caseID, s))
		}
	}
	return errors.Join(errs...)
}

func dropDatabase(ctx context.Context, admin *pgx.Conn, name string) error {
	var exists bool
	if err := admin.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = $1)`, name).Scan(&exists); err != nil || !exists {
		return err
	}
	if err := exec(ctx, admin, "ALTER DATABASE "+ident(name)+" IS_TEMPLATE false"); err != nil {
		return err
	}
	return exec(ctx, admin, "DROP DATABASE "+ident(name)+" WITH (FORCE)")
}

func exec(ctx context.Context, conn *pgx.Conn, sql string) error {
	_, err := conn.PgConn().Exec(ctx, sql).ReadAll()
	return err
}

func ident(s string) string { return pgx.Identifier{s}.Sanitize() }

// qualified quotes a schema-qualified subject such as public.events.
func qualified(s string) string {
	for i := 0; i < len(s); i++ {
		if s[i] == '.' {
			return pgx.Identifier{s[:i], s[i+1:]}.Sanitize()
		}
	}
	return ident(s)
}

func quote(s string) string {
	out := []byte{'\''}
	for i := 0; i < len(s); i++ {
		if s[i] == '\'' {
			out = append(out, '\'')
		}
		out = append(out, s[i])
	}
	return string(append(out, '\''))
}
