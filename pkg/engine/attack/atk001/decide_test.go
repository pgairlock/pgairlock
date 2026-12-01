package atk001

import (
	"testing"

	"github.com/pgairlock/pgairlock/pkg/proof"
)

func TestDecide(t *testing.T) {
	for _, c := range []struct {
		name   string
		f      facts
		want   proof.AttackStatus
		report string
	}{
		{"inconclusive: no selected query", facts{}, proof.AttackInconclusive,
			"Tried the previous-version queries, expected at least one to reference a touched table, got none (catalog empty or unrelated)."},
		{"inconclusive: stopped before measuring", facts{selected: 2, stopped: "no clone: boom"}, proof.AttackInconclusive, "no clone: boom"},
		{"inconclusive: migration failed", facts{selected: 2, migrationFailed: true, sqlState: "42P01"}, proof.AttackInconclusive,
			"Tried the previous-version queries, but the migration failed on the attack clone (42P01)."},
		{"broke: queries failed", facts{selected: 3, broken: []string{`q001: 42703 column "name" does not exist`, "q004: 23502 x"}}, proof.AttackBroke,
			`Tried 3 previous-version queries, expected 0 errors, got q001: 42703 column "name" does not exist; q004: 23502 x.`},
		{"held: no errors", facts{selected: 3}, proof.AttackHeld, "Tried 3 previous-version queries, expected 0 errors, got 0."},
	} {
		got, report := decide(c.f)
		if got != c.want || report != c.report {
			t.Errorf("%s: got %q %q, want %q %q", c.name, got, report, c.want, c.report)
		}
	}
}
