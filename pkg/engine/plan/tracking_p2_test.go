package plan

import (
	"slices"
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
			if got := p.NewTables(); len(got) != 0 {
				t.Errorf("%s: new tables %v", removal, got)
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
