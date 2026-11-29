//go:build integration

package rehearse_test

import (
	"strconv"
	"testing"
)

func TestRehearse_CloneCreatedObservation(t *testing.T) {
	p := rehearsalEvidence(t, "SELECT 1;")
	for _, trial := range p.Trials {
		count := 0
		for _, o := range p.Observations {
			if o.Type != "clone_created_ms" || o.Subject != trial.Clone {
				continue
			}
			count++
			if o.Value == nil || o.Error != "" {
				t.Fatalf("invalid clone timing: %+v", o)
			}
			ms, err := strconv.ParseFloat(o.Value.String(), 64)
			if err != nil || !(ms > 0) {
				t.Errorf("clone %s duration = %v, want > 0 (error: %v)", trial.Clone, ms, err)
			}
		}
		if count != 1 {
			t.Errorf("clone %s has %d clone_created_ms observations, want 1", trial.Clone, count)
		}
	}
}
