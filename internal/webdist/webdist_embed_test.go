//go:build webdist

package webdist

import (
	"io/fs"
	"testing"
)

// Run after scripts/build-console.sh: go test -tags webdist ./internal/webdist
func TestEmbeddedConsoleHasIndex(t *testing.T) {
	f := FS()
	if f == nil {
		t.Fatal("webdist build without an embedded console")
	}
	if _, err := fs.Stat(f, "index.html"); err != nil {
		t.Fatalf("embedded console has no index.html: %v", err)
	}
}
