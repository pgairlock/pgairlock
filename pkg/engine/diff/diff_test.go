package diff

import (
	"strings"
	"testing"

	"github.com/pgairlock/pgairlock/pkg/engine/parse"
)

func run(oldSQL, newSQL string) Result {
	return Schemas(parse.ParseSchema("old.sql", oldSQL), parse.ParseSchema("new.sql", newSQL))
}

func sqls(r Result) string {
	var b strings.Builder
	for _, s := range r.Statements {
		b.WriteString(s.SQL + ";\n")
	}
	return b.String()
}

func TestIdenticalDumpsGiveNothing(t *testing.T) {
	dump := "CREATE TABLE public.t (id int NOT NULL, CONSTRAINT t_c CHECK (id > 0));\nCREATE INDEX t_i ON public.t (id);\nCREATE VIEW public.v AS SELECT 1;"
	if r := run(dump, dump); len(r.Statements) != 0 || len(r.Unknown) != 0 {
		t.Fatalf("identical dumps: %+v", r)
	}
}

// A new table's inline constraints are created by CREATE TABLE; a dropped
// table takes its constraints and indexes with it.
func TestTableLifecycleCarriesItsObjects(t *testing.T) {
	r := run("CREATE TABLE public.a (id int);\nCREATE INDEX a_i ON public.a (id);\nALTER TABLE ONLY public.a ADD CONSTRAINT a_pk PRIMARY KEY (id);",
		"CREATE TABLE public.b (id int, CONSTRAINT b_c CHECK (id > 0));")
	want := "DROP TABLE public.a;\nCREATE TABLE public.b (id int, CONSTRAINT b_c CHECK (id > 0));\n"
	if got := sqls(r); got != want || len(r.Unknown) != 0 {
		t.Fatalf("got\n%s%+v\nwant\n%s", got, r.Unknown, want)
	}
}

// Differences outside the supported subset are reported, never dropped.
func TestUnsupportedDifferencesAreUnknown(t *testing.T) {
	r := run("CREATE TABLE public.t (a int, b int DEFAULT 1);\nCREATE VIEW public.v AS SELECT 1;",
		"CREATE TABLE public.t (c int, a int, b int DEFAULT 2) WITH (fillfactor = 70);\nCREATE VIEW public.v AS SELECT 2;")
	if got := sqls(r); got != "ALTER TABLE public.t ADD COLUMN c int;\n" {
		t.Errorf("statements:\n%s", got)
	}
	var reasons []string
	for _, u := range r.Unknown {
		reasons = append(reasons, u.Side+" "+u.Object+": "+u.Reason)
	}
	got := strings.Join(reasons, "\n")
	for _, want := range []string{"both public.t: table definition", "both public.t.b: column definition", "both public.t: column order", "old : not modeled", "new : not modeled"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing unknown %q in:\n%s", want, got)
		}
	}
}

// pg_dump 17.6+ wraps dumps in \restrict and \unrestrict with a random key.
func TestPsqlRestrictLinesAreNotDifferences(t *testing.T) {
	r := run("\\restrict abc\nCREATE TABLE public.t (a int);\n\\unrestrict abc\n",
		"\\restrict xyz\nCREATE TABLE public.t (a bigint);\n\\unrestrict xyz\n")
	if got := sqls(r); got != "ALTER TABLE public.t ALTER COLUMN a TYPE bigint;\n" || len(r.Unknown) != 0 {
		t.Fatalf("got\n%s%+v", got, r.Unknown)
	}
}

// Review #135: referenced keys and unique indexes exist before a foreign key
// is added, and a foreign key between two dropped tables goes before them.
func TestForeignKeysAreOrderedByDependency(t *testing.T) {
	r := run("", "CREATE TABLE public.a_child (pid int);\nCREATE TABLE public.z_parent (id int, code int);\n"+
		"ALTER TABLE ONLY public.a_child ADD CONSTRAINT a_fk FOREIGN KEY (pid) REFERENCES public.z_parent(id);\n"+
		"ALTER TABLE ONLY public.a_child ADD CONSTRAINT b_fk FOREIGN KEY (pid) REFERENCES public.z_parent(code);\n"+
		"ALTER TABLE ONLY public.z_parent ADD CONSTRAINT z_pkey PRIMARY KEY (id);\n"+
		"CREATE UNIQUE INDEX z_code ON public.z_parent (code);")
	want := "CREATE TABLE public.a_child (pid int);\nCREATE TABLE public.z_parent (id int, code int);\n" +
		"ALTER TABLE ONLY public.z_parent ADD CONSTRAINT z_pkey PRIMARY KEY (id);\n" +
		"CREATE UNIQUE INDEX z_code ON public.z_parent USING btree (code);\n" +
		"ALTER TABLE ONLY public.a_child ADD CONSTRAINT a_fk FOREIGN KEY (pid) REFERENCES public.z_parent (id);\n" +
		"ALTER TABLE ONLY public.a_child ADD CONSTRAINT b_fk FOREIGN KEY (pid) REFERENCES public.z_parent (code);\n"
	if got := sqls(r); got != want {
		t.Errorf("creation order:\n%s", got)
	}
	r = run("CREATE TABLE public.a_parent (id int PRIMARY KEY);\nCREATE TABLE public.z_child (pid int);\n"+
		"ALTER TABLE ONLY public.z_child ADD CONSTRAINT z_fk FOREIGN KEY (pid) REFERENCES public.a_parent(id);\n"+
		"CREATE TABLE public.self (id int PRIMARY KEY, up int, CONSTRAINT self_fk FOREIGN KEY (up) REFERENCES public.self(id));", "")
	want = "ALTER TABLE ONLY public.z_child DROP CONSTRAINT z_fk;\nDROP TABLE public.a_parent;\nDROP TABLE public.self;\nDROP TABLE public.z_child;\n"
	if got := sqls(r); got != want {
		t.Errorf("drop order:\n%s", got)
	}
}

// Review #135 round 2: a foreign key whose supporting key or unique index is
// replaced is dropped before it and added again after it.
func TestForeignKeysFollowTheirReferencedKey(t *testing.T) {
	r := run("CREATE TABLE public.p (id int);\nCREATE TABLE public.c (pid int);\n"+
		"ALTER TABLE ONLY public.p ADD CONSTRAINT p_old PRIMARY KEY (id);\n"+
		"ALTER TABLE ONLY public.c ADD CONSTRAINT c_fk FOREIGN KEY (pid) REFERENCES public.p(id);",
		"CREATE TABLE public.p (id int);\nCREATE TABLE public.c (pid int);\n"+
			"ALTER TABLE ONLY public.p ADD CONSTRAINT p_new PRIMARY KEY (id);\n"+
			"ALTER TABLE ONLY public.c ADD CONSTRAINT c_fk FOREIGN KEY (pid) REFERENCES public.p(id);")
	want := "ALTER TABLE ONLY public.c DROP CONSTRAINT c_fk;\nALTER TABLE ONLY public.p DROP CONSTRAINT p_old;\n" +
		"ALTER TABLE ONLY public.p ADD CONSTRAINT p_new PRIMARY KEY (id);\n" +
		"ALTER TABLE ONLY public.c ADD CONSTRAINT c_fk FOREIGN KEY (pid) REFERENCES public.p (id);\n"
	if got := sqls(r); got != want {
		t.Errorf("got\n%s", got)
	}
}

// Review #135 round 2: a type change without an implicit or assignment cast
// (checked in pg_cast on PG 17) needs USING, so it is unknown, not derived.
func TestTypeChangeNeedingUsingIsUnknown(t *testing.T) {
	r := run("CREATE TABLE public.t (a text, b int, c varchar(10), d timestamp, e int);",
		"CREATE TABLE public.t (a int, b bigint, c text, d timestamptz, e int[]);")
	want := "ALTER TABLE public.t ALTER COLUMN b TYPE bigint;\nALTER TABLE public.t ALTER COLUMN c TYPE text;\nALTER TABLE public.t ALTER COLUMN d TYPE timestamptz;\n"
	if got := sqls(r); got != want {
		t.Errorf("got\n%s", got)
	}
	var objs []string
	for _, u := range r.Unknown {
		if strings.Contains(u.Reason, "USING") {
			objs = append(objs, u.Object)
		}
	}
	if strings.Join(objs, ",") != "public.t.a,public.t.e" {
		t.Errorf("unknowns %+v", r.Unknown)
	}
}

// Review #135 round 3: a dropped table's foreign key goes before a replaced
// key of the table it references, and new tables with inline foreign keys
// are created before their foreign keys are attached.
func TestDroppedChildAndNewInlineReferences(t *testing.T) {
	r := run("CREATE TABLE public.p (id int);\nCREATE TABLE public.c (pid int);\n"+
		"ALTER TABLE ONLY public.p ADD CONSTRAINT p_old PRIMARY KEY (id);\n"+
		"ALTER TABLE ONLY public.c ADD CONSTRAINT c_fk FOREIGN KEY (pid) REFERENCES public.p(id);",
		"CREATE TABLE public.p (id int);\nALTER TABLE ONLY public.p ADD CONSTRAINT p_new PRIMARY KEY (id);")
	want := "ALTER TABLE ONLY public.c DROP CONSTRAINT c_fk;\nALTER TABLE ONLY public.p DROP CONSTRAINT p_old;\nDROP TABLE public.c;\n" +
		"ALTER TABLE ONLY public.p ADD CONSTRAINT p_new PRIMARY KEY (id);\n"
	if got := sqls(r); got != want {
		t.Errorf("drop order:\n%s", got)
	}
	r = run("", "CREATE TABLE public.a_child (pid int REFERENCES public.m_mid (id));\n"+
		"CREATE TABLE public.m_mid (id int PRIMARY KEY, zid int, CONSTRAINT m_fk FOREIGN KEY (zid) REFERENCES public.z_parent (id));\n"+
		"CREATE TABLE public.z_parent (id int PRIMARY KEY);")
	if got := sqls(r); len(r.Unknown) != 0 || !strings.HasPrefix(got, "CREATE TABLE public.a_child (pid int);") || !strings.Contains(got, "ALTER TABLE public.m_mid ADD CONSTRAINT m_fk FOREIGN KEY") {
		t.Errorf("create order:\n%s", got)
	}
	r = run("", "CREATE TABLE public.a (id int PRIMARY KEY, bid int REFERENCES public.b (id));\nCREATE TABLE public.b (id int PRIMARY KEY, aid int REFERENCES public.a (id));")
	if len(r.Unknown) != 0 || len(r.Statements) != 4 {
		t.Errorf("cycle: %+v", r.Unknown)
	}
}

// Review #135 round 4: a type change of a table that a statement diff does
// not model (a view, a function, …) refers to is unknown, and an added
// column is added immediately while its foreign key waits for columns and keys.
func TestTypeChangeUnderViewAndAddedColumnReferences(t *testing.T) {
	r := run("CREATE TABLE public.t (a int);\nCREATE TABLE public.t2 (a int);\nCREATE VIEW public.v AS SELECT a FROM public.t;",
		"CREATE TABLE public.t (a bigint);\nCREATE TABLE public.t2 (a bigint);\nCREATE VIEW public.v AS SELECT a FROM public.t;")
	if got := sqls(r); got != "ALTER TABLE public.t2 ALTER COLUMN a TYPE bigint;\n" || len(r.Unknown) != 1 || !strings.Contains(r.Unknown[0].Reason, "not modeled") {
		t.Errorf("got\n%s%+v", got, r.Unknown)
	}
	r = run("CREATE TABLE public.a_child (id int);\nCREATE TABLE public.z_parent (id int);",
		"CREATE TABLE public.a_child (id int, pid int REFERENCES public.z_parent (code));\nCREATE TABLE public.z_parent (id int, code int UNIQUE);")
	want := "ALTER TABLE public.a_child ADD COLUMN pid int;\nALTER TABLE public.z_parent ADD COLUMN code int UNIQUE;\nALTER TABLE public.a_child ADD FOREIGN KEY (pid) REFERENCES public.z_parent (code);\n"
	if got := sqls(r); got != want {
		t.Errorf("got\n%s", got)
	}
}

func TestInlineForeignKeysDeferredWithoutTheirColumns(t *testing.T) {
	for _, old := range []string{"", "CREATE TABLE public.child(id int);"} {
		r := run(old, "CREATE TABLE public.child(id int, pid int REFERENCES public.parent(id), CONSTRAINT positive CHECK(pid > 0), CONSTRAINT uq UNIQUE(pid)); CREATE INDEX child_pid ON public.child(pid); CREATE TABLE public.parent(id int); ALTER TABLE public.parent ADD CONSTRAINT pk PRIMARY KEY(id);")
		if len(r.Unknown) != 0 {
			t.Fatalf("unknown: %+v", r.Unknown)
		}
		found := false
		for i, s := range r.Statements {
			if strings.Contains(s.SQL, "REFERENCES") {
				found = true
				if s.Op != AddConstraint || i != len(r.Statements)-1 {
					t.Errorf("FK must be a final ADD CONSTRAINT: %+v", r.Statements)
				}
			}
		}
		if !found {
			t.Fatal("missing FK")
		}
	}
}
