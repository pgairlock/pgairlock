package proof

import "testing"

// R08 at the proof: a held adversary run whose invariant is empty or not one
// code can verify is never green, whatever evidence it cites.
func TestComputeVerdict_RunWithoutRegisteredInvariantNeverGreen(t *testing.T) {
	for _, inv := range []string{"", "made_up.public.orders", "index_valid.public.orders"} {
		p := greenProof()
		if ComputeVerdict(p) != VerdictGreen || len(p.Attacks) == 0 {
			t.Fatal("baseline must be green with attacks")
		}
		p.Attacks = append(p.Attacks, Attack{ID: "ADV-1", Origin: OriginAdversary, Params: AttackParams{}, Status: AttackHeld,
			Invariant: inv, Evidence: p.Attacks[0].Evidence, Report: "Tried a run, expected it to hold, got held."})
		if got := ComputeVerdict(p); got == VerdictGreen {
			t.Errorf("invariant %q: verdict green", inv)
		}
	}
}
