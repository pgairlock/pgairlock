package api

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

const openAPIFile = "../../api/openapi.json"

// The committed OpenAPI document must equal the generated one. Regenerate with
// PGAIRLOCK_UPDATE_OPENAPI=1 go test ./internal/api -run TestOpenAPI_NoDrift.
func TestOpenAPI_NoDrift(t *testing.T) {
	got, err := json.MarshalIndent(New(nil, Options{}).OpenAPI(), "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	got = append(got, '\n')
	if os.Getenv("PGAIRLOCK_UPDATE_OPENAPI") == "1" {
		if err := os.WriteFile(openAPIFile, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(openAPIFile)
	if err != nil {
		t.Fatalf("read %s: %v", openAPIFile, err)
	}
	if string(got) != string(want) {
		t.Fatal("api/openapi.json is out of date; regenerate with PGAIRLOCK_UPDATE_OPENAPI=1")
	}
	var doc struct {
		OpenAPI string `json:"openapi"`
	}
	_ = json.Unmarshal(got, &doc)
	if !strings.HasPrefix(doc.OpenAPI, "3.1") {
		t.Fatalf("openapi version %q, want 3.1.x", doc.OpenAPI)
	}
}

// proof.Number is sent as a JSON number literal (lossless), so the OpenAPI
// document must describe it as a number, not as the Go string it is stored in.
func TestOpenAPI_ProofNumbersAreNumbers(t *testing.T) {
	schemas := New(nil, Options{}).OpenAPI().Components.Schemas.Map()
	for _, c := range []struct{ schema, field string }{
		{"Observation", "value"}, {"Trial", "offered_qps"}, {"Trial", "completed_qps"}, {"Run", "cost_usd"},
	} {
		s, ok := schemas[c.schema]
		if !ok || s.Properties[c.field] == nil {
			t.Fatalf("schema %s has no property %s", c.schema, c.field)
		}
		if got := s.Properties[c.field].Type; got != "number" {
			t.Errorf("%s.%s has type %q, want number", c.schema, c.field, got)
		}
		// A failed probe's observation value is null (the others are omitted, not null).
		if c.field == "value" && !s.Properties[c.field].Nullable {
			t.Errorf("%s.%s is not nullable", c.schema, c.field)
		}
	}
}

// No admin path may ever be registered.
func TestOpenAPI_NoAdminPaths(t *testing.T) {
	for path := range New(nil, Options{}).OpenAPI().Paths {
		for _, bad := range []string{"/teams", "/users", "/roles", "/memberships", "/admin"} {
			if strings.HasPrefix(path, bad) {
				t.Errorf("admin path registered: %s", path)
			}
		}
	}
}
