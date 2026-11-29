package pga006

import "testing"

// Review #64 round 5: transaction control in the middle of the file resets
// what is known about lock_timeout for the rest of the file (only a leading
// BEGIN and a trailing COMMIT are modeled), so PGA006 fires on a later
// blocking ALTER.
func TestMidFileTransactionControlResetsTimeouts(t *testing.T) {
	const ddl = "\nALTER TABLE public.customers ADD COLUMN x int;"
	for name, sql := range map[string]string{
		// A: the chained transaction keeps the committed zero; a stale snapshot restored 50ms.
		"COMMIT AND CHAIN then ROLLBACK": "-- pgairlock:no-transaction\nSET lock_timeout = '50ms';\nBEGIN;\nSET lock_timeout = 0;\nCOMMIT AND CHAIN;\nROLLBACK;" + ddl,
		// B: COMMIT ends the engine's transaction; the SET LOCAL after it has no effect.
		"COMMIT then SET LOCAL in a transactional file": "COMMIT;\nSET LOCAL lock_timeout = '50ms';" + ddl,
		"SAVEPOINT then SET LOCAL":                      "SAVEPOINT s;\nSET LOCAL lock_timeout = '2s';\nRELEASE s;" + ddl,
		"session SET after a mid-file COMMIT":           "-- pgairlock:no-transaction\nBEGIN;\nCOMMIT;\nSET lock_timeout = '2s';" + ddl,
	} {
		if f := check(sql); len(f) != 1 {
			t.Errorf("%s: %d findings, want 1", name, len(f))
		}
	}
	for name, sql := range map[string]string{
		"leading BEGIN, trailing COMMIT":      "-- pgairlock:no-transaction\nBEGIN;\nSET LOCAL lock_timeout = '2s';" + ddl + "\nCOMMIT;",
		"session SET, no transaction control": "-- pgairlock:no-transaction\nSET lock_timeout = '2s';" + ddl,
		// The canonical safe shape: the session setting is in force for the whole transaction.
		"SET then BEGIN … COMMIT":                 "SET lock_timeout='2s';\nBEGIN;" + ddl + "\nCOMMIT;",
		"SET then BEGIN … COMMIT, no-transaction": "-- pgairlock:no-transaction\nSET lock_timeout = '2s';\nBEGIN;" + ddl + "\nCOMMIT;",
	} {
		if f := check(sql); len(f) != 0 {
			t.Errorf("%s: %+v, want none", name, f)
		}
	}
}
