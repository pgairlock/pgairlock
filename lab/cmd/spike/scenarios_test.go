package main

import (
	"strings"
	"testing"
)

func TestCheckNonTransactional(t *testing.T) {
	for _, bad := range []string{
		"BEGIN; CREATE INDEX CONCURRENTLY ON t(a); COMMIT",
		"create index concurrently on t(a); select 1",
		"START TRANSACTION; CREATE INDEX CONCURRENTLY i ON t(a)",
	} {
		if err := checkNonTransactional(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	for _, ok := range []string{
		"CREATE INDEX CONCURRENTLY ON customer_interactions(kind)",
		"BEGIN; SELECT 1; COMMIT", // not CONCURRENTLY: no constraint
		"CREATE INDEX ON t(a)",
	} {
		if err := checkNonTransactional(ok); err != nil {
			t.Errorf("rejected %q: %v", ok, err)
		}
	}
}

// Every CONCURRENTLY statement in the scenario catalog is a single statement
// with no transaction control, so it can never run inside a transaction block.
func TestScenarioCatalogRunsConcurrentlyOutsideTransactions(t *testing.T) {
	found := false
	for _, sc := range scenarioSQL {
		for _, s := range sc {
			if strings.Contains(strings.ToUpper(s), "CONCURRENTLY") {
				found = true
				if err := checkNonTransactional(s); err != nil {
					t.Errorf("%v", err)
				}
			}
		}
	}
	if !found {
		t.Fatal("no CONCURRENTLY scenario in the catalog")
	}
}
