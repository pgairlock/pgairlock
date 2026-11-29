package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/pgairlock/pgairlock/schema"
)

func TestPlanOutputSchema(t *testing.T) {
	files := []string{redFixture, greenFixture, "../../docs/demo/V7__customer_idx.sql", "../../docs/demo/V8__customer_idx.sql"}
	// Exercise shapes absent from the fixtures: compound operations, unknown
	// syntax, a transaction finding, destructive operations, and an empty plan.
	for name, sql := range map[string]string{
		"compound": "ALTER TABLE public.t ADD COLUMN a text, ADD COLUMN b int;",
		"unknown":  "SELECT 1;",
		"finding":  "CREATE INDEX CONCURRENTLY idx ON public.t (id);",
		"one-way":  "ALTER TABLE public.t DROP COLUMN a;",
		"empty":    "-- nothing to plan\n",
	} {
		path := filepath.Join(t.TempDir(), name+".sql")
		if err := os.WriteFile(path, []byte(sql), 0o600); err != nil {
			t.Fatal(err)
		}
		files = append(files, path)
	}
	for _, file := range files {
		t.Run(filepath.Base(file), func(t *testing.T) {
			out, stderr, code := runCLI(t, nil, "plan", "--json", file)
			if code != 0 {
				t.Fatalf("exit %d: %s\n%s", code, stderr, out)
			}
			env := parseEnvelope(t, out)
			if !env.OK {
				t.Fatalf("plan failed: %s", out)
			}
			var raw struct {
				Data json.RawMessage `json:"data"`
			}
			if err := json.Unmarshal([]byte(out), &raw); err != nil {
				t.Fatal(err)
			}
			if err := schema.Validate("plan.v1.json", raw.Data); err != nil {
				t.Fatalf("plan data violates schema: %v\n%s", err, raw.Data)
			}
		})
	}
}
