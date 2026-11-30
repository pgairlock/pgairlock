//go:build integration

package clone

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"
)

func TestTemplateFlagsRequiredByBothCreatePaths(t *testing.T) {
	ctx := context.Background()
	a := adminConn(t)
	template := ensureTinyTemplate(t, a)
	for _, flags := range []string{"IS_TEMPLATE true ALLOW_CONNECTIONS true", "IS_TEMPLATE false ALLOW_CONNECTIONS false"} {
		if _, err := a.Exec(ctx, "ALTER DATABASE "+pgx.Identifier{template}.Sanitize()+" "+flags); err != nil {
			t.Fatal(err)
		}
		for _, legacy := range []bool{false, true} {
			name := cloneName(t, "flags")
			var err error
			if legacy {
				_, err = CreateFromTemplate(ctx, a, template, name)
				if err == nil {
					_ = Drop(ctx, a, name)
				}
			} else {
				l, acquireErr := Acquire(ctx, testConfig(t, "source-flags"))
				if acquireErr != nil {
					t.Fatal(acquireErr)
				}
				_, err = l.CreateClone(ctx, template, name)
				if err == nil {
					_ = l.DropClone(ctx, name)
				}
				l.Release()
			}
			if !errors.Is(err, ErrNotLabTemplate) {
				t.Errorf("legacy=%v flags=%s: got %v, want source_not_lab_template", legacy, flags, err)
			}
			if dbExists(t, a, name) {
				t.Error("refused source left a clone")
			}
		}
	}
}
