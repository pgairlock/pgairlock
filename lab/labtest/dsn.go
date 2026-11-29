package labtest

import (
	"os"
	"testing"
)

// EnvDSN names the environment variable holding the admin DSN of the test
// server (the local lab or a CI service).
const EnvDSN = "PGAIRLOCK_TEST_DSN"

// EnvRequireDB, set to "1" (CI), turns a missing EnvDSN from a skip into a
// failure, so a misconfigured integration job cannot pass by skipping.
const EnvRequireDB = "PGAIRLOCK_REQUIRE_DB"

// DSN returns the admin DSN of the test server. Without one the test is
// skipped, unless EnvRequireDB=1, where it fails. Every integration test reads
// the DSN through this helper.
func DSN(t testing.TB) string {
	t.Helper()
	dsn := os.Getenv(EnvDSN)
	if dsn == "" {
		if os.Getenv(EnvRequireDB) == "1" {
			t.Fatalf("%s not set, and %s=1 requires a database", EnvDSN, EnvRequireDB)
		}
		t.Skipf("%s not set", EnvDSN)
	}
	return dsn
}
