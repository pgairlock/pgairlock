package migsource

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/pgairlock/pgairlock/pkg/engine/source"
)

const flywayCIC = "../../pkg/engine/source/flyway/testdata/cic"

// readTree reads every regular file under dir as path → content.
func readTree(t *testing.T, dir string) map[string][]byte {
	t.Helper()
	out := map[string][]byte{}
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(p)
		rel, _ := filepath.Rel(dir, p)
		out[filepath.ToSlash(rel)] = b
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// The files of a project loaded through a temporary directory give exactly
// the script and description the adapter gives on the directory itself.
func TestLoadFiles_EqualsLoadDir(t *testing.T) {
	spec := Spec{Tool: "flyway", ToolVersion: "13.13.0"}
	a, opts, err := spec.Resolve()
	if err != nil {
		t.Fatal(err)
	}
	opts.Dir = flywayCIC
	want, err := a.Load(opts)
	if err != nil {
		t.Fatal(err)
	}
	got, err := LoadFiles(spec, readTree(t, flywayCIC))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("LoadFiles differs from the adapter on the directory:\n got %+v\nwant %+v", got, want)
	}
	d1, err := Describe(got)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(d1.ScriptSHA, "sha256:") || len(d1.Segments) == 0 || d1.Source.Tool != "flyway" {
		t.Fatalf("description %+v", d1)
	}
}

func TestSpec_Validation(t *testing.T) {
	cases := []struct {
		spec Spec
		msg  string
	}{
		{Spec{}, "tool is required"},
		{Spec{Tool: "liquibase"}, `unknown migration tool "liquibase" (supported: drizzle, flyway, prisma)`},
		{Spec{Tool: "flyway", Pending: "latest"}, "want all, after:<id> or history"},
		{Spec{Tool: "flyway", PrismaParse: "split"}, "prisma_parse needs tool prisma"},
		{Spec{Tool: "prisma", PrismaParse: "maybe"}, "want split or whole"},
		{Spec{Tool: "flyway", Dir: "../x"}, "dir"},
	}
	for _, c := range cases {
		if _, _, err := c.spec.Resolve(); err == nil || !strings.Contains(err.Error(), c.msg) {
			t.Errorf("%+v: error %v, want %q", c.spec, err, c.msg)
		}
	}
	if _, o, err := (Spec{Tool: "prisma", Pending: "after:2", PrismaParse: "whole", ToolVersion: "7.10.0"}).Resolve(); err != nil ||
		o.Pending.After != "2" || o.PrismaParse != source.PrismaParseWhole || o.ToolVersion != "7.10.0" {
		t.Fatalf("options %+v, %v", o, err)
	}
}

func TestValidPath(t *testing.T) {
	for _, p := range []string{"", "/etc/passwd", "a/../b", "..", "../a", "./a", "a//b", "a/", `a\b`, "C:/x", "a/\x00", ".git/config",
		"x/.git/HEAD", string([]byte{0xff, 'a'}), "a/./b"} {
		if err := ValidPath(p); err == nil {
			t.Errorf("path %q accepted", p)
		}
	}
	for _, p := range []string{"V1__a.sql", "sql/sub/V2__b.sql", "20240101_init/migration.sql", "meta/_journal.json", "flyway.conf", "dir with space/a.sql"} {
		if err := ValidPath(p); err != nil {
			t.Errorf("path %q refused: %v", p, err)
		}
	}
}

func TestLoadFiles_Refuses(t *testing.T) {
	spec := Spec{Tool: "flyway", ToolVersion: "13.13.0"}
	cases := []struct {
		files map[string][]byte
		msg   string
	}{
		{nil, "at least one file"},
		{map[string][]byte{"../V1__a.sql": []byte("SELECT 1;")}, "path"},
		{map[string][]byte{"V1__a.sql": []byte("SELECT 1;"), "V1__a.sql/x": []byte("x")}, "both a file and a directory"},
	}
	for _, c := range cases {
		if _, err := LoadFiles(spec, c.files); err == nil || !strings.Contains(err.Error(), c.msg) {
			t.Errorf("%v: error %v, want %q", c.files, err, c.msg)
		}
	}
	// The adapter's own refusal is a *source.SemanticsError naming the file under the virtual dir.
	_, err := LoadFiles(spec, map[string][]byte{"V1__a.sql": []byte("SELECT ${missing};")})
	se, ok := source.AsSemantics(err)
	if !ok || se.Path != "V1__a.sql" {
		t.Fatalf("error %v (%T), want a SemanticsError on V1__a.sql", err, err)
	}
}

// A Node project's lockfile at the virtual root is found from a migrations
// dir below it, and the walk upwards stops at the virtual root.
func TestLoadFiles_DirAndRoot(t *testing.T) {
	files := readTree(t, flywayCIC)
	nested := map[string][]byte{}
	for p, b := range files {
		nested["db/migrations/"+p] = b
	}
	a, err := LoadFiles(Spec{Tool: "flyway", ToolVersion: "13.13.0", Dir: "db/migrations"}, nested)
	if err != nil {
		t.Fatal(err)
	}
	b, err := LoadFiles(Spec{Tool: "flyway", ToolVersion: "13.13.0"}, files)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(a, b) {
		t.Fatal("a migrations dir below the virtual root changes the script")
	}
}

// Review of #305: pending "history" needs the history read from the lab; REST
// and MCP cannot supply it, so the loader refuses instead of selecting all.
func TestHistoryWithoutAppliedIsRefused(t *testing.T) {
	for _, tool := range []string{"flyway", "prisma", "drizzle"} {
		_, err := LoadFiles(Spec{Tool: tool, ToolVersion: "13.13.0", Pending: "history"}, map[string][]byte{"V1__a.sql": []byte("SELECT 1;\n")})
		if err == nil || !strings.Contains(err.Error(), "history") {
			t.Errorf("%s: err = %v, want a refusal of pending history", tool, err)
		}
	}
}
