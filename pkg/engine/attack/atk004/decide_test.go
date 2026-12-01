package atk004

import (
	"errors"
	"testing"

	"github.com/pgairlock/pgairlock/pkg/engine/attack"
	"github.com/pgairlock/pgairlock/pkg/proof"
)

func TestDecide(t *testing.T) {
	same := attack.TableData{Table: "public.t", RowsRef: 3, RowsWork: 3, SHARef: "sha256:a", SHAWork: "sha256:a"}
	ok := facts{data: []attack.TableData{same}, compared: 12, subjects: []string{"public.t"}}
	for _, c := range []struct {
		name string
		mod  func(f *facts)
		want proof.AttackStatus
		why  string
	}{
		{"inconclusive: no down migration", func(f *facts) { *f = facts{noUndo: true} },
			proof.AttackInconclusive, "expected a down migration, got none (no_down_migration)."},
		{"inconclusive: outside the model", func(f *facts) {
			*f = facts{unsupported: []string{"V1.sql statement 1 (COMMENT ON)", "U1.sql statement 2 (GRANT)"}}
		},
			proof.AttackInconclusive, "expected only objects inside the comparison model, got V1.sql statement 1 (COMMENT ON), U1.sql statement 2 (GRANT)."},
		{"inconclusive: stopped before comparing", func(f *facts) { *f = facts{stopped: "got V failing on the attack clone (42P01)."} },
			proof.AttackInconclusive, "got V failing on the attack clone (42P01)."},
		{"broke: U failed", func(f *facts) {
			*f = facts{undoFailed: true, undoStatement: 2, undoSQLState: "42703", undoError: "boom"}
		},
			proof.AttackBroke, "expected U to succeed, got statement 2 failing with 42703: boom."},
		{"broke: schema diff", func(f *facts) { f.changes = []Change{{Kind: "missing", Object: "column public.t.name"}} },
			proof.AttackBroke, "expected an empty schema diff, got 1 difference(s): missing column public.t.name."},
		{"broke: data differs", func(f *facts) {
			d := same
			d.SHAWork, d.RowsWork = "sha256:b", 2
			f.data = []attack.TableData{d}
		}, proof.AttackBroke, "expected the data restored, got public.t: data differs (3 rows before, 2 after)."},
		{"broke: data comparison failed", func(f *facts) { f.data = []attack.TableData{{Table: "public.t", Err: errors.New("boom")}} },
			proof.AttackBroke, "expected the data restored, got public.t: boom."},
		{"held: column order only", func(f *facts) { f.data[0].ColumnOrderDiffers = true },
			proof.AttackHeld, "expected an empty schema diff and equal data, got an empty diff (12 objects compared) and equal checksums on public.t."},
		{"held", func(f *facts) {},
			proof.AttackHeld, "expected an empty schema diff and equal data, got an empty diff (12 objects compared) and equal checksums on public.t."},
	} {
		f := ok
		f.data = append([]attack.TableData(nil), ok.data...)
		c.mod(&f)
		got, why := decide(f)
		if got != c.want || why != c.why {
			t.Errorf("%s:\n got %q %q\nwant %q %q", c.name, got, why, c.want, c.why)
		}
	}
}
