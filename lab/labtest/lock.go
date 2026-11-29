//go:build unix

// Package labtest serializes integration tests that share the lab Postgres.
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

// RolesConfigPath is the lab config every integration test package shares, so
// the lab roles keep one password across packages: /var/folders/5l/91q1cqk12z55z41d6nw2pgzr0000gn/T//pgairlock-lab-test-roles.json.
func RolesConfigPath() string { return filepath.Join(os.TempDir(), "pgairlock-lab-test-roles.json") }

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
