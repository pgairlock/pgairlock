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
