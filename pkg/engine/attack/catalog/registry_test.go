package catalog

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pgairlock/pgairlock/pkg/engine/attack"
	"github.com/pgairlock/pgairlock/pkg/engine/parse"
	"github.com/pgairlock/pgairlock/pkg/engine/plan"
)

// Every attack has doc, bad and good fixtures; the bad fixture is a plan the
// attack applies to (it is required by the operation table).
func TestRegistry_EveryAttackHasBadAndGood(t *testing.T) {
	want := []string{"ATK-001", "ATK-003", "ATK-004", "ATK-005a", "ATK-005b", "ATK-006"}
	var got []string
	for _, a := range attack.All() {
		got = append(got, a.ID())
		dir := filepath.Join("..", strings.ToLower(strings.ReplaceAll(a.ID(), "-", "")))
		for _, f := range []string{"attack.go", "doc.md", "bad.sql", "good.sql"} {
			if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
				t.Errorf("%s: missing %s", a.ID(), filepath.Join(dir, f))
			}
		}
		fx := a.Fixtures()
		if strings.TrimSpace(fx.Bad) == "" || strings.TrimSpace(fx.Good) == "" || strings.TrimSpace(fx.Doc) == "" {
			t.Errorf("%s: empty fixture", a.ID())
			continue
		}
		if len(a.Subjects(plan.Build(parse.ParseFile("V.sql", fx.Bad)))) == 0 {
			t.Errorf("%s: the bad fixture does not require this attack", a.ID())
		}
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("registered attacks %v, want %v", got, want)
	}
}
