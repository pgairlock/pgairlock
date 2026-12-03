package flyway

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
// then the origin of each batch (every Flyway batch is one statement).
func shape(sc script.Script) []string {
	var out []string
	for _, seg := range sc.Segments {
		s := "autocommit"
		if seg.Tx {
			s = "tx"
		}
		for _, b := range seg.Batches {
			if len(b.Statements) != 1 {
				s += " <batch of " + strconv.Itoa(len(b.Statements)) + ">"
				continue
			}
			o := b.Statements[0].Origin
			s += " " + o.Path + ":" + strconv.Itoa(o.Line)
		}
		out = append(out, s)
	}
	return out
}

func load(t *testing.T, dir, conf string) (source.Result, error) {
	t.Helper()
	o := source.Options{Dir: filepath.Join("testdata", dir), ToolVersion: "13.13.0"}
	if conf != "" {
		o.ConfigFile = filepath.Join("testdata", conf)
	}
	return Adapter{}.Load(o)
}

func mustLoad(t *testing.T, dir, conf string) source.Result {
	t.Helper()
	r, err := load(t, dir, conf)
	if err != nil {
		t.Fatalf("%s: %v", dir, err)
	}
	if err := r.Script.Validate(); err != nil {
		t.Fatalf("%s: invalid script: %v", dir, err)
	}
	if p := plan.BuildScript(r.Script, plan.Options{}); len(p.Statements) != len(r.Script.Statements()) {
		t.Fatalf("%s: plan has %d statements, script %d", dir, len(p.Statements), len(r.Script.Statements()))
	}
	return r
}

func wantShape(t *testing.T, r source.Result, want ...string) {
	t.Helper()
	if got := shape(r.Script); !reflect.DeepEqual(got, want) {
		t.Errorf("segments:\n got %q\nwant %q", got, want)
	}
}

func wantSemanticsError(t *testing.T, err error, path, reason string) {
	t.Helper()
	se, ok := source.AsSemantics(err)
	if !ok {
		t.Fatalf("error %v, want a *source.SemanticsError", err)
	}
	if se.Path != path || !strings.Contains(se.Reason, reason) {
		t.Errorf("error %q at %q, want reason containing %q at %q", se.Reason, se.Path, reason, path)
	}
}

// M-AC3: a lone CREATE INDEX CONCURRENTLY matches Flyway's regex: the script
// runs without a transaction; with the default transactional lock that is a
// fact pgairlock does not reproduce (amber).
func TestAdapterFlyway_CICAloneIsNonTransactional(t *testing.T) {
	r := mustLoad(t, "cic", "")
	wantShape(t, r, "tx V1__create_ledger.sql:1", "autocommit V2__index_ledger.sql:2")
	if !reflect.DeepEqual(r.Source.Pending, []string{"1", "2"}) {
		t.Errorf("pending %v", r.Source.Pending)
	}
	want := []source.Fact{{Kind: source.FactUnreproduced, Name: "flyway.postgresql.transactional.lock", Migration: "2", Path: "V2__index_ledger.sql",
		Detail: lockFactDetail}}
	if !reflect.DeepEqual(r.Source.Facts, want) {
		t.Errorf("facts %+v, want %+v", r.Source.Facts, want)
	}
	if r.Source.Tool != "flyway" || r.Source.ToolVersion != "13.13.0" || r.Source.VersionSource != "flag" {
		t.Errorf("source %+v", r.Source)
	}
	if len(r.Source.Files) != 2 || r.Source.Files[0].Path != "V1__create_ledger.sql" || len(r.Source.Files[0].SHA256) != 64 {
		t.Errorf("files %+v", r.Source.Files)
	}
}

// With postgresql.transactional.lock=false Flyway takes a session lock: no fact.
func TestAdapterFlyway_SessionLockHasNoFact(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "V1__cic.sql", "CREATE INDEX CONCURRENTLY i ON t (a);\n")
	write(t, dir, "flyway.conf", "flyway.postgresql.transactional.lock=false\n")
	r, err := Adapter{}.Load(source.Options{Dir: dir, ToolVersion: "13.13.0"})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Source.Facts) != 0 || r.Source.Config["postgresql.transactional.lock"] != "false" {
		t.Errorf("facts %+v config %v", r.Source.Facts, r.Source.Config)
	}
}

// M-AC3: REINDEX INDEX CONCURRENTLY is not in Flyway's list: Flyway runs it
// in a transaction (and PostgreSQL fails it with 25001).
func TestAdapterFlyway_ReindexConcurrentlyRunsInTransaction(t *testing.T) {
	r := mustLoad(t, "reindex", "")
	wantShape(t, r, "tx V1__create_ledger.sql:1 V1__create_ledger.sql:2", "tx V2__reindex.sql:1")
}

// M-AC3: a per-script executeInTransaction=false wins.
func TestAdapterFlyway_ScriptConfWins(t *testing.T) {
	r := mustLoad(t, "reindex_conf", "")
	wantShape(t, r, "tx V1__create_ledger.sql:1 V1__create_ledger.sql:2", "autocommit V2__reindex.sql:1")
	if r.Source.Files[2].Path != "V2__reindex.sql.conf" {
		t.Errorf("script config not recorded: %+v", r.Source.Files)
	}
	// executeInTransaction=true also wins over the regex, even on a mixed script.
	dir := t.TempDir()
	write(t, dir, "V1__m.sql", "CREATE TABLE t (a int);\nCREATE INDEX CONCURRENTLY i ON t (a);\n")
	write(t, dir, "V1__m.sql.conf", "executeInTransaction=true\n")
	r, err := Adapter{}.Load(source.Options{Dir: dir, ToolVersion: "13.13.0"})
	if err != nil {
		t.Fatal(err)
	}
	wantShape(t, r, "tx V1__m.sql:1 V1__m.sql:2")
}

// M-AC3: mixed script with mixed=false is rejected as Flyway rejects it;
// with mixed=true it runs without a transaction. Origins skip comments.
func TestAdapterFlyway_MixedScript(t *testing.T) {
	_, err := load(t, "mixed", "")
	wantSemanticsError(t, err, "V1__ledger.sql", "both transactional and non-transactional statements")
	if se, _ := source.AsSemantics(err); se != nil && se.Line != 6 {
		t.Errorf("line %d, want 6", se.Line)
	}
	r := mustLoad(t, "mixed", "mixed/mixed-true.conf")
	wantShape(t, r, "autocommit V1__ledger.sql:3 V1__ledger.sql:6")
	if r.Source.Config["mixed"] != "true" {
		t.Errorf("config %v", r.Source.Config)
	}
}

// M-AC3: group=true puts the pending set in one segment; a mixed group fails
// with mixed=false and runs without a transaction with mixed=true.
func TestAdapterFlyway_Group(t *testing.T) {
	r := mustLoad(t, "reindex", "group/group.conf")
	wantShape(t, r, "tx V1__create_ledger.sql:1 V1__create_ledger.sql:2 V2__reindex.sql:1")

	_, err := load(t, "group", "group/group.conf")
	wantSemanticsError(t, err, "V2__index_ledger.sql", "both transactional and non-transactional migrations within the same migration group")

	r = mustLoad(t, "group", "group/group-mixed.conf")
	wantShape(t, r, "autocommit V1__create_ledger.sql:1 V2__index_ledger.sql:2 V3__create_audit.sql:1")
}

func TestAdapterFlyway_Placeholders(t *testing.T) {
	r := mustLoad(t, "placeholders", "")
	got := r.Script.Statements()
	if len(got) != 2 || got[0].SQL != "CREATE TABLE public.ledger (id int)" ||
		got[1].SQL != "COMMENT ON TABLE public.ledger IS 'V1__placeholders.sql'" {
		t.Errorf("statements %+v", got)
	}
	if r.Source.Config["placeholders.schema"] != "public" || r.Source.Config["placeholders.table_name"] != "ledger" {
		t.Errorf("config %v", r.Source.Config)
	}

	for name, text := range map[string]string{
		"unknown":  "CREATE TABLE ${missing} (id int);\n",
		"built-in": "CREATE TABLE ${flyway:user}.t (id int);\n",
		"schema":   "CREATE TABLE ${flyway:defaultSchema}.t (id int);\n",
	} {
		dir := t.TempDir()
		write(t, dir, "V1__x.sql", text)
		_, err := Adapter{}.Load(source.Options{Dir: dir, ToolVersion: "13.13.0"})
		t.Run(name, func(t *testing.T) { wantSemanticsError(t, err, "V1__x.sql", "placeholder") })
	}
	// flyway:defaultSchema is deterministic when the config names public.
	dir := t.TempDir()
	write(t, dir, "V1__x.sql", "CREATE TABLE ${flyway:defaultSchema}.t (id int);\n")
	write(t, dir, "flyway.conf", "flyway.schemas=public,other\n")
	r, err := Adapter{}.Load(source.Options{Dir: dir, ToolVersion: "13.13.0"})
	if err != nil || r.Script.Statements()[0].SQL != "CREATE TABLE public.t (id int)" {
		t.Errorf("defaultSchema from schemas: %v %+v", err, r.Script.Statements())
	}
	// Review of #291: an unreadable .sql.conf is an error, never "no configuration".
	dir = t.TempDir()
	write(t, dir, "V1__x.sql", "REINDEX INDEX CONCURRENTLY i;\n")
	write(t, dir, "V1__x.sql.conf", "executeInTransaction=false\n")
	if err := os.Chmod(filepath.Join(dir, "V1__x.sql.conf"), 0); err != nil {
		t.Fatal(err)
	}
	if os.Geteuid() != 0 { // root reads it anyway
		_, err = Adapter{}.Load(source.Options{Dir: dir, ToolVersion: "13.13.0"})
		t.Run("unreadable script conf", func(t *testing.T) { wantSemanticsError(t, err, "V1__x.sql.conf", "cannot read") })
	}
}

// Versions compare numerically by part (1.10 > 1.9, 1_1 = 1.1), locations are
// scanned recursively, repeatables run after versioned ones ordered by
// description, undo scripts are recorded but not run.
func TestAdapterFlyway_VersionOrder(t *testing.T) {
	r := mustLoad(t, "versions", "")
	want := []string{"1", "1.1", "1.9", "1.10", "2", "R:a view", "R:b view"}
	if !reflect.DeepEqual(r.Source.Pending, want) {
		t.Errorf("pending %v, want %v", r.Source.Pending, want)
	}
	wantShape(t, r, "tx sql/V1__table_a.sql:1", "tx sql/sub/V1_1__table_e.sql:1", "tx sql/V1.9__table_b.sql:1",
		"tx sql/V1.10__table_c.sql:1", "tx sql/V2__table_d.sql:1", "tx sql/sub/R__a_view.sql:1", "tx sql/R__b_view.sql:1")
	var undo bool
	for _, f := range r.Source.Files {
		undo = undo || f.Path == "sql/U2__drop_d.sql"
	}
	if !undo || r.Source.Config["locations"] != "filesystem:sql" {
		t.Errorf("files %+v config %v", r.Source.Files, r.Source.Config)
	}

	o := source.Options{Dir: "testdata/versions", ToolVersion: "13.13.0", Pending: source.Pending{After: "1.9"}}
	r, err := Adapter{}.Load(o)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"1.10", "2", "R:a view", "R:b view"}; !reflect.DeepEqual(r.Source.Pending, want) {
		t.Errorf("after:1.9 pending %v, want %v", r.Source.Pending, want)
	}
}

func TestAdapterFlyway_Rejects(t *testing.T) {
	_, err := load(t, "dup", "")
	wantSemanticsError(t, err, "V1__one.sql", "more than one migration with version 1")

	cases := []struct {
		name, file, text, conf, path, reason string
		version                              string
	}{
		{name: "toml", file: "flyway.toml", text: "[flyway]\n", path: "flyway.toml", reason: "TOML"},
		{name: "classpath location", file: "V1__a.sql", text: "SELECT 1;\n", conf: "flyway.locations=classpath:db/migration\n", path: "flyway.conf", reason: "filesystem"},
		{name: "unknown script config", file: "V1__a.sql", text: "SELECT 1;\n", path: "V1__a.sql.conf", reason: "shouldExecute"},
		{name: "callback", file: "beforeMigrate.sql", text: "SELECT 1;\n", path: "beforeMigrate.sql", reason: "not a versioned, undo or repeatable migration"},
		{name: "bad version", file: "V1.a__x.sql", text: "SELECT 1;\n", path: "V1.a__x.sql", reason: "version"},
		{name: "copy from stdin", file: "V1__copy.sql", text: "COPY t FROM STDIN;\n1\n\\.\n", path: "V1__copy.sql", reason: "COPY"},
		{name: "unparsed statement", file: "V1__bad.sql", text: "CREATE TABLE (;\n", path: "V1__bad.sql", reason: "parse"},
		{name: "unsupported config key", file: "V1__a.sql", text: "SELECT 1;\n", conf: "flyway.sqlMigrationPrefix=M\n", path: "flyway.conf", reason: "sqlMigrationPrefix"},
		{name: "tool version", file: "V1__a.sql", text: "SELECT 1;\n", version: "12.0.0", path: "", reason: "13"},
		{name: "no tool version", file: "V1__a.sql", text: "SELECT 1;\n", version: "-", path: "", reason: "version"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			write(t, dir, c.file, c.text)
			if c.conf != "" {
				write(t, dir, "flyway.conf", c.conf)
			}
			if c.name == "unknown script config" {
				write(t, dir, "V1__a.sql.conf", "shouldExecute=true\n")
			}
			v := "13.13.0"
			switch c.version {
			case "-":
				v = ""
			case "":
			default:
				v = c.version
			}
			_, err := Adapter{}.Load(source.Options{Dir: dir, ToolVersion: v})
			wantSemanticsError(t, err, c.path, c.reason)
		})
	}
}

// The regexes are copied from Flyway and matched on the leading keywords the
// way its parser builds the "simplified statement".
func TestNonTransactional(t *testing.T) {
	for sql, want := range map[string]bool{
		"CREATE INDEX CONCURRENTLY i ON t (a)":               true,
		"create unique index concurrently i on t (a)":        true,
		"DROP INDEX CONCURRENTLY i":                          true,
		"CREATE INDEX CONCURRENTLY IF NOT EXISTS i ON t (a)": true,
		"REINDEX INDEX CONCURRENTLY i":                       false,
		"REINDEX (VERBOSE) SCHEMA s":                         true,
		"REINDEX TABLE CONCURRENTLY t":                       false,
		"ALTER TABLE p DETACH PARTITION c CONCURRENTLY":      false,
		"VACUUM t":                          true,
		"vacuum /* c */ analyze t":          true,
		"CREATE DATABASE d":                 true,
		"ALTER SYSTEM SET work_mem = '1MB'": true,
		"DISCARD ALL":                       true,
		"CREATE TABLE t (a int)":            false,
		"CREATE \"INDEX\" CONCURRENTLY":     false,
	} {
		if got := nonTransactional(sql); got != want {
			t.Errorf("nonTransactional(%q) = %v, want %v", sql, got, want)
		}
	}
}

func write(t *testing.T, dir, name, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// #292: Flyway sends its default schema before every migration, inside the
// migration's transaction, in front of the connection's own search path
// (checked with Flyway 13.13.0, research section 1.3).
func TestAdapterFlyway_DefaultSchema(t *testing.T) {
	const app = `SELECT set_config('search_path', '"app","$user", public', false)`
	loadConf := func(t *testing.T, conf string) source.Result {
		t.Helper()
		dir := t.TempDir()
		write(t, dir, "V1__t.sql", "CREATE TABLE app.t (id int);\n")
		write(t, dir, "V2__i.sql", "CREATE INDEX CONCURRENTLY i ON app.t (id);\n")
		write(t, dir, "V3__empty.sql", "-- nothing\n")
		write(t, dir, "flyway.conf", conf)
		r, err := Adapter{}.Load(source.Options{Dir: dir, ToolVersion: "13.13.0"})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	for name, c := range map[string]struct{ conf, set string }{
		"defaultSchema": {"flyway.defaultSchema=app\n", app},
		"schemas":       {"flyway.schemas=app,other\n", app},
		"quoted":        {"flyway.defaultSchema=it's \"x\"\n", `SELECT set_config('search_path', '"it''s ""x""","$user", public', false)`},
		"group":         {"flyway.defaultSchema=app\nflyway.group=true\nflyway.mixed=true\n", app},
	} {
		t.Run(name, func(t *testing.T) {
			r := loadConf(t, c.conf)
			var got []string
			for _, seg := range r.Script.Segments {
				for _, b := range seg.Batches {
					got = append(got, string(b.Issuer)+" "+b.SQL)
				}
			}
			want := []string{"tool " + c.set, "migration CREATE TABLE app.t (id int)", "tool " + c.set, "migration CREATE INDEX CONCURRENTLY i ON app.t (id)"}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("batches:\n got %q\nwant %q", got, want)
			}
		})
	}
	// The plan knows the path changed: a qualified name stays modelled (the new
	// table carries across the COMMIT), an unqualified one is never public.
	p := plan.BuildScript(loadConf(t, "flyway.defaultSchema=app\n").Script, plan.Options{PublicSearchPath: true})
	if p.Unknown() || !p.Statements[3].NewTable {
		t.Errorf("qualified statements are not modelled: %+v", p.Statements)
	}
	dir := t.TempDir()
	write(t, dir, "V1__t.sql", "ALTER TABLE ledger ADD COLUMN x int;\n")
	write(t, dir, "flyway.conf", "flyway.defaultSchema=app\n")
	r, err := Adapter{}.Load(source.Options{Dir: dir, ToolVersion: "13.13.0"})
	if err != nil {
		t.Fatal(err)
	}
	if p := plan.BuildScript(r.Script, plan.Options{PublicSearchPath: true}); !p.Statements[1].Unknown {
		t.Error("an unqualified name under default schema app resolved to public")
	}
	// public (the default) sends nothing: {public} is confirmed by the rehearsal.
	if r := loadConf(t, "flyway.defaultSchema=public\n"); len(r.Script.Statements()) != 2 {
		t.Errorf("default schema public: %+v", r.Script.Statements())
	}
}
