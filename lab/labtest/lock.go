//go:build unix

// Package labtest holds the helpers every integration test on the lab Postgres
// uses: DSN reads the test server DSN (failing under PGAIRLOCK_REQUIRE_DB=1),
// Roles creates per-test roles so tests never alter the shared lab roles, and
// Main serializes test binaries.
//
// Every integration test binary takes one cross-process lock for its whole
// run (TestMain), so `go test -tags integration ./...` is safe without -p 1:
// the cluster-wide clone lease, the shared test templates and the clone names
// are never used by two test processes at once.
package labtest

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// LockPath is the shared lock file: $TMPDIR/pgairlock-lab-tests.lock.
func LockPath() string { return filepath.Join(os.TempDir(), "pgairlock-lab-tests.lock") }

// lockFile blocks until it holds an exclusive flock on path.
func lockFile(path string) (release func(), err error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o666)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("flock %s: %w", path, err)
	}
	return func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
	}, nil
}

// Main runs the tests of one package while holding the shared lab lock.
// Use it as: func TestMain(m *testing.M) { labtest.Main(m) }
func Main(m *testing.M) {
	release, err := lockFile(LockPath())
	if err != nil {
		fmt.Fprintln(os.Stderr, "labtest:", err)
		os.Exit(2)
	}
	code := m.Run()
	release()
	os.Exit(code)
}
