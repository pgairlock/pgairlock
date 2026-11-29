package golden_test

import (
	"context"
	"os"
	"testing"

	"github.com/pgairlock/pgairlock/lab/golden"
)

// Role names must be two distinct non-empty names; invalid pairs are refused
// before the config file is read or the server is touched.
func TestEnsureRolesNamedRefusesInvalidNames(t *testing.T) {
	path := t.TempDir() + "/lab.json"
	for _, names := range [][2]string{{"", "p"}, {"r", ""}, {"same", "same"}} {
		if _, err := golden.EnsureRolesNamed(context.Background(), nil, path, names[0], names[1]); err == nil {
			t.Errorf("EnsureRolesNamed(%q, %q) accepted", names[0], names[1])
		}
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("config file written for refused names: %v", err)
	}
}
