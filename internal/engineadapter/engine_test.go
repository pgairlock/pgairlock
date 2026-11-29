package engineadapter

import (
	"context"
	"testing"

	"github.com/pgairlock/pgairlock/internal/app"
	"github.com/pgairlock/pgairlock/internal/store"
)

var _ app.Engine = (*Engine)(nil)

func change(files ...store.File) app.Change {
	return app.Change{Change: store.Change{ID: 7}, Files: files}
}

func TestLintRunsRegisteredRules(t *testing.T) {
	e := New(Config{})
	got, err := e.Lint(context.Background(), change(store.File{Kind: "V", Name: "V2__idx.sql", Body: []byte("CREATE INDEX ON customer_interactions (kind);\n"), Transactional: true}))
	if err != nil {
		t.Fatal(err)
	}
	rules := map[string]int{}
	for _, f := range got {
		rules[f.Rule] = f.Statement
	}
	if rules["PGA001"] != 1 || rules["PGA006"] != 1 {
		t.Fatalf("findings = %+v, want PGA001 and PGA006 on statement 1", got)
	}
	clean, _ := e.Lint(context.Background(), change(store.File{Kind: "V", Name: "V2.sql", Body: []byte("-- pgairlock:no-transaction\nCREATE INDEX CONCURRENTLY ON customer_interactions (kind);\n")}))
	if len(clean) != 0 {
		t.Fatalf("clean file: %+v", clean)
	}
}

func TestFilesRequireExactlyOneForward(t *testing.T) {
	if _, _, err := files(change()); err == nil {
		t.Fatal("no V file accepted")
	}
	v := store.File{Kind: "V", Name: "V1.sql", Body: []byte("SELECT 1;")}
	if _, _, err := files(change(v, v)); err == nil {
		t.Fatal("two V files accepted")
	}
	u := store.File{Kind: "U", Name: "U1.sql", Body: []byte("SELECT 1;")}
	fwd, undo, err := files(change(u, v))
	if err != nil || fwd.Name != "V1.sql" || undo == nil || undo.Name != "U1.sql" {
		t.Fatalf("fwd=%+v undo=%+v err=%v", fwd, undo, err)
	}
}

func TestUnconfiguredEngineRefusesRehearsal(t *testing.T) {
	e := New(Config{})
	if _, err := e.Manifest(context.Background(), change(store.File{Kind: "V", Name: "V1.sql", Body: []byte("SELECT 1;")})); err == nil {
		t.Fatal("manifest without a lab DSN must fail")
	}
}
