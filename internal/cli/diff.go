package cli

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/pgairlock/pgairlock/internal/envelope"
	"github.com/pgairlock/pgairlock/pkg/engine/diff"
	"github.com/pgairlock/pgairlock/pkg/engine/parse"
)

type diffData struct {
	Old string `json:"old"`
	New string `json:"new"`
	diff.Result
}

func diffCommand(d *Deps) *cobra.Command {
	var asJSON bool
	c := &cobra.Command{
		Use:   "diff OLD.sql NEW.sql",
		Short: "Derive the DDL that turns one schema dump (pg_dump --schema-only) into another",
		Long: "Derive the DDL that turns OLD.sql into NEW.sql: add and drop table, column, index and constraint, and column type changes.\n" +
			"Every other difference is reported as unknown, never ignored.",
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			start := d.Now()
			var schemas [2]parse.Schema
			for i, path := range args {
				b, err := os.ReadFile(path)
				if err != nil {
					return emit(d, asJSON, start, failEnv(envelope.CodeInvalidInput, fmt.Sprintf("cannot read %s: %v", path, err),
						"Pass two existing schema dumps, for example from pg_dump --schema-only."), 0, nil)
				}
				schemas[i] = parse.ParseSchema(path, string(b))
			}
			data := diffData{Old: args[0], New: args[1], Result: diff.Schemas(schemas[0], schemas[1])}
			env := envelope.OK(data)
			env.NextAction = "Save the statements as a migration file and run pgairlock plan and pgairlock lint on it."
			if n := len(data.Unknown); n > 0 {
				env.Hints = append(env.Hints, fmt.Sprintf("%d difference(s) are not derived (see unknown); write them by hand or confirm they do not matter.", n))
			}
			return emit(d, asJSON, start, env, envelope.ExitOK, func(w io.Writer) {
				for _, s := range data.Statements {
					fmt.Fprintf(w, "%s;\n", s.SQL)
				}
				for _, u := range data.Unknown {
					side, what := "new", u.Reason // line numbers are in the new dump unless only in the old one
					if u.Side == "old" {
						side = "old"
					}
					if u.Object != "" {
						what = u.Object + ": " + what
					}
					fmt.Fprintf(w, "-- unknown (%s line %d): %s: %s\n", side, u.Line, what, strings.Join(strings.Fields(u.SQL), " "))
				}
				if n := len(data.Unknown); n > 0 {
					fmt.Fprintf(d.Stderr, "pgairlock diff: %d difference(s) not derived; see the -- unknown lines.\n", n)
				}
			})
		},
	}
	c.Flags().BoolVar(&asJSON, "json", false, "print the JSON envelope")
	return c
}
