// Command labgen builds the deterministic lab template database pgairlock_golden.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"

	"github.com/pgairlock/pgairlock/lab/golden"
)

func main() {
	dsn := flag.String("dsn", golden.DefaultDSN, "admin DSN (maintenance database postgres on 127.0.0.1/localhost, lab port only)")
	db := flag.String("db", "pgairlock_golden", "template database name")
	rows := flag.Int("rows", 2_000_000, "customer_interactions rows (sentinel excluded)")
	customers := flag.Int("customers", 50_000, "customers rows (sentinel excluded)")
	seed := flag.Uint64("seed", 42, "generator seed")
	force := flag.Bool("force", false, "drop and recreate the template if it exists")
	labPort := flag.Int("lab-port", 0, "allowed lab port (default $PGAIRLOCK_LAB_PORT or 55432)")
	roles := flag.Bool("roles", true, "create or repair the least-privilege lab roles and write their passwords to -lab-config (0600)")
	labConfig := flag.String("lab-config", golden.DefaultLabConfigPath(), "lab config file (never commit it)")
	flag.Parse()
	if err := run(*dsn, *labPort, golden.Options{Database: *db, Customers: *customers, Interactions: *rows, Seed: *seed, Force: *force}); err != nil {
		fmt.Fprintln(os.Stderr, "labgen:", err)
		os.Exit(1)
	}
	if *roles {
		if err := ensureRoles(*dsn, *labPort, *labConfig); err != nil {
			fmt.Fprintln(os.Stderr, "labgen: roles:", err)
			os.Exit(1)
		}
		fmt.Printf("labgen: lab roles ready, config %s\n", *labConfig)
	}
}

func run(dsn string, labPort int, opts golden.Options) error {
	ctx := context.Background()
	admin, err := golden.ConnectLab(ctx, dsn, labPort)
	if err != nil {
		return err
	}
	defer admin.Close(ctx)
	d, err := golden.Generate(ctx, admin, opts)
	if errors.Is(err, golden.ErrExists) {
		fmt.Printf("labgen: %s exists, kept (use -force to rebuild)\n", opts.Database)
		return nil
	}
	if err != nil {
		return err
	}
	fmt.Printf("labgen: %s ready (customers=%d interactions=%d seed=%d) in %s\n",
		opts.Database, opts.Customers, opts.Interactions, opts.Seed, d.Round(1e6))
	return nil
}

func ensureRoles(dsn string, labPort int, path string) error {
	ctx := context.Background()
	admin, err := golden.ConnectLab(ctx, dsn, labPort)
	if err != nil {
		return err
	}
	defer admin.Close(ctx)
	_, err = golden.EnsureRoles(ctx, admin, path)
	return err
}
