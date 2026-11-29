package rehearse

import (
	"slices"
	"testing"

	"github.com/pgairlock/pgairlock/pkg/engine/lint"
	"github.com/pgairlock/pgairlock/pkg/engine/parse"
	"github.com/pgairlock/pgairlock/pkg/engine/plan"
)

func TestManifest_LintRuleVersions(t *testing.T) {
	pl := plan.Build(parse.ParseFile("V.sql", "SELECT 1;"))
	m := buildManifest(Options{}, pl, nil, pl.File.SHA, 170002, planned{})
	if len(m.Rules) == 0 {
		t.Fatal("manifest must include registered lint rules")
	}
	rules := lint.Rules()
	if len(m.Rules) != len(rules) {
		t.Fatalf("manifest has %d rules, registry has %d", len(m.Rules), len(rules))
	}
	for i, ref := range m.Rules {
		if ref.ID != rules[i].ID() || ref.Version == "" || ref.Version != rules[i].Version() {
			t.Errorf("rule %d: got %+v, want %s version %q (non-empty)", i, ref, rules[i].ID(), rules[i].Version())
		}
		if i > 0 && m.Rules[i-1].ID >= ref.ID {
			t.Errorf("manifest rules are not strictly sorted: %+v", m.Rules)
		}
	}
	before, err := m.ManifestSHA()
	if err != nil {
		t.Fatal(err)
	}
	bumped := m
	bumped.Rules = slices.Clone(m.Rules)
	bumped.Rules[0].Version += ".1"
	after, err := bumped.ManifestSHA()
	if err != nil {
		t.Fatal(err)
	}
	if before == after {
		t.Fatal("bumping only a lint rule version must change the manifest SHA and stale older proofs")
	}
}
