package cli

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/pgairlock/pgairlock/internal/engineadapter"
	"github.com/pgairlock/pgairlock/lab/golden"
)

// labCommand is `pgairlock lab init`: build the lab template from the seeded
// generator and create the least-privilege lab roles, whose passwords are
// written only to the local lab config file (0600). A complete template is kept
// and only the roles and the config are repaired.
func labCommand(d *Deps) *cobra.Command {
	lab := &cobra.Command{Use: "lab", Short: "Prepare the local lab (template and least-privilege roles)"}
	var dsn, template, cfgPath string
	var rows, customers int
	var seed uint64
	var force bool
	init := &cobra.Command{Use: "init", Short: "Build the lab template and the lab roles", Args: cobra.NoArgs,
		Long: `Build the lab template, create the least-privilege lab roles and write the lab config.

When the template already exists and is complete, it is kept as it is and only the roles and the
config are repaired. An incomplete template, or --rows, --customers or --seed with an existing
template, is refused without --force.`,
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
			built := fmt.Sprintf("(%d rows, seed %d) in %s", rows, seed, took.Round(1e6))
			if errors.Is(err, golden.ErrExists) {
				complete, cerr := golden.TemplateComplete(ctx, admin, template)
				switch f := c.Flags(); {
				case cerr != nil:
					return cerr
				case !complete:
					return fmt.Errorf("template %s is incomplete: %w", template, err)
				case f.Changed("rows") || f.Changed("customers") || f.Changed("seed"):
					return fmt.Errorf("template %s: %w; to keep it and repair only the roles and the config, omit --rows, --customers and --seed", template, err)
				}
				built, err = "kept", nil
			}
			if err != nil {
				return err
			}
			lc, err := golden.EnsureRoles(ctx, admin, cfgPath)
			if err != nil {
				return err
			}
			fmt.Fprintf(d.Stdout, "lab ready: template %s %s; roles %s, %s; config %s\n",
				template, built, lc.Rehearse.User, lc.Probe.User, cfgPath)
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
