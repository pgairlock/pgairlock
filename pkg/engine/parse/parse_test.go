package parse

import (
	"strings"
	"testing"
)

func TestSplitStatementsWithLines(t *testing.T) {
	src := "-- header comment\nSET lock_timeout = '50ms';\n\n/* block */\nCREATE INDEX ON customer_interactions (kind);\nALTER TABLE customers\n  ADD COLUMN note text;\n"
	f := ParseFile("V1__x.sql", src)
	if f.NoTransaction {
		t.Fatal("no header: file must be transactional")
	}
	if len(f.Statements) != 3 {
		t.Fatalf("statements = %d, want 3: %+v", len(f.Statements), f.Statements)
	}
	want := []struct {
		line, end int
		kind      Kind
		prefix    string
	}{
		{2, 2, KindSet, "SET lock_timeout"},
		{5, 5, KindIndex, "CREATE INDEX"},
		{6, 7, KindAlterTable, "ALTER TABLE customers"},
	}
	for i, w := range want {
		s := f.Statements[i]
		if s.N != i+1 || s.Line != w.line || s.EndLine != w.end || s.Kind != w.kind || !strings.HasPrefix(s.SQL, w.prefix) || s.Err != "" {
			t.Errorf("stmt %d = %+v, want line %d-%d kind %s prefix %q", i+1, s, w.line, w.end, w.kind, w.prefix)
		}
		if strings.HasSuffix(s.SQL, ";") {
			t.Errorf("stmt %d keeps the terminator: %q", i+1, s.SQL)
		}
	}
	if !strings.Contains(src, f.Statements[2].SQL) {
		t.Error("statement SQL must be a byte-identical slice of the file")
	}
}

func TestNoTransactionHeader(t *testing.T) {
	f := ParseFile("V2.sql", "-- pgairlock:no-transaction\nCREATE INDEX CONCURRENTLY i ON public.customer_interactions (kind);\n")
	if !f.NoTransaction {
		t.Fatal("header not detected")
	}
	s := f.Statements[0]
	if s.Kind != KindIndex || s.Index == nil || !s.Index.Concurrent || s.Table != "public.customer_interactions" {
		t.Fatalf("stmt = %+v index=%+v", s, s.Index)
	}
	if g := ParseFile("V3.sql", "\n-- pgairlock:no-transaction\nSELECT 1;"); g.NoTransaction {
		t.Fatal("the header only counts on the first line")
	}
}

func TestFactsAlterTable(t *testing.T) {
	f := ParseFile("V.sql", `ALTER TABLE customer_interactions ADD COLUMN a text, ADD COLUMN b int NOT NULL, ADD COLUMN c int NOT NULL DEFAULT 0,
  ADD COLUMN d timestamptz DEFAULT now(), ALTER COLUMN kind SET NOT NULL, ALTER COLUMN body TYPE varchar(10), DROP COLUMN body,
  ADD CONSTRAINT k CHECK (kind <> ''), ADD CONSTRAINT k2 CHECK (kind <> '') NOT VALID,
  ADD CONSTRAINT f FOREIGN KEY (customer_id) REFERENCES app.customers(id) NOT VALID, VALIDATE CONSTRAINT f;`)
	s := f.Statements[0]
	if s.Err != "" || s.Table != "public.customer_interactions" {
		t.Fatalf("stmt = %+v", s)
	}
	got := make([]string, 0, len(s.Alter))
	for _, c := range s.Alter {
		got = append(got, c.String())
	}
	want := []string{
		"add_column a", "add_column b not_null", "add_column c not_null default_const", "add_column d default",
		"set_not_null kind", "alter_type body", "drop_column body",
		"add_check k", "add_check k2 not_valid", "add_fk f not_valid ref=app.customers", "validate_constraint f",
	}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("alter cmds\n got %v\nwant %v", got, want)
	}
}

func TestFactsRenameDropSetTxn(t *testing.T) {
	f := ParseFile("V.sql", `BEGIN; ALTER TABLE customers RENAME COLUMN name TO full_name; ALTER TABLE customers RENAME TO clients;
DROP TABLE IF EXISTS old_stuff, app.legacy; SET LOCAL lock_timeout TO 100; SET statement_timeout = '5s'; COMMIT;
CREATE TABLE fresh (id bigint primary key); UPDATE customers SET name = name;`)
	k := func(i int) Statement { return f.Statements[i] }
	if k(0).Kind != KindTransaction || k(0).Txn != "begin" || k(6).Txn != "commit" {
		t.Errorf("txn: %+v %+v", k(0), k(6))
	}
	if r := k(1).Rename; k(1).Kind != KindRename || r == nil || r.Object != "column" || r.Table != "public.customers" {
		t.Errorf("rename column: %+v", k(1))
	}
	if r := k(2).Rename; r == nil || r.Object != "table" {
		t.Errorf("rename table: %+v", k(2))
	}
	if d := k(3).Drop; k(3).Kind != KindDrop || d == nil || d.Object != "table" || strings.Join(d.Names, ",") != "public.old_stuff,app.legacy" {
		t.Errorf("drop: %+v", d)
	}
	if s := k(4).Set; s == nil || s.Name != "lock_timeout" || s.Value != "100" || !s.Local {
		t.Errorf("set local: %+v", s)
	}
	if s := k(5).Set; s == nil || s.Name != "statement_timeout" || s.Value != "5s" {
		t.Errorf("set: %+v", s)
	}
	if k(7).Kind != KindCreateTable || k(7).Table != "public.fresh" {
		t.Errorf("create table: %+v", k(7))
	}
	if k(8).Kind != KindDML || k(8).Table != "public.customers" || k(8).Err != "" {
		t.Errorf("update: %+v", k(8))
	}
	if d := ParseFile("V.sql", "DELETE FROM app.events WHERE id = 1; INSERT INTO t VALUES (1);").Statements; d[0].Kind != KindDML || d[0].Table != "app.events" || d[1].Kind != KindOther {
		t.Errorf("delete / insert: %+v", d)
	}
}

func TestUnknownSyntaxIsRecordedNotFatal(t *testing.T) {
	f := ParseFile("V.sql", "CREATE INDEX ON t (a);\nTHIS IS NOT SQL;\nALTER TABLE t ADD COLUMN x int;\n")
	if len(f.Statements) != 3 {
		t.Fatalf("statements = %d: %+v", len(f.Statements), f.Statements)
	}
	if f.Statements[1].Err == "" || f.Statements[1].Kind != KindUnknown || f.Statements[1].Line != 2 {
		t.Fatalf("bad statement not recorded: %+v", f.Statements[1])
	}
	if f.Statements[0].Err != "" || f.Statements[2].Err != "" || f.Statements[2].Kind != KindAlterTable {
		t.Fatalf("good statements must still parse: %+v", f.Statements)
	}
	// Garbage the scanner cannot even split never panics.
	g := ParseFile("V.sql", "$$ unterminated")
	if len(g.Statements) != 1 || g.Statements[0].Err == "" {
		t.Fatalf("unscannable input: %+v", g.Statements)
	}
	if e := ParseFile("V.sql", "  -- only a comment\n"); len(e.Statements) != 0 {
		t.Fatalf("empty file: %+v", e.Statements)
	}
}

func TestComments(t *testing.T) {
	f := ParseFile("V.sql", "-- pgairlock:ignore PGA001 reason=\"small table\"\nCREATE INDEX ON t (a);\n")
	if len(f.Comments) != 1 || f.Comments[0].Line != 1 || !strings.Contains(f.Comments[0].Text, "PGA001") {
		t.Fatalf("comments = %+v", f.Comments)
	}
}

func TestParseFile_LeadingBOM(t *testing.T) {
	for _, header := range []string{"", NoTransactionHeader + "\n"} {
		f := ParseFile("V.sql", "\ufeff"+header+"SELECT 1;")
		if f.NoTransaction != (header != "") {
			t.Errorf("NoTransaction = %v for header %q", f.NoTransaction, header)
		}
		if len(f.Statements) != 1 || f.Statements[0].Err != "" || f.Statements[0].SQL != "SELECT 1" {
			t.Fatalf("statements = %+v", f.Statements)
		}
	}
}
