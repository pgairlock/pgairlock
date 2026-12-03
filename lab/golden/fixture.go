package golden

import (
	"context"
	"errors"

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

// TemplateComplete reports whether the template database exists and is sealed
// (datistemplate, no connections), which Generate does as its last step. A
// database left by an interrupted build is not complete.
func TemplateComplete(ctx context.Context, admin *pgx.Conn, database string) (complete bool, err error) {
	err = admin.QueryRow(ctx, `SELECT datistemplate AND NOT datallowconn FROM pg_database WHERE datname = $1`, database).Scan(&complete)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return complete, err
}

// EnsureTemplate creates the template described by opts unless a complete one
// exists; an incomplete one is rebuilt. Callers serialize with the lab test
// lock (lab/labtest).
func EnsureTemplate(ctx context.Context, admin *pgx.Conn, opts Options) error {
	complete, err := TemplateComplete(ctx, admin, opts.Database)
	if err != nil || complete {
		return err
	}
	opts.Force = true
	_, err = Generate(ctx, admin, opts)
	return err
}
