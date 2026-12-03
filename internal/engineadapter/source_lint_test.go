package engineadapter

import (
	"strings"
	"testing"

	"github.com/pgairlock/pgairlock/internal/migsource"
	"github.com/pgairlock/pgairlock/internal/store"
)

// #299: the server honors ignore directives in a migration source as it does
// in a single file, and a finding about a directive names where it is.
func TestLintSource_Ignore(t *testing.T) {
	const index = "CREATE INDEX customers_x_idx ON public.customers (id);\n"
	fs, err := lintSource(store.Source{Spec: migsource.Spec{Tool: "flyway", ToolVersion: "13.13.0"}, Files: map[string][]byte{
		"V1__a.sql": []byte("-- pgairlock:ignore PGA001 reason=\"small table\"\n" + index),
		"V2__b.sql": []byte("-- pgairlock:ignore PGA001\n" + index),
	}})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range fs {
		if f.Rule == "PGA001" || f.Rule == "PGA000" {
			got = append(got, f.Rule+" "+f.Message[:min(len(f.Message), len("V2__b.sql:1:"))])
		}
	}
	if s := strings.Join(got, ", "); s != "PGA000 V2__b.sql:1:, PGA001 V2__b.sql:2:" {
		t.Fatalf("findings: %s", s)
	}
}
