package pga007

import "testing"

// Review #64 B7: an explicit BEGIN in a no-transaction file still runs
// CREATE INDEX CONCURRENTLY inside a transaction.
func TestConcurrentlyInsideExplicitBegin(t *testing.T) {
	f := check("-- pgairlock:no-transaction\nBEGIN;\nCREATE INDEX CONCURRENTLY ON customers (name);\nCOMMIT;\nCREATE INDEX CONCURRENTLY ON customers (email);")
	if len(f) != 1 || f[0].Statement != 2 {
		t.Fatalf("findings = %+v, want one on statement 2", f)
	}
}
