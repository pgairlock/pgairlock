package proof

import (
	"reflect"
	"strings"
	"testing"
)

func baseManifest() Manifest {
	return Manifest{
		Schema: SchemaManifestV1,
		Files: []ManifestFile{
			{Name: "V2__idx.sql", Role: RoleForward, Transactional: false, SHA: FileSHA([]byte("CREATE INDEX CONCURRENTLY i ON t (a);"))},
			{Name: "U2__idx.sql", Role: RoleUndo, Transactional: true, SHA: FileSHA([]byte("DROP INDEX i;"))},
		},
		GoldenSchemaSHA:  sha('a'),
		FixtureSeed:      42,
		WorkloadSHA:      sha('b'),
		QPS:              200,
		Concurrency:      8,
		Rules:            []ComponentRef{{ID: "PGA001", Version: "1"}, {ID: "PGA007", Version: "1"}},
		Attacks:          []ComponentRef{{ID: "ATK-003", Version: "1"}, {ID: "ATK-005b", Version: "2"}},
		AttackParams:     map[string]AttackParams{"ATK-003": {"cancel_after_ms": 50.0}},
		Budgets:          map[string]int64{"write_stall_budget.public.t": 200},
		ServerVersionNum: 170002,
		EngineVersion:    "0.1.0",
	}
}

func TestManifestSHAIsStableAndFormatted(t *testing.T) {
	a, err := baseManifest().ManifestSHA()
	if err != nil {
		t.Fatal(err)
	}
	b, err := baseManifest().ManifestSHA()
	if err != nil {
		t.Fatal(err)
	}
	if a != b {
		t.Fatalf("same input, different sha: %s vs %s", a, b)
	}
	if !strings.HasPrefix(a, "sha256:") || len(a) != len("sha256:")+64 {
		t.Fatalf("bad sha format %q", a)
	}
}

func TestManifestSHAChangesWithEveryInput(t *testing.T) {
	base, err := baseManifest().ManifestSHA()
	if err != nil {
		t.Fatal(err)
	}
	mutations := map[string]func(m *Manifest){
		"file role":          func(m *Manifest) { m.Files[0].Role = RoleUndo },
		"file order swapped": func(m *Manifest) { m.Files[0], m.Files[1] = m.Files[1], m.Files[0] },
		"migration bytes":    func(m *Manifest) { m.Files[0].SHA = FileSHA([]byte("CREATE INDEX i ON t (a);")) },
		"transactional flag": func(m *Manifest) { m.Files[0].Transactional = true },
		"file name":          func(m *Manifest) { m.Files[0].Name = "V3__idx.sql" },
		"undo file dropped":  func(m *Manifest) { m.Files = m.Files[:1] },
		"golden schema":      func(m *Manifest) { m.GoldenSchemaSHA = sha('c') },
		"fixture seed":       func(m *Manifest) { m.FixtureSeed = 43 },
		"workload":           func(m *Manifest) { m.WorkloadSHA = sha('d') },
		"qps":                func(m *Manifest) { m.QPS = 201 },
		"concurrency":        func(m *Manifest) { m.Concurrency = 9 },
		"rule version":       func(m *Manifest) { m.Rules[0].Version = "2" },
		"rule added":         func(m *Manifest) { m.Rules = append(m.Rules, ComponentRef{ID: "PGA010", Version: "1"}) },
		"attack version":     func(m *Manifest) { m.Attacks[1].Version = "3" },
		"attack removed":     func(m *Manifest) { m.Attacks = m.Attacks[:1] },
		"attack param":       func(m *Manifest) { m.AttackParams["ATK-003"]["cancel_after_ms"] = 51.0 },
		"budget":             func(m *Manifest) { m.Budgets["write_stall_budget.public.t"] = 201 },
		"server version":     func(m *Manifest) { m.ServerVersionNum = 170003 },
		"engine version":     func(m *Manifest) { m.EngineVersion = "0.1.1" },
		"declared workload": func(m *Manifest) {
			m.Workload = &Workload{Seed: 1, OfferedQPS: 200, Concurrency: 8, Mix: []WorkloadQuery{{Name: "q", Weight: 100}}}
		},
		"declared transformation": func(m *Manifest) {
			m.ExpectedTransformations = []Transformation{{Kind: ColumnChanged, Table: "public.t", Column: "a"}}
		},
	}
	for name, mutate := range mutations {
		t.Run(name, func(t *testing.T) {
			m := baseManifest()
			mutate(&m)
			got, err := m.ManifestSHA()
			if err != nil {
				t.Fatal(err)
			}
			if got == base {
				t.Fatalf("changing %s did not change the manifest sha", name)
			}
		})
	}
}

func TestManifestSHAIgnoresRuleAndAttackOrder(t *testing.T) {
	base := mustManifestSHA(t, baseManifest())
	m := baseManifest()
	m.Rules[0], m.Rules[1] = m.Rules[1], m.Rules[0]
	m.Attacks[0], m.Attacks[1] = m.Attacks[1], m.Attacks[0]
	if got := mustManifestSHA(t, m); got != base {
		t.Fatal("rule/attack order changed the sha; they must be sorted")
	}
	// The caller's slices are not reordered as a side effect.
	if m.Rules[0].ID != "PGA007" {
		t.Fatal("ManifestSHA mutated the caller's rules slice")
	}
}

func TestManifestSHAEmptySchemaDefaultsToV1(t *testing.T) {
	base := mustManifestSHA(t, baseManifest())
	m := baseManifest()
	m.Schema = ""
	if got := mustManifestSHA(t, m); got != base {
		t.Fatal("empty schema must hash as pgairlock.manifest/v1")
	}
}

// Clone names and timestamps must never enter the manifest: the same inputs on
// another clone or another day must give the same sha. Enforced structurally.
func TestManifestHasNoCloneOrTimeFields(t *testing.T) {
	forbidden := []string{"clone", "_at", "time", "date"}
	var walk func(rt reflect.Type, path string)
	walk = func(rt reflect.Type, path string) {
		switch rt.Kind() {
		case reflect.Pointer, reflect.Slice, reflect.Array, reflect.Map:
			walk(rt.Elem(), path)
			return
		case reflect.Struct:
		default:
			return
		}
		if rt.PkgPath() == "time" {
			t.Errorf("%s: time type %s in manifest", path, rt)
			return
		}
		for i := 0; i < rt.NumField(); i++ {
			f := rt.Field(i)
			tag := strings.ToLower(f.Tag.Get("json") + " " + f.Name)
			for _, bad := range forbidden {
				if strings.Contains(tag, bad) {
					t.Errorf("%s.%s: forbidden manifest field (%q)", path, f.Name, bad)
				}
			}
			walk(f.Type, path+"."+f.Name)
		}
	}
	walk(reflect.TypeOf(Manifest{}), "Manifest")
}

func TestFileSHA(t *testing.T) {
	// sha256("") is well known.
	if got := FileSHA(nil); got != "sha256:e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855" {
		t.Fatalf("FileSHA(nil) = %s", got)
	}
}

func mustManifestSHA(t *testing.T, m Manifest) string {
	t.Helper()
	s, err := m.ManifestSHA()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// No declaration keeps the manifest (and its sha) as it was before declarations
// existed; declaration order does not change the sha.
func TestManifestTransformationsCanonical(t *testing.T) {
	m := baseManifest()
	if b, _ := m.MarshalJSON(); strings.Contains(string(b), "expected_transformations") {
		t.Fatalf("an empty declaration list must be omitted: %s", b)
	}
	d := int64(-10)
	a, b := baseManifest(), baseManifest()
	a.ExpectedTransformations = []Transformation{{Kind: ColumnChanged, Table: "public.t", Column: "a"}, {Kind: RowCountDelta, Table: "public.t", Delta: &d}}
	b.ExpectedTransformations = []Transformation{a.ExpectedTransformations[1], a.ExpectedTransformations[0]}
	if mustManifestSHA(t, a) != mustManifestSHA(t, b) {
		t.Fatal("declaration order changed the sha; declarations must be sorted")
	}
}

func TestValidateTransformations(t *testing.T) {
	d := int64(-1)
	ok := []Transformation{{Kind: RowCountDelta, Table: "public.t", Delta: &d}, {Kind: ColumnChanged, Table: "public.t", Column: "a"}, {Kind: ColumnDropped, Table: "public.t", Column: "b"}}
	if err := ValidateTransformations(ok); err != nil {
		t.Fatal(err)
	}
	bad := map[string][]Transformation{
		"unknown kind":     {{Kind: "rows_renamed", Table: "public.t"}},
		"no table":         {{Kind: ColumnChanged, Column: "a"}},
		"delta no value":   {{Kind: RowCountDelta, Table: "public.t"}},
		"column no column": {{Kind: ColumnChanged, Table: "public.t"}},
		"delta twice":      {ok[0], ok[0]},
		"column twice":     {ok[1], ok[1]},
	}
	for name, ts := range bad {
		if ValidateTransformations(ts) == nil {
			t.Errorf("%s: want an error", name)
		}
	}
}
