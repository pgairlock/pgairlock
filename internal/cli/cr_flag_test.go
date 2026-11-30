package cli

import (
	"strings"
	"testing"
)

// --cr must match the proof schema's change id pattern (CR-<n>), or the proof that
// rehearse writes is later refused by prove. The check runs before the lab is
// touched: the DSN below is not a lab target, so a missing check surfaces as a
// policy refusal (exit 4) instead of a usage error.
func TestCRFlagValidatedUpFront(t *testing.T) {
	const notLab = "postgres://postgres@127.0.0.1:1/postgres"
	for _, id := range []string{"CR-0", "cr-1", "CR-", "CR-01", "CHG-7", "CR-1x", ""} {
		for _, args := range [][]string{
			{"rehearse", "--json", "--lab-dsn", notLab, "--cr", id, "--file", greenFixture},
			{"prove", "--json", "--lab-dsn", notLab, "--cr", id, "--out", t.TempDir(), "--", greenFixture},
		} {
			t.Run(args[0]+" "+id, func(t *testing.T) {
				out, stderr, code := runCLI(t, nil, args...)
				if code != 2 {
					t.Fatalf("exit %d, want 2 (stderr %q)\n%s", code, stderr, out)
				}
				assertRefusal(t, out, "usage")
				if !strings.Contains(out, "--cr") {
					t.Errorf("refusal must name the --cr flag: %s", out)
				}
			})
		}
	}
}

func TestCRFlagAcceptsSchemaIDs(t *testing.T) {
	for _, id := range []string{"CR-1", "CR-42", "CR-1000"} {
		if err := validateChangeID(id); err != nil {
			t.Errorf("%s: %v", id, err)
		}
	}
}
