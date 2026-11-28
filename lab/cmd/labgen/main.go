// Command labgen builds the deterministic lab template database pgairlock_golden.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"

	"github.com/jackc/pgx/v5"
	"github.com/pgairlock/pgairlock/lab/golden"
)

func main() {
	dsn := flag.String("dsn", golden.DefaultDSN, "admin DSN (maintenance database postgres, loopback only)")
	db := flag.String("db", "pgairlock_golden", "template database name")
	rows := flag.Int("rows", 2_000_000, "customer_interactions rows (sentinel excluded)")
	customers := flag.Int("customers", 50_000, "customers rows (sentinel excluded)")
	seed := flag.Uint64("seed", 42, "generator seed")
	force := flag.Bool("force", false, "drop and recreate the template if it exists")
	flag.Parse()

	if err := run(*dsn, golden.Options{Database: *db, Customers: *customers, Interactions: *rows, Seed: *seed, Force: *force}); err != nil {
		fmt.Fprintln(os.Stderr, "labgen:", err)
		os.Exit(1)
	}
}

func run(dsn string, opts golden.Options) error {
	ctx := context.Background()
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		return err
	}
	if err := golden.CheckLabHost(cfg.Host); err != nil {
		return err
	}
	admin, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return err
	}
	defer admin.Close(ctx)
	d, err := golden.Generate(ctx, admin, opts)
	if err != nil {
		return err
	}
	fmt.Printf("labgen: %s ready (customers=%d interactions=%d seed=%d) in %s\n",
		opts.Database, opts.Customers, opts.Interactions, opts.Seed, d.Round(1e6))
	return nil
}
