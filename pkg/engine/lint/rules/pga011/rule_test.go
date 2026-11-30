package pga011_test

import (
	"strings"
	"testing"

	"github.com/pgairlock/pgairlock/pkg/engine/lint"
	_ "github.com/pgairlock/pgairlock/pkg/engine/lint/rules"
	"github.com/pgairlock/pgairlock/pkg/engine/parse"
	"github.com/pgairlock/pgairlock/pkg/engine/plan"
)

func TestNotNull(t *testing.T) {
	for _, tc := range []struct {
		sql  string
		want int
	}{
		{"ALTER TABLE public.t ADD COLUMN n int NOT NULL", 1},
		{"ALTER TABLE public.t ALTER COLUMN n SET NOT NULL", 1},
		{"ALTER TABLE public.t ADD COLUMN n int", 0},
		{"ALTER TABLE public.t ADD COLUMN n int NOT NULL DEFAULT 0", 0},
		{"ALTER TABLE public.t ALTER COLUMN n DROP NOT NULL", 0},
		{"CREATE TABLE public.t (id int); ALTER TABLE public.t ADD COLUMN n int NOT NULL; ALTER TABLE public.t ALTER COLUMN id SET NOT NULL", 0},
		{"CREATE TABLE IF NOT EXISTS public.t (id int); ALTER TABLE public.t ADD COLUMN n int NOT NULL", 1},
		{"ALTER TABLE public.t ADD COLUMN a int, ADD COLUMN b int NOT NULL, ALTER COLUMN c SET NOT NULL", 2},
	} {
		t.Run(tc.sql, func(t *testing.T) {
			fs := lint.Run(plan.Build(parse.ParseFile("test.sql", tc.sql)), lint.Rules())
			var own []lint.Finding
			for _, f := range fs {
				if f.Rule == "PGA011" {
					own = append(own, f)
				}
			}
			if len(own) != tc.want {
				t.Fatalf("got %+v; want %d PGA011 findings", fs, tc.want)
			}
			for _, f := range own {
				if f.Severity != lint.Error || !strings.Contains(f.Fix, "VALIDATE CONSTRAINT") || f.Line < 1 {
					t.Fatalf("incomplete finding: %+v", f)
				}
			}
		})
	}
}
