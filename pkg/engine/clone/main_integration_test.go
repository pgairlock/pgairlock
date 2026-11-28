//go:build integration

package clone_test

import (
	"testing"

	"github.com/pgairlock/pgairlock/lab/labtest"
)

// TestMain holds the shared lab lock, so this package never runs against the
// lab Postgres at the same time as another integration test package.
func TestMain(m *testing.M) { labtest.Main(m) }
