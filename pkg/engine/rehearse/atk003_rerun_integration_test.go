//go:build integration

package rehearse_test

import (
	"strings"
	"testing"

	"github.com/pgairlock/pgairlock/lab/golden"
	"github.com/pgairlock/pgairlock/pkg/proof"
)

func attackOf(p proof.Proof, id string) proof.Attack {
	for _, a := range p.Attacks {
		if a.ID == id {
			return a
		}
	}
	return proof.Attack{}
}

// rerunObservation returns the invalid_indexes_after_rerun observation for table, or nil.
func rerunObservation(p proof.Proof, table string) *proof.Observation {
	for i, o := range p.Observations {
		if o.Type == "invalid_indexes_after_rerun" && o.Subject == table {
			return &p.Observations[i]
		}
	}
	return nil
}

// Issue #140, decided by the maintainer: with CREATE INDEX CONCURRENTLY IF NOT
// EXISTS a re-run of the file after a cancelled build is a no-op (IF NOT EXISTS
// sees the invalid index as existing) and leaves the index invalid. An
// interrupted deploy that re-runs the file does exactly that, so ATK-003 breaks.
func TestRehearse_ATK003BreaksWhenIfNotExistsRerunLeavesInvalidIndex(t *testing.T) {
	const table = "public.customer_interactions"
	p := rehearseFile(t, golden.ScenarioOptions, "V2__idx.sql",
		"-- pgairlock:no-transaction\nCREATE INDEX CONCURRENTLY IF NOT EXISTS customer_interactions_kind_idx ON customer_interactions (kind);\n")
	a := attackOf(p, "ATK-003")
	if a.Status != proof.AttackBroke {
		t.Fatalf("ATK-003 = %s, want broke (a re-run of the file leaves the index invalid): %s", a.Status, a.Report)
	}
	rerun := rerunObservation(p, table)
	if rerun == nil || rerun.Value == nil || string(*rerun.Value) != "1" || rerun.Error != "" {
		t.Fatalf("want an invalid_indexes_after_rerun = 1 observation for %s, got %+v", table, rerun)
	}
	cited := false
	for _, id := range a.Evidence {
		cited = cited || id == rerun.ID
	}
	if !cited {
		t.Errorf("ATK-003 evidence %v must cite the re-run observation %s", a.Evidence, rerun.ID)
	}
	if !strings.Contains(a.Report, "IF NOT EXISTS") || !strings.Contains(a.Report, "re-run") || !strings.Contains(a.Report, "DROP INDEX CONCURRENTLY") {
		t.Errorf("report must say that a re-run leaves the index invalid and name the fix: %s", a.Report)
	}
}

// The recovery-safe form drops the index concurrently before creating it, so a
// re-run of the whole file replaces the invalid index and ATK-003 holds.
func TestRehearse_ATK003HoldsWhenTheFileDropsTheIndexFirst(t *testing.T) {
	const table = "public.customer_interactions"
	p := rehearseFile(t, golden.ScenarioOptions, "V2__idx.sql",
		"-- pgairlock:no-transaction\nDROP INDEX CONCURRENTLY IF EXISTS customer_interactions_kind_idx;\nCREATE INDEX CONCURRENTLY IF NOT EXISTS customer_interactions_kind_idx ON customer_interactions (kind);\n")
	a := attackOf(p, "ATK-003")
	if a.Status != proof.AttackHeld {
		t.Fatalf("ATK-003 = %s, want held (the file drops the invalid index before re-creating it): %s", a.Status, a.Report)
	}
	rerun := rerunObservation(p, table)
	if rerun == nil || rerun.Value == nil || string(*rerun.Value) != "0" {
		t.Fatalf("want an invalid_indexes_after_rerun = 0 observation for %s, got %+v", table, rerun)
	}
}

// Without IF NOT EXISTS a re-run fails on the existing name instead of hiding
// the invalid index, so no re-run observation is recorded.
func TestRehearse_ATK003NoRerunObservationWithoutIfNotExists(t *testing.T) {
	p := rehearseFile(t, golden.ScenarioOptions, "V2__idx.sql",
		"-- pgairlock:no-transaction\nCREATE INDEX CONCURRENTLY customer_interactions_kind_idx ON customer_interactions (kind);\n")
	if s := attackStatus(p, "ATK-003"); s != proof.AttackHeld {
		t.Fatalf("ATK-003 = %s, want held", s)
	}
	for _, o := range p.Observations {
		if o.Type == "invalid_indexes_after_rerun" {
			t.Fatalf("unexpected re-run observation %+v", o)
		}
	}
}
