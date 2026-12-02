package cli

import (
	"context"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/pgairlock/pgairlock/internal/envelope"
	"github.com/pgairlock/pgairlock/lab/golden"
	"github.com/pgairlock/pgairlock/pkg/engine/rehearse"
	"github.com/pgairlock/pgairlock/pkg/engine/source"
)

// historyLabFlags are the lab flags lint and plan take for --pending history.
var historyLabFlags = []string{"lab-dsn", "lab-port", "template"}

// registerHistoryLab gives lint and plan the flags that locate the lab, used
// only to read the tool's history table for --pending history (rehearse has
// them already). lo is used as the source's lab.
func (s *sourceFlags) registerHistoryLab(c *cobra.Command, lo *labOptions) {
	s.lab = lo
	c.Flags().StringVar(&lo.dsn, "lab-dsn", "", "with --pending history: lab admin DSN, maintenance database postgres on 127.0.0.1/localhost (default $"+EnvLabDSN+"); the history table is read from a disposable clone of the lab template, never from another database")
	c.Flags().IntVar(&lo.port, "lab-port", 0, "with --pending history: allowed lab port (default $"+golden.LabPortEnv+" or 55432)")
	c.Flags().StringVar(&lo.template, "template", "", "with --pending history: lab template whose history table is read (default $"+EnvTemplate+" or "+defaultTemplate+")")
	s.historyOnly = true
}

// checkHistoryLab refuses lint/plan lab flags without --pending history.
func (s *sourceFlags) checkHistoryLab(c *cobra.Command, p source.Pending) error {
	if !s.historyOnly || p.History {
		return nil
	}
	for _, f := range historyLabFlags {
		if c.Flags().Changed(f) {
			return fmt.Errorf("--%s needs --pending history", f)
		}
	}
	return nil
}

// history reads the tool's history table for --pending history and returns
// the selection with the applied set. The adapter names the table; the lab
// guard refuses a non-lab DSN before connecting; the table is read from a
// disposable clone of the lab template (rehearse.ReadHistory).
func (s *sourceFlags) history(ctx context.Context, a source.Adapter, p source.Pending) (source.Pending, *envelope.Envelope) {
	hs, ok := a.(source.HistorySource)
	if !ok {
		env := failEnv(envelope.CodeInvalidInput, fmt.Sprintf("--pending history is not supported for --from %s", s.from),
			"Select the pending migrations with --pending all or --pending after:<id>.")
		return p, &env
	}
	table, err := hs.HistoryTable(s.options(p))
	if err != nil {
		return p, s.fail(err)
	}
	admin, err := connectLab(ctx, s.lab) // refuses non-lab targets before connecting
	if err != nil {
		env := labFail(err)
		return p, &env
	}
	defer admin.Close(context.Background())
	h, err := rehearse.ReadHistory(ctx, admin, s.lab.template, table, nil)
	if err != nil {
		env := failEnv(envelope.CodeEnvironment, fmt.Sprintf("cannot read the %s history table %s from a clone of the lab template %s: %v", s.from, table, s.lab.template, err),
			"Check that the lab is up and --template names a prepared lab template that holds the "+s.from+" history table, then retry.")
		return p, &env
	}
	p.Applied = &h
	return p, nil
}
