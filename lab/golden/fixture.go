package golden

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// TestTemplate is the small template used by integration tests.
const TestTemplate = "pgairlock_golden_it"

// TestOptions is the small, fast fixture for integration tests (100k rows).
var TestOptions = Options{Database: TestTemplate, Customers: 5000, Interactions: 100_000, Seed: 42}

// ScenarioTemplate is the larger template for scenario tests, sized so that a
// plain CREATE INDEX blocks writes for several hundred milliseconds.
const ScenarioTemplate = "pgairlock_golden_it_1m"

// ScenarioOptions builds ScenarioTemplate (1M rows).
var ScenarioOptions = Options{Database: ScenarioTemplate, Customers: 20_000, Interactions: 1_000_000, Seed: 42}

// EnsureTestTemplate creates TestTemplate unless a complete one exists.
func EnsureTestTemplate(ctx context.Context, admin *pgx.Conn) error {
	return EnsureTemplate(ctx, admin, TestOptions)
}

// EnsureTemplate creates the template described by opts unless a complete one
// exists. A template is complete only once it is marked datistemplate, which
// Generate does as its last step; a database left by an interrupted build is
// rebuilt. Callers serialize with the lab test lock (lab/labtest).
func EnsureTemplate(ctx context.Context, admin *pgx.Conn, opts Options) error {
	var complete bool
	err := admin.QueryRow(ctx, `SELECT datistemplate AND NOT datallowconn FROM pg_database WHERE datname = $1`, opts.Database).Scan(&complete)
	switch {
	case err == nil && complete:
		return nil
	case err != nil && err != pgx.ErrNoRows:
		return err
	}
	opts.Force = true
	_, err = Generate(ctx, admin, opts)
	return err
}
