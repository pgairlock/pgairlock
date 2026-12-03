package drizzle

import (
	"reflect"
	"testing"

	"github.com/pgairlock/pgairlock/pkg/engine/source"
)

// Journal order a (100), b (300), c (200).
func loadHistory(t *testing.T, h *source.History) (source.Result, error) {
	t.Helper()
	dir := project(t, `"pg": "8.0.0"`, map[string]string{
		"meta/_journal.json": `{"version":"7","dialect":"postgresql","entries":[{"tag":"a","when":100},{"tag":"b","when":300},{"tag":"c","when":200}]}`,
		"a.sql":              "SELECT 1;", "b.sql": "SELECT 2;", "c.sql": "SELECT 3;"})
	return Adapter{}.Load(source.Options{Dir: dir, ToolVersion: "0.45.4", Pending: source.Pending{History: true, Applied: h}})
}

func at(ms ...int64) *source.History {
	h := &source.History{}
	for _, m := range ms {
		h.Drizzle = append(h.Drizzle, &m)
	}
	return h
}

// Selection as drizzle-orm's migrator (dialect.ts L88-L109 at 0.45.4).
func TestDrizzleHistory_Selects(t *testing.T) {
	for name, c := range map[string]struct {
		h    *source.History
		want []string
	}{
		"no table":    {&source.History{Missing: true}, []string{"a", "b", "c"}},
		"empty table": {at(), []string{"a", "b", "c"}},
		"a applied":   {at(100), []string{"b", "c"}},
		"a, c":        {at(200, 100), []string{"b"}},
		"all applied": {at(100, 200, 300), nil},
	} {
		r, err := loadHistory(t, c.h)
		if err != nil || !reflect.DeepEqual(r.Source.Pending, c.want) {
			t.Errorf("%s: pending %v, %v; want %v", name, r.Source.Pending, err, c.want)
		}
	}
}

// Drizzle skips an unapplied migration whose "when" is not newer than the last
// applied one without a word. Until the proof can carry that warning (M-AC7),
// the state is refused instead of dropping the migration silently.
func TestDrizzleHistory_Refuses(t *testing.T) {
	for reason, c := range map[string]struct {
		path string
		h    *source.History
	}{
		"not read":                     {"", nil},
		"Drizzle will skip c":          {journalPath, at(100, 300)},
		"null created_at":              {"", &source.History{Drizzle: []*int64{nil}}},
		"also has app.my_drizzle_hist": {"", &source.History{Missing: true, Others: []string{"app.my_drizzle_hist"}}},
	} {
		_, err := loadHistory(t, c.h)
		wantSemanticsError(t, err, c.path, reason)
	}
}
