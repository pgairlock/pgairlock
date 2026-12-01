package rehearse

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pgairlock/pgairlock/pkg/engine/parse"
	"github.com/pgairlock/pgairlock/pkg/engine/plan"
)

var updateV1 = flag.Bool("update-v1", false, "rewrite the frozen v1 manifest fixtures (maintainer only, M-AC9)")

// M-AC9: the manifest of a single pgairlock file, and its sha, are unchanged
// by the engine's scripts. The fixtures were generated before scripts existed
// (golden schema and server version are fixed: no database is needed).
func TestV1Compat_FrozenManifests(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("..", "plan", "testdata", "v1compat", "*.sql"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no v1 fixtures: %v", err)
	}
	for _, path := range files {
		name := filepath.Base(path)
		t.Run(name, func(t *testing.T) {
			b, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			o := Options{ChangeID: "CR-7", FixtureSeed: 42}
			o.defaults()
			pl := plan.BuildWith(parse.ParseFile("db/"+name, string(b)), plan.Options{PublicSearchPath: true})
			r := &run{o: o, plan: pl}
			m := buildManifest(o, pl, nil, "golden-sha", 170002, planAttacks(pl, r.env(nil, false)))
			sha, err := m.ManifestSHA()
			if err != nil {
				t.Fatal(err)
			}
			got, err := json.MarshalIndent(map[string]any{"manifest": m, "manifest_sha": sha}, "", "  ")
			if err != nil {
				t.Fatal(err)
			}
			got = append(got, '\n')
			golden := filepath.Join("testdata", "v1compat", strings.TrimSuffix(name, ".sql")+".manifest.json")
			if *updateV1 {
				if err := os.MkdirAll(filepath.Dir(golden), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(golden, got, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(golden)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, want) {
				t.Fatalf("manifest of %s differs from the frozen v1 fixture %s\ngot:\n%s", name, golden, got)
			}
		})
	}
}
