package cli

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/pgairlock/pgairlock/internal/engineadapter"
	"github.com/pgairlock/pgairlock/lab/golden"
)

// labCommand is `pgairlock lab init`: build the lab template from the seeded
// generator and create the least-privilege lab roles, whose passwords are
// written only to the local lab config file (0600).
func labCommand(d *Deps) *cobra.Command {
	lab := &cobra.Command{Use: "lab", Short: "Prepare the local lab (template and least-privilege roles)"}
	var dsn, template, cfgPath string
	var rows, customers int
	var seed uint64
	var force bool
	init := &cobra.Command{Use: "init", Short: "Build the lab template and the lab roles", Args: cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			ctx := c.Context()
			if dsn == "" {
				dsn = d.Getenv(engineadapter.EnvLabDSN)
			}
			if dsn == "" {
				dsn = golden.DefaultDSN
			}
			if cfgPath == "" {
				cfgPath = d.Getenv(golden.EnvLabConfig)
			}
			if cfgPath == "" {
				cfgPath = golden.DefaultLabConfigPath()
			}
			admin, err := golden.ConnectLab(ctx, dsn, 0)
			if err != nil {
				return err
			}
			defer admin.Close(ctx)
			took, err := golden.Generate(ctx, admin, golden.Options{Database: template, Customers: customers, Interactions: rows, Seed: seed, Force: force})
			if err != nil {
				return err
			}
			if _, err := golden.EnsureRoles(ctx, admin, cfgPath); err != nil {
				return err
			}
			fmt.Fprintf(d.Stdout, "lab ready: template %s (%d rows, seed %d) in %s; roles %s, %s; config %s\n",
				template, rows, seed, took.Round(1e6), golden.RehearseRole, golden.ProbeRole, cfgPath)
			return nil
		}}
	init.Flags().StringVar(&dsn, "dsn", "", "lab admin DSN (default $"+engineadapter.EnvLabDSN+" or the local lab)")
	init.Flags().StringVar(&template, "template", "pgairlock_golden", "template database name")
	init.Flags().IntVar(&rows, "rows", 2_000_000, "customer_interactions rows")
	init.Flags().IntVar(&customers, "customers", 50_000, "customers rows")
	init.Flags().Uint64Var(&seed, "seed", 42, "generator seed")
	init.Flags().BoolVar(&force, "force", false, "rebuild the template if it exists")
	init.Flags().StringVar(&cfgPath, "lab-config", "", "lab config file (default $"+golden.EnvLabConfig+" or ~/.config/pgairlock/lab.json)")
	lab.AddCommand(init)
	return lab
}
