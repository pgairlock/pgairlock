package atk005b

import (
	"testing"

	"github.com/pgairlock/pgairlock/pkg/engine/probe"
	"github.com/pgairlock/pgairlock/pkg/proof"
)

// Round-4 #65/#81: the write series must cover the whole build window; a
// truncated prefix or suffix is inconclusive, never held. The tolerated hole
// is probe.CoverageTolerance (min(2 x interval, budget/10)).
func TestDecide_TruncatedWindowIsInconclusive(t *testing.T) {
	window := Window{Start: ms(100), End: ms(300), Observed: true}
	for name, s := range map[string][]probe.Sample{
		"truncated prefix": series(160, 500, 2),
		"truncated suffix": series(0, 240, 2),
	} {
		if st, why := Decide(s, window, 200, probe.DefaultInterval); st.Status != proof.AttackInconclusive {
			t.Errorf("%s: %s (%s), want inconclusive", name, st.Status, why)
		}
	}
	// A 15 ms hole (samples at 190 and 205 ms, no duration) is within the 20 ms
	// tolerance of a 200 ms budget, and a gap for a 100 ms budget (10 ms).
	holed := append(series(0, 200, 0), series(205, 500, 0)...)
	if st, why := Decide(holed, window, 200, probe.DefaultInterval); st.Status != proof.AttackHeld {
		t.Errorf("15 ms hole with a 200 ms budget: %s (%s), want held", st.Status, why)
	}
	if st, _ := Decide(holed, window, 100, probe.DefaultInterval); st.Status != proof.AttackInconclusive {
		t.Errorf("15 ms hole with a 100 ms budget: %s, want inconclusive", st.Status)
	}
}
