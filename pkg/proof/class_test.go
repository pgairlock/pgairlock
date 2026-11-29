package proof

import "testing"

func TestChangeClassAndOneWayAreInformational(t *testing.T) {
	for _, class := range []ChangeClass{ClassExpand, ClassContract, ClassOneWay} {
		p := greenProof()
		p.Change.Class = class
		p.Change.Statements[0].OneWay = true
		if got := ComputeVerdict(p); got != VerdictGreen {
			t.Fatalf("class %s changed verdict to %s", class, got)
		}
	}
}
