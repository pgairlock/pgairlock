package proof

import (
	"fmt"
	"strings"
)

// ValidateObservations rejects a proof whose observation ids are not unique.
// Evaluate treats such a proof as amber; this names the offending ids.
func ValidateObservations(p Proof) error {
	if _, dups := indexObservations(p.Observations); len(dups) > 0 {
		return fmt.Errorf("observations: duplicate id(s) %s", strings.Join(dups, ", "))
	}
	return nil
}
