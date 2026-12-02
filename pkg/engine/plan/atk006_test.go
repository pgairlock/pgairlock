package plan

import (
	"slices"
	"testing"

	"github.com/pgairlock/pgairlock/pkg/engine/parse"
)

// V-AC4: ATK-006 (SHARE UPDATE EXCLUSIVE blocker) is required for statements
// whose lock conflicts with SHARE UPDATE EXCLUSIVE and with writes, and not
// for statements that take only SHARE UPDATE EXCLUSIVE.
func TestPlan_ATK006Wiring(t *testing.T) {
	for _, c := range []struct {
		sql  string
		want bool
	}{
		{"CREATE INDEX i ON public.t (a);", true},
		{"ALTER TABLE public.t ADD COLUMN b int;", true},
		{"ALTER TABLE public.t ADD CONSTRAINT f FOREIGN KEY (a) REFERENCES public.u (id) NOT VALID;", true},
		{"-- pgairlock:no-transaction\nCREATE INDEX CONCURRENTLY i ON public.t (a);", false},
	} {
		p := Build(parse.ParseFile("V1__x.sql", c.sql))
		var s Statement
		for _, st := range p.Statements {
			if st.Operation != SetOp {
				s = st
			}
		}
		if got := slices.Contains(s.Requires, ATK006); got != c.want {
			t.Errorf("%q (%s, %s): requires ATK-006 = %v, want %v (%v)", c.sql, s.Operation, s.Lock, got, c.want, s.Requires)
		}
	}
}
