package rehearse

import (
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pgairlock/pgairlock/pkg/engine/attack"
	"github.com/pgairlock/pgairlock/pkg/engine/lint"
	"github.com/pgairlock/pgairlock/pkg/engine/parse"
	"github.com/pgairlock/pgairlock/pkg/engine/plan"
	"github.com/pgairlock/pgairlock/pkg/engine/workload"
	"github.com/pgairlock/pgairlock/pkg/proof"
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

// Declared transformations are manifest inputs, and a bound manifest must declare the same ones.
func TestManifest_DeclaredTransformations(t *testing.T) {
	pl := plan.Build(parse.ParseFile("V.sql", "SELECT 1;"))
	decl := []proof.Transformation{{Kind: proof.ColumnChanged, Table: "public.t", Column: "a"}}
	m := buildManifest(Options{Transformations: decl}, pl, nil, "g", 170002, planned{})
	if len(m.ExpectedTransformations) != 1 || m.ExpectedTransformations[0] != decl[0] {
		t.Fatalf("manifest declarations %+v, want %+v", m.ExpectedTransformations, decl)
	}
	if err := checkBinding(m, nil, pl, nil, "g", decl, nil); err != nil {
		t.Fatal(err)
	}
	if err := checkBinding(m, nil, pl, nil, "g", nil, nil); err == nil {
		t.Fatal("a bound manifest with other declarations must be refused")
	}
}

func testWorkload() *workload.Config {
	return &workload.Config{Seed: 42, OfferedQPS: 100, Concurrency: 4, HotTables: []string{"customers"},
		Mix: []workload.Query{{Name: "read", SQL: "SELECT 1 WHERE $1 > 0", Weight: 80, Params: []workload.Parameter{{Generator: "uniform_int", Min: 1, Max: 9}}},
			{Name: "write", SQL: "SELECT 2", Weight: 20}}}
}

// A declared workload is a manifest input: its sha and parameters are
// recorded, any change to it changes manifest_sha, and a bound manifest under
// another workload (or none) is refused.
func TestManifest_DeclaredWorkload(t *testing.T) {
	pl := plan.Build(parse.ParseFile("V.sql", "SELECT 1;"))
	none := buildManifest(Options{}, pl, nil, "g", 170002, planned{})
	if none.WorkloadSHA != probesOnlyWorkload || none.Workload != nil {
		t.Fatalf("no declared workload: sha %s, workload %+v", none.WorkloadSHA, none.Workload)
	}
	wl := testWorkload()
	m := buildManifest(Options{Workload: wl}, pl, nil, "g", 170002, planned{})
	if m.WorkloadSHA != "sha256:"+wl.Sha() {
		t.Fatalf("workload_sha %s, want sha256:%s", m.WorkloadSHA, wl.Sha())
	}
	want := &proof.Workload{Seed: 42, OfferedQPS: 100, Concurrency: 4, Mix: []proof.WorkloadQuery{{Name: "read", Weight: 80}, {Name: "write", Weight: 20}}}
	if !reflect.DeepEqual(m.Workload, want) || m.QPS != 100 || m.Concurrency != 4 {
		t.Fatalf("declared workload %+v qps %d concurrency %d, want %+v", m.Workload, m.QPS, m.Concurrency, want)
	}
	base := mustSHA(t, m)
	if base == mustSHA(t, none) {
		t.Fatal("declaring a workload must change the manifest sha")
	}
	for name, mutate := range map[string]func(*workload.Config){
		"seed":   func(c *workload.Config) { c.Seed = 43 },
		"sql":    func(c *workload.Config) { c.Mix[1].SQL = "SELECT 3" },
		"weight": func(c *workload.Config) { c.Mix[0].Weight, c.Mix[1].Weight = 70, 30 },
		"param":  func(c *workload.Config) { c.Mix[0].Params[0].Max = 10 },
		"hot":    func(c *workload.Config) { c.HotTables = []string{"orders"} },
	} {
		other := testWorkload()
		mutate(other)
		if mustSHA(t, buildManifest(Options{Workload: other}, pl, nil, "g", 170002, planned{})) == base {
			t.Errorf("changing the workload %s did not change the manifest sha", name)
		}
		if err := checkBinding(m, nil, pl, nil, "g", nil, other); err == nil {
			t.Errorf("a bound manifest under another workload (%s) must be refused", name)
		}
	}
	if err := checkBinding(m, nil, pl, nil, "g", nil, wl); err != nil {
		t.Fatal(err)
	}
	if err := checkBinding(m, nil, pl, nil, "g", nil, nil); err == nil {
		t.Fatal("a bound manifest with a declared workload must be refused when none is configured")
	}
	if err := checkBinding(none, nil, pl, nil, "g", nil, wl); err == nil {
		t.Fatal("a bound probes-only manifest must be refused when a workload is configured")
	}
}

// The not_checked entry says whether the declared workload was replayed and
// what a synthetic replay leaves unchecked.
func TestDeclaredWorkloadNotChecked(t *testing.T) {
	for _, replayed := range []bool{false, true} {
		if nc := workloadNotChecked(nil, 10*time.Millisecond, replayed); nc != nil {
			t.Fatalf("no declared workload: %+v", nc)
		}
	}
	wl := testWorkload()
	nc := workloadNotChecked(wl, 10*time.Millisecond, false)
	if nc == nil || !strings.Contains(nc.What, "sha256:"+wl.Sha()) || !strings.Contains(nc.Why, "not replayed") || !strings.Contains(nc.Why, "10ms") {
		t.Fatalf("declared workload not_checked: %+v", nc)
	}
	nc = workloadNotChecked(wl, 10*time.Millisecond, true)
	if nc == nil || !strings.Contains(nc.What, "sha256:"+wl.Sha()) || !strings.Contains(nc.What, "replayed synthetically") || strings.Contains(nc.Why, "not replayed") ||
		!strings.Contains(nc.Why, "production data shapes") || !strings.Contains(nc.Why, "real concurrency") || !strings.Contains(nc.Why, "do not change the verdict") {
		t.Fatalf("replayed workload not_checked: %+v", nc)
	}
}

func mustSHA(t *testing.T, m proof.Manifest) string {
	t.Helper()
	s, err := m.ManifestSHA()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// Manifest.attacks lists the attacks selected for this change (with their
// params); attack_registry fingerprints the whole catalog, so a version bump of
// any registered attack, selected or not, changes the sha (P-AC26).
func TestManifestAttacksAreSelectedAndRegistryIsFingerprinted(t *testing.T) {
	selected := []proof.ComponentRef{{ID: "ATK-005a", Version: "1"}}
	m := buildManifest(Options{}, plan.Plan{}, nil, "", 0, planned{refs: selected})
	if !reflect.DeepEqual(m.Attacks, selected) {
		t.Fatalf("manifest attacks %+v, want the selected %+v", m.Attacks, selected)
	}
	if len(m.AttackRegistry) != len(attack.All()) || len(m.AttackRegistry) < 2 {
		t.Fatalf("attack registry has %d entries, registry has %d", len(m.AttackRegistry), len(attack.All()))
	}
	before := mustSHA(t, m)
	for i := range m.AttackRegistry {
		bumped := m
		bumped.AttackRegistry = slices.Clone(m.AttackRegistry)
		bumped.AttackRegistry[i].Version += ".1"
		if mustSHA(t, bumped) == before {
			t.Fatalf("bumping registered attack %s must change the manifest sha", m.AttackRegistry[i].ID)
		}
	}
}
