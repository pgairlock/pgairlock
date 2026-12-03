package cli

import (
	"path/filepath"
	"testing"
)

// #321: a Prisma migration that creates its tables, indexes and foreign key in
// one file blocks nobody and passes lint.
func TestLintPrismaNewTablesWithForeignKey(t *testing.T) {
	dir := filepath.Join("..", "..", "pkg", "engine", "source", "prisma", "testdata", "fk_new_tables")
	out, stderr, code := runCLI(t, nil, "lint", "--from", "prisma", "--dir", dir, "--tool-version", "7.10.1")
	if code != 0 {
		t.Fatalf("exit %d\n%s%s", code, out, stderr)
	}
}
