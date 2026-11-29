package rehearse

import (
	"testing"

	"github.com/pgairlock/pgairlock/pkg/proof"
)

// Review #65: a failed count or checksum query is unobserved (amber), not
// broken; only an observed difference is broken.
func TestStatus_FailedMeasurementIsUnobserved(t *testing.T) {
	ev := []string{"O-1", "O-2"}
	cases := []struct {
		measured, equal bool
		want            proof.InvariantStatus
	}{
		{true, true, proof.StatusHeld},
		{true, false, proof.StatusBroken},
		{false, false, proof.StatusUnobserved},
	}
	for _, c := range cases {
		if got := status("data_preserved.public.t", ev, c.measured, c.equal).Status; got != c.want {
			t.Errorf("measured=%v equal=%v: %s, want %s", c.measured, c.equal, got, c.want)
		}
	}
}
