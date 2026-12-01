package script

import (
	"testing"

	"github.com/pgairlock/pgairlock/pkg/engine/parse"
)

// Review of #283: an empty or comment-only migration ran as a successful no-op
// before scripts; FromFile must not build an empty batch that Validate rejects.
func TestFromFileEmptyMigrationIsValid(t *testing.T) {
	for name, text := range map[string]string{
		"empty transactional":          "",
		"comments-only transactional":  "-- nothing to do\n/* still nothing */\n",
		"comments-only no-transaction": "-- pgairlock:no-transaction\n-- nothing\n",
	} {
		sc := FromFile(parse.ParseFile("V1__noop.sql", text))
		if err := sc.Validate(); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if n := len(sc.Statements()); n != 0 {
			t.Errorf("%s: %d statements, want 0", name, n)
		}
	}
}
