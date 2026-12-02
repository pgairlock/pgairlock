//go:build integration

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/pgairlock/pgairlock/lab/labtest"
	"github.com/pgairlock/pgairlock/pkg/engine/rehearse"
	"github.com/pgairlock/pgairlock/pkg/proof"
	"github.com/pgairlock/pgairlock/schema"
)

func TestMain(m *testing.M) { labtest.Main(m) }

// labAdmin connects to the test server from PGAIRLOCK_TEST_DSN, loopback only.
func labAdmin(t *testing.T) *pgx.Conn {
	t.Helper()
	dsn := labtest.DSN(t)
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	if h := cfg.Host; h != "127.0.0.1" && h != "localhost" && h != "::1" {
		t.Fatalf("refusing non-loopback test host %q", h)
	}
	ctx := context.Background()
	a, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.Close(ctx) })
	return a
}

// engineRehearser rehearses with the real engine on the case template, with
// per-test least-privilege roles, and checks the proof is well formed.
func engineRehearser(t *testing.T, a *pgx.Conn) Rehearser {
	lc, _ := labtest.Roles(t, a)
	roles := &rehearse.Roles{Rehearse: rehearse.Credential(lc.Rehearse), Probe: rehearse.Credential(lc.Probe)}
	return func(ctx context.Context, r Run) (proof.Proof, error) {
		start := time.Now()
		res, err := rehearse.Run(ctx, rehearse.Options{Admin: a, Roles: roles, Template: r.Template, BudgetMS: r.BudgetMS,
			Forward: r.Forward, Undo: r.Undo, OldQueries: r.Queries})
		if err != nil {
			return proof.Proof{}, err
		}
		p := res.Proof
		b, _ := json.Marshal(p)
		if err := schema.Validate("proof.v1.json", b); err != nil {
			return p, fmt.Errorf("proof does not validate: %w", err)
		}
		if got := proof.ComputeVerdict(p); got != p.Verdict {
			return p, fmt.Errorf("stored verdict %s, computed %s", p.Verdict, got)
		}
		t.Logf("%s %s run %d: verdict %s in %v", r.Case, r.Variant, r.N, p.Verdict, time.Since(start).Round(time.Millisecond))
		for _, at := range p.Attacks {
			t.Logf("  attack %s %s: %s", at.ID, at.Status, at.Report)
		}
		for _, o := range p.Observations {
			if o.Type == proof.ObsProbeLockWait && o.LowerBoundMS != nil {
				t.Logf("  %s %s %s %s: lock wait [%s, %v] ms", o.ID, o.Type, o.Probe, o.Subject, o.LowerBoundMS, o.UpperBoundMS)
			}
		}
		return p, nil
	}
}

// artifacts writes every proof under the test's artifact directory (kept with -artifacts).
func artifacts(t *testing.T) Sink {
	dir := t.ArtifactDir()
	return func(r Run, p proof.Proof) {
		b, err := json.MarshalIndent(p, "", "  ")
		if err == nil {
			err = os.WriteFile(filepath.Join(dir, fmt.Sprintf("%s-%s-run%d.json", r.Case, r.Variant, r.N)), b, 0o644)
		}
		if err != nil {
			t.Errorf("writing proof artifact: %v", err)
		}
	}
}

// G-AC1, G-AC2: every reproducible case is still caught and its fix is green.
func TestGallery(t *testing.T) {
	cases, err := LoadAll(filepath.Join("..", "..", "gallery"))
	if err != nil {
		t.Fatal(err)
	}
	a := labAdmin(t)
	reh := engineRehearser(t, a)
	for _, c := range cases {
		t.Run(c.ID, func(t *testing.T) {
			if !c.Reproducible {
				t.Skipf("page only: %s", c.WhyNot)
			}
			ctx := context.Background()
			tr, err := EnsureTemplate(ctx, a, c)
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("template %s (%d rows): built=%v in %v", c.Template.Name, c.Template.Rows, tr.Built, tr.Duration.Round(time.Millisecond))
			for _, e := range Check(ctx, c, reh, artifacts(t)) {
				t.Error(e)
			}
		})
	}
}

// tinyCase writes a small case into a temp dir; template is its template.sql.
func tinyCase(t *testing.T, template string) *Case {
	t.Helper()
	yaml := strings.NewReplacer("gallery_demo", "gallery_it_tiny", "rows: 1000", "rows: 100").Replace(validCaseYAML)
	dir := writeCase(t, yaml, baseFiles...)
	if err := os.WriteFile(filepath.Join(dir, "template.sql"), []byte(template), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := LoadCase(dir)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

const tinyTemplate = "CREATE TABLE events (id bigint PRIMARY KEY, kind text);\n" +
	"INSERT INTO events SELECT g, 'k' || g % 5 FROM generate_series(0, current_setting('pgairlock.gallery_rows')::bigint) g;\n"

func dbState(t *testing.T, a *pgx.Conn, name string) (exists, isTemplate, allowConn bool, comment string) {
	t.Helper()
	var c *string
	err := a.QueryRow(context.Background(), `SELECT datistemplate, datallowconn, shobj_description(oid, 'pg_database') FROM pg_database WHERE datname = $1`, name).
		Scan(&isTemplate, &allowConn, &c)
	if err == pgx.ErrNoRows {
		return false, false, false, ""
	}
	if err != nil {
		t.Fatal(err)
	}
	if c != nil {
		comment = *c
	}
	return true, isTemplate, allowConn, comment
}

// The template is built, marked and reused only while its marker matches.
func TestGalleryTemplate_BuildMarkReuse(t *testing.T) {
	a := labAdmin(t)
	ctx := context.Background()
	c := tinyCase(t, tinyTemplate)
	t.Cleanup(func() { _ = dropDatabase(context.Background(), a, c.Template.Name) })
	r, err := EnsureTemplate(ctx, a, c)
	if err != nil || !r.Built {
		t.Fatalf("first build: %+v, %v", r, err)
	}
	exists, isT, allow, comment := dbState(t, a, c.Template.Name)
	if !exists || !isT || allow || comment != markerPrefix+r.Hash {
		t.Fatalf("template state exists=%v template=%v allowconn=%v comment=%q", exists, isT, allow, comment)
	}
	if b, _, _, _ := dbState(t, a, c.Template.Name+"__build"); b {
		t.Fatal("temporary build database left behind")
	}
	if r, err := EnsureTemplate(ctx, a, c); err != nil || r.Built {
		t.Fatalf("matching marker was not reused: %+v, %v", r, err)
	}
}

// G-AC3d: a template without the recipe marker (an interrupted build) or with
// another recipe's marker is dropped and rebuilt, never reused.
func TestGalleryTemplate_RebuildsWithoutMarker(t *testing.T) {
	a := labAdmin(t)
	ctx := context.Background()
	c := tinyCase(t, tinyTemplate)
	t.Cleanup(func() { _ = dropDatabase(context.Background(), a, c.Template.Name) })
	if _, err := EnsureTemplate(ctx, a, c); err != nil {
		t.Fatal(err)
	}
	for _, tamper := range []string{
		"COMMENT ON DATABASE gallery_it_tiny IS NULL",
		"COMMENT ON DATABASE gallery_it_tiny IS '" + markerPrefix + "0000'",
		"ALTER DATABASE gallery_it_tiny IS_TEMPLATE false",
	} {
		if err := exec(ctx, a, tamper); err != nil {
			t.Fatal(err)
		}
		r, err := EnsureTemplate(ctx, a, c)
		if err != nil || !r.Built {
			t.Fatalf("after %q: not rebuilt: %+v, %v", tamper, r, err)
		}
		if _, isT, allow, comment := dbState(t, a, c.Template.Name); !isT || allow || comment != markerPrefix+r.Hash {
			t.Fatalf("after %q: rebuilt template not marked", tamper)
		}
	}
}

// G-AC3b: a touched table without the sentinel row fails before rehearsal,
// naming the table, and leaves no usable template.
func TestGalleryTemplate_MissingSentinel(t *testing.T) {
	a := labAdmin(t)
	ctx := context.Background()
	c := tinyCase(t, strings.Replace(tinyTemplate, "generate_series(0,", "generate_series(1,", 1))
	t.Cleanup(func() { _ = dropDatabase(context.Background(), a, c.Template.Name) })
	_, err := EnsureTemplate(ctx, a, c)
	if err == nil || !strings.Contains(err.Error(), "public.events has no sentinel row id = 0") {
		t.Fatalf("err = %v, want a missing-sentinel error naming public.events", err)
	}
	for _, db := range []string{c.Template.Name, c.Template.Name + "__build"} {
		if exists, _, _, _ := dbState(t, a, db); exists {
			t.Fatalf("database %s left after a failed build", db)
		}
	}
}
