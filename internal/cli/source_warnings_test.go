package cli

import (
	"strings"
	"testing"

	"github.com/pgairlock/pgairlock/internal/envelope"
	"github.com/pgairlock/pgairlock/pkg/engine/source"
)

// A source warning is never lost (M-AC7): lint and plan write no proof, and
// neither does a rehearsal whose only unapplied migration is the skipped one.
func TestSourceWarnings_WithoutAProof(t *testing.T) {
	registerFake(t, fakeAdapter{res: source.Result{Source: source.Source{Tool: "faketool", Warnings: []string{"the tool will skip 2"}}}})
	for _, cmd := range []string{"lint", "plan", "rehearse"} {
		out, stderr, code := runCLI(t, nil, cmd, "--from", "faketool", "--dir", t.TempDir())
		if !strings.Contains(stderr, "warning: the tool will skip 2") {
			t.Errorf("%s: exit %d, no warning\n%s%s", cmd, code, out, stderr)
		}
	}
	out, _, _ := runCLI(t, nil, "rehearse", "--json", "--from", "faketool", "--dir", t.TempDir())
	if env := parseEnvelope(t, out); env.Error.Code != envelope.CodeInvalidInput || !strings.Contains(env.Error.Message, "the tool will skip 2") {
		t.Errorf("rehearse --json: %s", out)
	}
}
