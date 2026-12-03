//go:build integration

package cli

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/pgairlock/pgairlock/lab/golden"
	"github.com/pgairlock/pgairlock/lab/labtest"
)

// labStructure keeps what a lab-dependent output must share with its quote:
// the line layout and the first two words of each line (for doctor: the
// check name and its status). Details such as versions, sizes, paths and
// role names depend on the lab and are not compared.
func labStructure(s string) []string {
	var out []string
	for _, l := range strings.Split(normaliseOutput(s), "\n") {
		f := strings.Fields(l)
		out = append(out, strings.Join(f[:min(2, len(f))], " "))
	}
	return out
}

// Issue #263: lab outputs the docs quote (<!-- output-lab: … -->) are run on
// the test lab, with its DSN, port, lab config and template appended as flags.
func TestDocumentedLabOutputs(t *testing.T) {
	ctx := context.Background()
	dsn := labtest.DSN(t)
	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close(ctx)
	if err := golden.EnsureTestTemplate(ctx, admin); err != nil {
		t.Fatal(err)
	}
	_, cfg := labtest.Roles(t, admin)
	lab := []string{"--lab-dsn", dsn, "--lab-port", fmt.Sprint(admin.Config().Port), "--lab-config", cfg, "--template", golden.TestTemplate}
	n := 0
	for _, q := range repoDocQuotes(t) {
		if q.Kind != "output-lab" {
			continue
		}
		n++
		if !q.Fenced {
			t.Errorf("%s: a lab quote must be a fenced block", q.Where)
			continue
		}
		args := append(strings.Fields(strings.TrimPrefix(q.Arg, "pgairlock ")), lab...)
		out, code, err := runDocCommand(args, func(string) string { return "" })
		if err != nil || code != 0 {
			t.Errorf("%s: pgairlock %s exited %d: %v\n%s", q.Where, q.Arg, code, err, out)
			continue
		}
		if got, want := labStructure(out), labStructure(q.Text); !slices.Equal(got, want) {
			t.Errorf("%s: structure of `%s` differs:\n--- docs\n%s\n--- real\n%s", q.Where, q.Arg, strings.Join(want, "\n"), strings.Join(got, "\n"))
		}
	}
	if n == 0 {
		t.Fatal("no output-lab quotes found; did the markers get lost?")
	}
}
