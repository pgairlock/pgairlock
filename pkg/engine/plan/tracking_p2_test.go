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
