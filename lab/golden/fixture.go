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

// EnsureTestTemplate creates TestTemplate unless it already exists.
func EnsureTestTemplate(ctx context.Context, admin *pgx.Conn) error {
	_, err := Generate(ctx, admin, TestOptions)
	if errors.Is(err, ErrExists) {
		return nil
	}
	return err
}
