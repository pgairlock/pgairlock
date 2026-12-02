package schema

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// schemaFor maps an example file name to its schema by longest name prefix,
// e.g. "change-request-draft.json" -> "change-request.v1.json"; a v2 schema's
// prefix ends in -v2 ("proof-v2-red.json" -> "proof.v2.json").
func schemaFor(t *testing.T, file string) string {
	t.Helper()
	best, schema := "", ""
	for _, n := range Names {
		base := strings.TrimSuffix(n, ".v1.json")
		if v2, ok := strings.CutSuffix(n, ".v2.json"); ok {
			base = v2 + "-v2"
		}
		if strings.HasPrefix(filepath.Base(file), base) && len(base) > len(best) {
			best, schema = base, n
		}
	}
	if best == "" {
		t.Fatalf("%s: no schema matches the file name prefix", file)
	}
	return schema
}

func examples(t *testing.T, dir string) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(files)
	return files
}

func TestAllSchemasCompile(t *testing.T) {
	if len(Names) != 11 {
		t.Fatalf("expected 11 schemas, got %v", Names)
	}
	for _, n := range Names {
		if _, err := Compile(n); err != nil {
			t.Errorf("%s: %v", n, err)
		}
	}
}

func TestValidExamples(t *testing.T) {
	files := examples(t, "examples")
	covered := map[string]bool{}
	for _, f := range files {
		name := schemaFor(t, f)
		covered[name] = true
		t.Run(filepath.Base(f), func(t *testing.T) {
			b, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			if err := Validate(name, b); err != nil {
				t.Fatalf("valid example rejected by %s: %v", name, err)
			}
		})
	}
	for _, n := range Names {
		if !covered[n] {
			t.Errorf("schema %s has no valid example", n)
		}
	}
	for _, v := range []string{"red", "amber", "green"} {
		if _, err := os.Stat(filepath.Join("examples", "proof-"+v+".json")); err != nil {
			t.Errorf("missing %s proof example: %v", v, err)
		}
	}
}

func TestInvalidExamples(t *testing.T) {
	files := examples(t, filepath.Join("examples", "invalid"))
	if len(files) == 0 {
		t.Fatal("no invalid examples")
	}
	for _, f := range files {
		name := schemaFor(t, f)
		t.Run(filepath.Base(f), func(t *testing.T) {
			b, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			if err := Validate(name, b); err == nil {
				t.Fatalf("invalid example accepted by %s", name)
			}
		})
	}
}

func TestValidateRejectsMalformedJSON(t *testing.T) {
	if err := Validate("proof.v1.json", []byte("{")); err == nil {
		t.Fatal("malformed JSON accepted")
	}
	if err := Validate("nope.v1.json", []byte("{}")); err == nil {
		t.Fatal("unknown schema accepted")
	}
}

// Stall budgets compare only to probe_stall_ms of the matching probe and
// subject; the public descriptions must say so.
func TestStallBudgetDescriptions(t *testing.T) {
	for _, n := range []string{"observation.v1.json", "proof.v1.json"} {
		b, err := os.ReadFile(n)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(b), "only to probe_stall_ms of the matching probe and subject") {
			t.Errorf("%s does not state that stall budgets compare only to probe_stall_ms of the matching probe and subject", n)
		}
	}
}

// change.files[].name must be documented as unique (JSON Schema cannot
// enforce uniqueness of one property across array items).
func TestFileNameUniquenessDescribed(t *testing.T) {
	b, err := os.ReadFile("proof.v1.json")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "File names must be unique") {
		t.Error("proof.v1.json does not say that change.files[].name must be unique")
	}
}
