package prisma

import (
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/pgairlock/pgairlock/pkg/engine/plan"
	"github.com/pgairlock/pgairlock/pkg/engine/script"
	"github.com/pgairlock/pgairlock/pkg/engine/source"
)

// shape renders a script as one line per segment: "tx" or "autocommit",
// then each batch as path:line of its first statement and, for a batch of
// several statements, "+<n>".
func shape(sc script.Script) []string {
	var out []string
	for _, seg := range sc.Segments {
		s := "autocommit"
		if seg.Tx {
			s = "tx"
		}
		for _, b := range seg.Batches {
			o := b.Statements[0].Origin
			s += " " + o.Path + ":" + strconv.Itoa(o.Line)
			if len(b.Statements) > 1 {
				s += "+" + strconv.Itoa(len(b.Statements)-1)
			}
		}
		out = append(out, s)
	}
	return out
}

func mustLoad(t *testing.T, o source.Options) source.Result {
	t.Helper()
	r, err := Adapter{}.Load(o)
	if err != nil {
		t.Fatalf("%s: %v", o.Dir, err)
	}
	if err := r.Script.Validate(); err != nil {
		t.Fatalf("%s: invalid script: %v", o.Dir, err)
	}
	if p := plan.BuildScript(r.Script, plan.Options{}); len(p.Statements) != len(r.Script.Statements()) {
		t.Fatalf("%s: plan has %d statements, script %d", o.Dir, len(p.Statements), len(r.Script.Statements()))
	}
	return r
}

func wantShape(t *testing.T, r source.Result, want ...string) {
	t.Helper()
	if got := shape(r.Script); !reflect.DeepEqual(got, want) {
		t.Errorf("segments:\n got %q\nwant %q", got, want)
	}
}

func wantSemanticsError(t *testing.T, err error, path string, line int, reason string) {
	t.Helper()
	se, ok := source.AsSemantics(err)
	if !ok {
		t.Fatalf("error %v, want a *source.SemanticsError", err)
	}
	if se.Path != path || se.Line != line || !strings.Contains(se.Reason, reason) {
		t.Errorf("error %q at %s:%d, want reason containing %q at %s:%d", se.Reason, se.Path, se.Line, reason, path, line)
	}
}

const (
	initDir  = "20261202083221_init"
	indexDir = "20261202083225_index_account"
)

// M-AC2: from 7.4.0 every statement is its own call in autocommit, so a
// CREATE INDEX CONCURRENTLY next to another statement succeeds (verified with
// prisma 7.4.0 and 7.10.1).
func TestAdapterPrisma_SplitsFrom74(t *testing.T) {
	for _, v := range []string{"7.4.0", "7.10.1"} {
		r := mustLoad(t, source.Options{Dir: filepath.Join("testdata", "cic_mixed"), ToolVersion: v})
		wantShape(t, r,
			"autocommit "+initDir+"/migration.sql:2",
			"autocommit "+indexDir+"/migration.sql:2 "+indexDir+"/migration.sql:5")
		if r.Source.Config["statements"] != "one call per statement" {
			t.Errorf("%s: config %v", v, r.Source.Config)
		}
	}
}

// M-AC2: before 7.4.0 a file is one call, one implicit transaction: the same
// file fails with 25001 (verified with prisma 7.3.0); a lone CIC succeeds.
func TestAdapterPrisma_WholeFileBefore74(t *testing.T) {
	r := mustLoad(t, source.Options{Dir: filepath.Join("testdata", "cic_mixed"), ToolVersion: "7.3.0"})
	wantShape(t, r,
		"autocommit "+initDir+"/migration.sql:2",
		"autocommit "+indexDir+"/migration.sql:2+1")
	if b := r.Script.Segments[1].Batches[0]; !strings.Contains(b.SQL, "-- AlterTable") || len(b.Statements) != 2 {
		t.Errorf("batch %q: want the whole file text", b.SQL)
	}
	r = mustLoad(t, source.Options{Dir: filepath.Join("testdata", "cic_alone"), ToolVersion: "7.3"})
	wantShape(t, r, "autocommit "+initDir+"/migration.sql:2", "autocommit "+indexDir+"/migration.sql:2")
}

func TestAdapterPrisma_SourceMetadata(t *testing.T) {
	r := mustLoad(t, source.Options{Dir: filepath.Join("testdata", "cic_mixed"), ToolVersion: "7.10.1"})
	s := r.Source
	if s.Tool != "prisma" || s.ToolVersion != "7.10.1" || s.VersionSource != "flag" || len(s.Facts) != 0 {
		t.Errorf("source %+v", s)
	}
	if !reflect.DeepEqual(s.Pending, []string{initDir, indexDir}) {
		t.Errorf("pending %v", s.Pending)
	}
	var paths []string
	for _, f := range s.Files {
		paths = append(paths, f.Path)
		if len(f.SHA256) != 64 {
			t.Errorf("file %+v", f)
		}
	}
	if want := []string{initDir + "/migration.sql", indexDir + "/migration.sql", "migration_lock.toml"}; !reflect.DeepEqual(paths, want) {
		t.Errorf("files %v, want %v", paths, want)
	}
}

func TestAdapterPrisma_PendingAfter(t *testing.T) {
	r := mustLoad(t, source.Options{Dir: filepath.Join("testdata", "cic_mixed"), ToolVersion: "7.10.1", Pending: source.Pending{After: initDir}})
	if !reflect.DeepEqual(r.Source.Pending, []string{indexDir}) || len(r.Script.Segments) != 1 {
		t.Errorf("pending %v", r.Source.Pending)
	}
	_, err := Adapter{}.Load(source.Options{Dir: filepath.Join("testdata", "cic_mixed"), ToolVersion: "7.10.1", Pending: source.Pending{After: "nope"}})
	wantSemanticsError(t, err, "", 0, "no migration directory")
}

// The version comes from the nearest lockfile when not declared; a declared
// version that disagrees with it is rejected.
func TestAdapterPrisma_VersionFromLockfile(t *testing.T) {
	root := t.TempDir()
	write(t, root, ".git", "")
	write(t, root, "package-lock.json", `{"lockfileVersion":3,"packages":{"node_modules/prisma":{"version":"7.3.0"}}}`)
	dir := filepath.Join(root, "prisma", "migrations")
	write(t, dir, "migration_lock.toml", "provider = \"postgresql\"\n")
	write(t, dir, "20260101000000_a/migration.sql", "ALTER TABLE t ADD COLUMN c int;\nCREATE INDEX CONCURRENTLY i ON t (c);\n")
	r := mustLoad(t, source.Options{Dir: dir})
	if r.Source.ToolVersion != "7.3.0" || r.Source.VersionSource != "../../package-lock.json" {
		t.Errorf("source %+v", r.Source)
	}
	wantShape(t, r, "autocommit 20260101000000_a/migration.sql:1+1")
	if r.Source.Files[0].Path != "../../package-lock.json" {
		t.Errorf("files %+v", r.Source.Files)
	}
	_, err := Adapter{}.Load(source.Options{Dir: dir, ToolVersion: "7.10.1"})
	wantSemanticsError(t, err, "../../package-lock.json", 0, "7.3.0")
}

// M-AC6: versions and layouts outside the supported range fail closed.
func TestAdapterPrisma_RejectsVersions(t *testing.T) {
	dir := filepath.Join("testdata", "cic_mixed")
	for v, reason := range map[string]string{
		"":             "--tool-version",
		"8.0.0-rc.36":  "Prisma 8",
		"8.1.0":        "Prisma 8",
		"6.19.0":       "not supported",
		"7.11.0":       "not supported",
		"7":            "minor",
		"7.4.0-dev.12": "pre-release",
	} {
		root := t.TempDir() // no lockfile above: only the flag counts
		write(t, root, ".git", "")
		copyDir(t, dir, root)
		_, err := Adapter{}.Load(source.Options{Dir: root, ToolVersion: v})
		wantSemanticsError(t, err, "", 0, reason)
	}
}

func TestAdapterPrisma_RejectsLayout(t *testing.T) {
	cases := []struct {
		name  string
		files map[string]string
		path  string
		why   string
	}{
		{"no lock", map[string]string{"20260101000000_a/migration.sql": "SELECT 1;\n"}, "migration_lock.toml", "missing"},
		{"provider", map[string]string{"migration_lock.toml": "provider = \"cockroachdb\"\n", "20260101000000_a/migration.sql": "SELECT 1;\n"},
			"migration_lock.toml", "cockroachdb"},
		{"no migration.sql", map[string]string{"migration_lock.toml": "provider = \"postgresql\"\n", "20260101000000_a/migration.ts": "x"},
			"20260101000000_a", "migration.sql"},
		{"uppercase", map[string]string{"migration_lock.toml": "provider = \"postgresql\"\n", "20260101000000_Init/migration.sql": "SELECT 1;\n"},
			"20260101000000_Init", "localeCompare"},
		// ICU sorts "_" before digits, bytes after: 13-digit vs 14-digit timestamps.
		{"underscore vs digit", map[string]string{"migration_lock.toml": "provider = \"postgresql\"\n",
			"2026010100000_x/migration.sql": "SELECT 1;\n", "20260101000000_y/migration.sql": "SELECT 1;\n"},
			"20260101000000_y", "locale"},
		// Same timestamp, names differ in a letter: the order depends on the locale.
		{"same timestamp", map[string]string{"migration_lock.toml": "provider = \"postgresql\"\n",
			"20260101000000_a/migration.sql": "SELECT 1;\n", "20260101000000_b/migration.sql": "SELECT 1;\n"},
			"20260101000000_a", "locale"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			for n, s := range c.files {
				write(t, dir, n, s)
			}
			_, err := Adapter{}.Load(source.Options{Dir: dir, ToolVersion: "7.10.1"})
			wantSemanticsError(t, err, c.path, 0, c.why)
		})
	}
}

// Directory names that differ first in a digit sort the same under bytes and
// localeCompare in every locale.
func TestAdapterPrisma_OrderByTimestamp(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "migration_lock.toml", "provider = \"postgresql\"\n")
	for _, n := range []string{"20260201000000_b", "20260101000000_z_1", "20260101000001_a"} {
		write(t, dir, n+"/migration.sql", "SELECT 1;\n")
	}
	r := mustLoad(t, source.Options{Dir: dir, ToolVersion: "7.10.1"})
	if want := []string{"20260101000000_z_1", "20260101000001_a", "20260201000000_b"}; !reflect.DeepEqual(r.Source.Pending, want) {
		t.Errorf("pending %v, want %v", r.Source.Pending, want)
	}
}

// M-AC6: from 7.4.0 a file outside the support boundary is rejected with its
// path and line, because Prisma's parser may fail on it and send the whole
// file as one call.
func TestAdapterPrisma_RejectsOutsideBoundary(t *testing.T) {
	for name, c := range map[string]struct {
		sql  string
		line int
		why  string
	}{
		"dollar":    {"SELECT 1;\nSELECT $x$a;b$x$;\n", 2, "dollar-quoted"},
		"do":        {"SELECT 1;\n\nDO 'BEGIN NULL; END';\n", 3, "DO"},
		"function":  {"CREATE OR REPLACE FUNCTION f() RETURNS int LANGUAGE sql RETURN 1;\n", 1, "CREATE FUNCTION"},
		"procedure": {"CREATE PROCEDURE p() LANGUAGE sql BEGIN ATOMIC SELECT 1; END;\n", 1, "CREATE PROCEDURE"},
		"trigger":   {"SELECT 1;\nCREATE CONSTRAINT TRIGGER t AFTER INSERT ON x FOR EACH ROW EXECUTE FUNCTION f();\n", 2, "CREATE TRIGGER"},
		"copy":      {"COPY t FROM '/tmp/x';\n", 1, "COPY"},
		"meta":      {"SELECT 1;\n  \\set x 1\n", 2, "psql meta-command"},
		"parse":     {"SELECT 1;\nCREATE TABLE (;\n", 2, "cannot parse"},
		"not utf8":  {"SELECT '\xff';\n", 0, "UTF-8"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			write(t, dir, "migration_lock.toml", "provider = \"postgresql\"\n")
			write(t, dir, "20260101000000_a/migration.sql", c.sql)
			_, err := Adapter{}.Load(source.Options{Dir: dir, ToolVersion: "7.10.1"})
			wantSemanticsError(t, err, "20260101000000_a/migration.sql", c.line, c.why)
		})
	}
}

// Dollar signs inside strings, quoted identifiers and comments, and
// positional parameters, are not dollar quotes.
func TestAdapterPrisma_BoundaryIgnoresQuotedDollars(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "migration_lock.toml", "provider = \"postgresql\"\n")
	write(t, dir, "20260101000000_a/migration.sql", "-- costs $$\nCOMMENT ON TABLE t IS 'a $$ b';\nALTER TABLE \"t$x$\" ADD COLUMN c int; /* $q$ */\n")
	mustLoad(t, source.Options{Dir: dir, ToolVersion: "7.10.1"})
	// Review of #301: a backslash-escaped quote inside an escape string does not end it.
	dir = t.TempDir()
	write(t, dir, "migration_lock.toml", "provider = \"postgresql\"\n")
	write(t, dir, "20260101000000_a/migration.sql", "COMMENT ON TABLE t IS E'it\\'s $$';\nCOMMENT ON TABLE u IS e'a\\\\';\nALTER TABLE t ADD COLUMN c int;\n")
	mustLoad(t, source.Options{Dir: dir, ToolVersion: "7.10.1"})
}

// A declared parser outcome accepts the file and is a declared fact (amber).
func TestAdapterPrisma_DeclaredParse(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "migration_lock.toml", "provider = \"postgresql\"\n")
	write(t, dir, "20260101000000_a/migration.sql", "CREATE FUNCTION f() RETURNS int LANGUAGE sql AS $$ SELECT 1 $$;\nSELECT f();\n")
	path := "20260101000000_a/migration.sql"

	r := mustLoad(t, source.Options{Dir: dir, ToolVersion: "7.10.1", PrismaParse: source.PrismaParseWhole})
	wantShape(t, r, "autocommit "+path+":1+1")
	want := []source.Fact{{Kind: source.FactDeclared, Name: "prisma.parse", Migration: "20260101000000_a", Path: path,
		Detail: "declared --prisma-parse=whole: Prisma's parser fails on this file (dollar-quoted string at line 1) and sends it as one call"}}
	if !reflect.DeepEqual(r.Source.Facts, want) || r.Source.Config["prisma-parse"] != "whole" {
		t.Errorf("facts %+v config %v", r.Source.Facts, r.Source.Config)
	}

	r = mustLoad(t, source.Options{Dir: dir, ToolVersion: "7.10.1", PrismaParse: source.PrismaParseSplit})
	wantShape(t, r, "autocommit "+path+":1 "+path+":2")
	if len(r.Source.Facts) != 1 || r.Source.Facts[0].Kind != source.FactDeclared || !strings.Contains(r.Source.Facts[0].Detail, "split") {
		t.Errorf("facts %+v", r.Source.Facts)
	}

	// A declaration no file needs is still a declared fact (M-AC6b).
	r = mustLoad(t, source.Options{Dir: filepath.Join("testdata", "cic_mixed"), ToolVersion: "7.10.1", PrismaParse: source.PrismaParseSplit})
	if len(r.Source.Facts) != 1 || r.Source.Facts[0].Kind != source.FactDeclared || r.Source.Facts[0].Path != "" {
		t.Errorf("facts %+v", r.Source.Facts)
	}
}

func TestParsePrismaParse(t *testing.T) {
	for in, want := range map[string]source.PrismaParse{"": "", "split": source.PrismaParseSplit, "whole": source.PrismaParseWhole} {
		if got, err := source.ParsePrismaParse(in); got != want || err != nil {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
	if _, err := source.ParsePrismaParse("auto"); err == nil {
		t.Error("auto: want an error")
	}
}

func write(t *testing.T, dir, name, text string) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func copyDir(t *testing.T, from, to string) {
	t.Helper()
	err := filepath.WalkDir(from, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(from, p)
		write(t, to, filepath.ToSlash(rel), string(b))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
