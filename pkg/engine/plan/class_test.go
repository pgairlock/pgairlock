package plan

import (
	"github.com/pgairlock/pgairlock/pkg/engine/parse"
	"testing"
)

func TestStatementOneWay(t *testing.T) {
	for _, tt := range []struct {
		sql  string
		want bool
	}{
		{"CREATE INDEX i ON public.t (id)", false},
		{"ALTER TABLE public.t ADD COLUMN x text", false},
		{"ALTER TABLE public.t RENAME COLUMN x TO y", true},
		{"ALTER TABLE public.t RENAME TO u", true},
		{"ALTER TABLE public.t DROP COLUMN x", true},
		{"DROP TABLE public.t", true},
		{"ALTER TABLE public.t ALTER COLUMN x TYPE bigint", true},
		{"ALTER TABLE public.t ADD COLUMN y text, DROP COLUMN x", true},
		{"ALTER TABLE t DROP COLUMN x", true},
		{"ALTER INDEX public.i RENAME TO j", true},
	} {
		t.Run(tt.sql, func(t *testing.T) {
			s := Build(parse.ParseFile("V.sql", tt.sql)).Statements[0]
			if s.OneWay != tt.want || s.Proof().OneWay != tt.want {
				t.Fatalf("plan/proof marker = %v/%v, want %v", s.OneWay, s.Proof().OneWay, tt.want)
			}
		})
	}
}

func TestChangeClass(t *testing.T) {
	for _, tt := range []struct{ sql, down, want string }{
		{"CREATE INDEX i ON public.t (id)", "", "expand"},
		{"ALTER TABLE public.t ADD COLUMN x text", "", "expand"},
		{"CREATE TABLE public.u (id int)", "", "expand"},
		{"ALTER TABLE public.t DROP COLUMN x", "ALTER TABLE public.t ADD COLUMN x text", "one_way"},
		{"ALTER TABLE public.t RENAME TO u", "ALTER TABLE public.u RENAME TO t", "one_way"},
		{"DROP TABLE public.t", "CREATE TABLE public.t (id int)", "one_way"},
		{"ALTER TABLE public.t ALTER COLUMN x TYPE bigint", "", "one_way"},
		{"CREATE INDEX j ON public.t(id); ALTER TABLE public.t DROP COLUMN x", "", "one_way"},
		{"DROP INDEX public.i", "CREATE INDEX i ON public.t(id)", "contract"},
		{"DROP INDEX public.i", "CREATE INDEX j ON public.t(id)", "one_way"},
		{"DROP INDEX public.i", "CREATE INDEX i ON public.other(id)", "one_way"},
		{"DROP INDEX public.i", "", "one_way"},
		{"DROP INDEX public.i", "CREATE INDEX i ON public.t(id); DROP INDEX public.i", "one_way"},
		{"ALTER TABLE public.t DROP CONSTRAINT c", "ALTER TABLE public.t ADD CONSTRAINT c CHECK (id > 0)", "contract"},
		{"ALTER TABLE public.t ADD COLUMN x int NOT NULL", "", "one_way"},
		{"UPDATE public.t SET id=0", "", "one_way"},
		{"SET lock_timeout='1s'; CREATE INDEX i ON public.t(id)", "", "expand"},
		{"", "", "one_way"},
	} {
		t.Run(tt.sql+tt.down, func(t *testing.T) {
			p := BuildWith(parse.ParseFile("V.sql", tt.sql), Options{Indexes: map[string]string{"public.i": "public.t"}, Constraints: map[string]string{"public.t.c": ""}})
			var down *Plan
			if tt.down != "" {
				d := Build(parse.ParseFile("U.sql", tt.down))
				down = &d
			}
			if got := p.ChangeClass(down); string(got) != tt.want {
				t.Fatalf("class=%s, want %s", got, tt.want)
			}
		})
	}
}
