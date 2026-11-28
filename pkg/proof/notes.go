package proof

import (
	"errors"
	"fmt"
)

// ValidateAINotes enforces that model-written notes only cite existing
// observations (contract R08). It returns one joined error naming every
// offending note, or nil.
func ValidateAINotes(p Proof) error {
	known := make(map[string]bool, len(p.Observations))
	for _, o := range p.Observations {
		known[o.ID] = true
	}
	var errs []error
	for i, n := range p.AINotes {
		if len(n.Cites) == 0 {
			errs = append(errs, fmt.Errorf("ai_notes[%d] (%q) has no citation", i, excerpt(n.Text)))
			continue
		}
		for _, c := range n.Cites {
			if !known[c] {
				errs = append(errs, fmt.Errorf("ai_notes[%d] (%q) cites unknown observation %s", i, excerpt(n.Text), c))
			}
		}
	}
	return errors.Join(errs...)
}

func excerpt(s string) string {
	const max = 60
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}
