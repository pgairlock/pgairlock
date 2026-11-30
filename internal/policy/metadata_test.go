package policy

import (
	"strings"
	"testing"
)

func TestIntentCharacterLimit(t *testing.T) {
	for _, n := range []int{0, 2000, 2001} {
		if err := ValidateIntent(strings.Repeat("界", n)); (err != nil) != (n > 2000) {
			t.Fatalf("%d characters: %v", n, err)
		}
	}
}
