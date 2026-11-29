package plan

import (
	"strings"
	"testing"

	"github.com/pgairlock/pgairlock/pkg/engine/parse"
)

// Review #141 P1: CREATE INDEX IF NOT EXISTS is skipped when the name already
// exists, so it does not establish the index's owner. A later DROP INDEX is
// unknown unless the existing owner is known, and then it keeps that owner.
func TestPlan_CreateIndexIfNotExistsDoesNotOwnTheIndex(t *testing.T) {
	const sql = "CREATE TABLE public.scratch (id int);\n" +
		"CREATE INDEX IF NOT EXISTS idx ON public.scratch (id);\n" +
		"DROP INDEX public.idx;"
	drop := build(sql).Statements[2]
	if !drop.Unknown || len(drop.Requires) != 0 {
		t.Errorf("unknown owner: drop unknown=%v subjects=%v requires=%v", drop.Unknown, drop.Subjects, drop.Requires)
	}
	known := BuildWith(parse.ParseFile("V.sql", sql), Options{PublicSearchPath: true, Indexes: map[string]string{"public.idx": ci}}).Statements[2]
	if known.Unknown || known.NewTable || strings.Join(known.Subjects, ",") != ci || len(known.Requires) == 0 {
		t.Errorf("known owner: drop unknown=%v new=%v subjects=%v requires=%v", known.Unknown, known.NewTable, known.Subjects, known.Requires)
	}
	plain := build("CREATE TABLE public.scratch (id int);\nCREATE INDEX idx ON public.scratch (id);\nDROP INDEX public.idx;").Statements[2]
	if plain.Unknown || !plain.NewTable {
		t.Errorf("plain create: drop unknown=%v new=%v subjects=%v", plain.Unknown, plain.NewTable, plain.Subjects)
	}
	stale := BuildWith(parse.ParseFile("V.sql", "DROP INDEX public.idx;\nCREATE INDEX IF NOT EXISTS idx ON public.scratch (id);\nDROP INDEX public.idx;"),
		Options{PublicSearchPath: true, Indexes: map[string]string{"public.idx": ci}}).Statements[2]
	if strings.Join(stale.Subjects, ",") == ci {
		t.Errorf("after a drop: re-created index kept the dropped owner: unknown=%v subjects=%v", stale.Unknown, stale.Subjects)
	}
}
