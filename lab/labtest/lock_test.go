//go:build unix

package labtest

import (
	"path/filepath"
	"testing"
	"time"
)

// The lock is a flock on a shared file: a second holder (another open file
// description, as in another test process) waits until the first releases it.
func TestLockIsExclusiveAcrossHolders(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lab.lock")
	release1, err := lockFile(path)
	if err != nil {
		t.Fatal(err)
	}
	acquired := make(chan time.Time, 1)
	go func() {
		release2, err := lockFile(path)
		if err != nil {
			t.Error(err)
			acquired <- time.Time{}
			return
		}
		acquired <- time.Now()
		release2()
	}()
	select {
	case <-acquired:
		t.Fatal("second holder acquired the lock while the first held it")
	case <-time.After(200 * time.Millisecond):
	}
	released := time.Now()
	release1()
	select {
	case at := <-acquired:
		if at.Before(released) {
			t.Fatal("second holder acquired before release")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("second holder never acquired the lock after release")
	}
}

func TestLockPathIsShared(t *testing.T) {
	t.Setenv("TMPDIR", "/tmp/x")
	if p := LockPath(); filepath.Base(p) != "pgairlock-lab-tests.lock" {
		t.Fatalf("lock path = %s", p)
	}
}
