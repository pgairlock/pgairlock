package plan

import (
	"slices"
	"strings"
	"testing"

	"github.com/pgairlock/pgairlock/pkg/engine/parse"
)

func TestIndexRenameTracking(t *testing.T) {
	for _, prefix := range []string{"", "CREATE INDEX old_idx ON public.orders (id);"} {
		p := BuildWith(parse.ParseFile("V.sql", prefix+"ALTER INDEX public.old_idx RENAME TO new_idx; DROP INDEX public.new_idx; DROP INDEX public.old_idx;"), Options{Indexes: map[string]string{"public.old_idx": "public.orders"}})
		s := p.Statements[len(p.Statements)-2]
		if s.Unknown || !slices.Equal(s.Subjects, []string{"public.orders"}) {
			t.Errorf("renamed index: %+v", s)
		}
		if !p.Statements[len(p.Statements)-1].Unknown {
			t.Error("old index name still resolves")
		}
	}
}

func TestIndexOwnerRequiresResolvedNonconflictingCreate(t *testing.T) {
	for _, tc := range []struct {
		name, sql string
		options   Options
		want      string
		unknown   bool
	}{
		{name: "unresolved", sql: "CREATE INDEX idx ON orders (id); DROP INDEX public.idx;", unknown: true},
		{name: "duplicate", sql: "CREATE INDEX idx ON public.scratch (id); DROP INDEX public.idx;", options: Options{Indexes: map[string]string{"public.idx": "public.orders"}}, want: "public.orders"},
		{name: "resolved", sql: "CREATE INDEX idx ON orders (id); DROP INDEX public.idx;", options: Options{PublicSearchPath: true}, want: "public.orders"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := BuildWith(parse.ParseFile("V.sql", tc.sql), tc.options)
			s := p.Statements[1]
			if s.Unknown != tc.unknown || (tc.want != "" && !slices.Equal(s.Subjects, []string{tc.want})) {
				t.Fatalf("drop: %+v", s)
			}
		})
	}
}

func TestIndirectRemovalInvalidatesNewTables(t *testing.T) {
	for _, removal := range []string{"DROP SCHEMA app CASCADE;", "DROP OWNED BY app;", "ALTER TABLE app.notes SET SCHEMA archive;"} {
		for _, prefix := range []string{"", "CREATE TABLE app.notes (id int);"} {
			p := Build(parse.ParseFile("V.sql", prefix+removal+"CREATE TABLE app.notes (id int); UPDATE app.notes SET id = 1; CREATE INDEX idx ON app.notes (id);"))
			// Only a create before the removal proves the table new: the
			// create after it may recreate a pre-migration table.
			var want []string
			if prefix != "" {
				want = []string{"app.notes"}
			}
			if got := p.NewTables(); !slices.Equal(got, want) {
				t.Errorf("%s (prefix %q): new tables %v, want %v", removal, prefix, got, want)
			}
			s := p.Statements[len(p.Statements)-1]
			if s.NewTable || !slices.Contains(s.Subjects, "app.notes") {
				t.Errorf("%s: exempt index: %+v", removal, s)
			}
		}
	}
}

func TestUnqualifiedCreateNeedsConfirmedPublicPath(t *testing.T) {
	for _, tail := range []string{
		"DROP TABLE app.notes; CREATE INDEX ON notes (id);",
		"ALTER TABLE notes ADD FOREIGN KEY (id) REFERENCES public.notes(id);",
	} {
		p := Build(parse.ParseFile("V.sql", "CREATE TABLE notes (id int PRIMARY KEY);"+tail))
		s := p.Statements[len(p.Statements)-1]
		if s.NewTable || !s.Unknown {
			t.Errorf("unconfirmed path: %+v", s)
		}
	}
}

func TestCreateTableNamedConstraints(t *testing.T) {
	for _, definition := range []string{
		"id int, CONSTRAINT c CHECK (id > 0)",
		"id int CONSTRAINT c CHECK (id > 0)",
		"id int, CONSTRAINT c UNIQUE (id)",
		"id int CONSTRAINT c PRIMARY KEY",
		"id int, CONSTRAINT c FOREIGN KEY (id) REFERENCES public.customers(id)",
		"id int CONSTRAINT c REFERENCES public.customers(id)",
	} {
		for _, action := range []string{"DROP", "VALIDATE"} {
			sql := "CREATE TABLE public.orders (" + definition + "); ALTER TABLE public.orders " + action + " CONSTRAINT c;"
			s := Build(parse.ParseFile("V.sql", sql)).Statements[1]
			if s.Unknown {
				t.Errorf("%s: constraint unknown", sql)
			}
			if strings.Contains(definition, "REFERENCES") && !slices.Contains(s.Subjects, "public.customers") {
				t.Errorf("%s: missing FK subject: %v", sql, s.Subjects)
			}
		}
	}
	for _, create := range []string{
		"CREATE TABLE IF NOT EXISTS public.orders (id int CONSTRAINT c CHECK (id > 0));",
		"CREATE TABLE orders (id int CONSTRAINT c CHECK (id > 0));",
		"CREATE TABLE public.orders (id int CHECK (id > 0));",
		"CREATE TABLE public.orders (id int CONSTRAINT c CHECK (id > 0)) INHERITS (public.base);",
	} {
		s := Build(parse.ParseFile("V.sql", create+"ALTER TABLE public.orders DROP CONSTRAINT c;")).Statements[1]
		if !s.Unknown {
			t.Errorf("%s: uncertain constraint resolved", create)
		}
	}
}

// An unmodeled statement (INSERT parses as other) after a create does not
// undo what the create proved: the table did not exist before the file.
func TestNewTablesSurviveLaterUnmodeledStatement(t *testing.T) {
	sql := "SET lock_timeout = '50ms'; CREATE TABLE public.t (id int PRIMARY KEY, v text); INSERT INTO public.t VALUES (1, 'a'); UPDATE public.t SET v = upper(v); CREATE TABLE public.u (id int);"
	for _, o := range []Options{{}, {PublicSearchPath: true}} {
		if got := BuildWith(parse.ParseFile("V.sql", sql), o).NewTables(); !slices.Equal(got, []string{"public.t"}) {
			t.Errorf("%+v: new tables %v, want [public.t]", o, got)
		}
	}
}

func TestUnresolvedTableRenameForgetsOwners(t *testing.T) {
	for _, table := range []string{"public.orders", "app.orders"} {
		p := BuildWith(parse.ParseFile("V.sql", "ALTER TABLE orders RENAME TO archived; DROP INDEX "+strings.Split(table, ".")[0]+".idx; ALTER TABLE "+table+" DROP CONSTRAINT c;"), Options{
			Indexes:     map[string]string{strings.Split(table, ".")[0] + ".idx": table},
			Constraints: map[string]string{table + ".c": ""},
		})
		for _, s := range p.Statements[1:] {
			if !s.Unknown {
				t.Errorf("unresolved rename retained owner %s: %+v", table, s)
			}
		}
	}
}
