//go:build integration

package rehearse_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/pgairlock/pgairlock/lab/golden"
	"github.com/pgairlock/pgairlock/pkg/proof"
)

func TestRehearse_ChangeClass(t *testing.T) {
	opts := golden.TestOptions
	opts.Database = fmt.Sprintf("pgairlock_c20_%d", time.Now().UnixNano())
	opts.Force = false
	a := admin(t, opts)
	t.Cleanup(func() {
		name := pgx.Identifier{opts.Database}.Sanitize()
		if _, err := a.Exec(context.Background(), "ALTER DATABASE "+name+" IS_TEMPLATE false"); err != nil {
			t.Error(err)
			return
		}
		if _, err := a.Exec(context.Background(), "DROP DATABASE "+name); err != nil {
			t.Error(err)
		}
	})
	for _, tt := range []struct {
		name, sql string
		class     proof.ChangeClass
		oneWay    bool
	}{
		{"index", "CREATE INDEX c20_idx ON public.customers(name)", proof.ClassExpand, false},
		{"add", "ALTER TABLE public.customers ADD COLUMN c20_note text", proof.ClassExpand, false},
		{"drop", "ALTER TABLE public.customers DROP COLUMN name", proof.ClassOneWay, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p := rehearseWithRoles(t, opts, a, roles(t, a), "V.sql", tt.sql, nil)
			if p.Change.Class != tt.class {
				t.Fatalf("class=%s, want %s", p.Change.Class, tt.class)
			}
			if len(p.Change.Statements) != 1 || p.Change.Statements[0].OneWay != tt.oneWay {
				t.Fatalf("statements=%+v", p.Change.Statements)
			}
		})
	}
}
