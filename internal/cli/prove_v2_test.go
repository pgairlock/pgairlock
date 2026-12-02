package cli

import (
	"path/filepath"
	"strings"
	"testing"
)

// Readers accept proof v2 (an execution script read from a migration tool):
// it validates against proof.v2.json and its verdict is re-checked by code.
func TestProveReadsProofV2(t *testing.T) {
	out, stderr, code := runCLI(t, nil, "prove", "--json", "--proof", filepath.Join(examples, "proof-v2-red.json"), "--format", "md")
	if code != 1 || !strings.Contains(out, "flyway.postgresql.transactional.lock=false") {
		t.Fatalf("exit %d (%s)\n%s", code, stderr, out)
	}
}
