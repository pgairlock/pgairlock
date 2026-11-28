package pga008

import "testing"

// Review #64 major 9: a drop that also names a new table still drops the existing one.
func TestMixedDropReportsTheExistingTable(t *testing.T) {
	f := check("CREATE TABLE fresh (id bigint);\nDROP TABLE fresh, customer_interactions;")
	if len(f) != 1 {
		t.Fatalf("findings = %+v, want one", f)
	}
}
