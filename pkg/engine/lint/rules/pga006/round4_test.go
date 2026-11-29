package pga006

import "testing"

// Review #64 round 4, blocker 3: ROLLBACK TO SAVEPOINT undoes SET and SET LOCAL
// made after the savepoint, so it invalidates what is known about lock_timeout
// and PGA006 fires on a later blocking ALTER. SAVEPOINT and RELEASE change no
// setting.
func TestRollbackToSavepointInvalidatesTimeout(t *testing.T) {
	const ddl = "\nALTER TABLE public.customers ADD COLUMN x int;"
	for name, sql := range map[string]string{
		"SET LOCAL after the savepoint": "-- pgairlock:no-transaction\nBEGIN;\nSAVEPOINT s;\nSET LOCAL lock_timeout = '50ms';\nROLLBACK TO s;" + ddl + "\nCOMMIT;",
		"SET after the savepoint":       "-- pgairlock:no-transaction\nBEGIN;\nSAVEPOINT s;\nSET lock_timeout = '50ms';\nROLLBACK TO SAVEPOINT s;" + ddl + "\nCOMMIT;",
		"in the file's transaction":     "SAVEPOINT s;\nSET LOCAL lock_timeout = '50ms';\nROLLBACK TO s;" + ddl,
	} {
		if f := check(sql); len(f) != 1 {
			t.Errorf("%s: %d findings, want 1", name, len(f))
		}
	}
	// Round 5: SAVEPOINT and RELEASE are not modeled either (conservative rule).
	for name, sql := range map[string]string{
		"SAVEPOINT": "SET LOCAL lock_timeout = '2s';\nSAVEPOINT s;" + ddl,
		"RELEASE":   "SAVEPOINT s;\nSET LOCAL lock_timeout = '2s';\nRELEASE SAVEPOINT s;" + ddl,
	} {
		if f := check(sql); len(f) != 1 {
			t.Errorf("%s: %d findings, want 1", name, len(f))
		}
	}
}
