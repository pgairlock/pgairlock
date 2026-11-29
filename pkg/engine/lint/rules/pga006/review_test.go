package pga006

import "testing"

// Review #64 B6: a lock_timeout counts only while it is in force.
func TestTimeoutMustBeInForce(t *testing.T) {
	const ddl = "\nALTER TABLE customers ADD COLUMN x int;"
	for name, sql := range map[string]string{
		"RESET ALL clears it":                   "SET lock_timeout = '50ms';\nRESET ALL;" + ddl,
		"RESET lock_timeout clears it":          "SET lock_timeout = '50ms';\nRESET lock_timeout;" + ddl,
		"SET LOCAL in autocommit has no effect": "-- pgairlock:no-transaction\nSET LOCAL lock_timeout = '50ms';" + ddl,
		"SET LOCAL ends at COMMIT":              "-- pgairlock:no-transaction\nBEGIN;\nSET LOCAL lock_timeout = '50ms';\nCOMMIT;" + ddl,
		"SET LOCAL ends at ROLLBACK":            "-- pgairlock:no-transaction\nBEGIN;\nSET LOCAL lock_timeout = '50ms';\nROLLBACK;" + ddl,
		"0min is zero":                          "SET lock_timeout = '0min';" + ddl,
		"0.0s is zero":                          "SET lock_timeout = '0.0s';" + ddl,
		"0 h is zero":                           "SET lock_timeout = '0 h';" + ddl,
		"an unparseable value does not count":   "SET lock_timeout = 'soon';" + ddl,
		"SET SESSION then RESET ALL":            "SET SESSION lock_timeout = '1s';\nRESET ALL;" + ddl,
		"a statement_timeout is not a lock one": "SET statement_timeout = '1s';" + ddl,
		"set_config is not modeled":             "SELECT set_config('lock_timeout', '1s', false);" + ddl,
		// Round 5: a COMMIT in the middle of the file is not modeled; no timeout counts after it.
		"session SET before a mid-file COMMIT": "-- pgairlock:no-transaction\nBEGIN;\nSET lock_timeout = '50ms';\nCOMMIT;" + ddl,
	} {
		if f := check(sql); len(f) != 1 {
			t.Errorf("%s: %d findings, want 1", name, len(f))
		}
	}
	for name, sql := range map[string]string{
		"SET LOCAL inside the file's transaction": "SET LOCAL lock_timeout = '2s';" + ddl,
		"SET LOCAL inside an explicit BEGIN":      "-- pgairlock:no-transaction\nBEGIN;\nSET LOCAL lock_timeout = '2s';" + ddl + "\nCOMMIT;",
		"1min":                                    "SET lock_timeout = '1min';" + ddl,
		"integer milliseconds":                    "SET lock_timeout = 500;" + ddl,
	} {
		if f := check(sql); len(f) != 0 {
			t.Errorf("%s: %+v, want none", name, f)
		}
	}
}
