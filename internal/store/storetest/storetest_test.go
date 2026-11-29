package storetest

import (
	"fmt"
	"testing"
)

// fakeTB records whether NewDatabase skipped or failed. Both stop the caller,
// like the real testing.TB methods, by panicking with a marker.
type fakeTB struct {
	testing.TB
	skipped, failed string
}

type stop struct{}

func (f *fakeTB) Helper() {}
func (f *fakeTB) Skipf(format string, args ...any) {
	f.skipped = fmt.Sprintf(format, args...)
	panic(stop{})
}
func (f *fakeTB) Fatalf(format string, args ...any) {
	f.failed = fmt.Sprintf(format, args...)
	panic(stop{})
}

func run(f *fakeTB) {
	defer func() {
		if r := recover(); r != nil {
			if _, ok := r.(stop); !ok {
				panic(r)
			}
		}
	}()
	NewDatabase(f)
}

// Without a DSN the integration tests skip, unless PGAIRLOCK_REQUIRE_DB=1 (CI),
// where a missing DSN fails: a misconfigured job cannot pass by skipping.
func TestNewDatabase_RequireDB(t *testing.T) {
	t.Setenv(EnvDSN, "")

	t.Setenv(EnvRequireDB, "")
	f := &fakeTB{}
	run(f)
	if f.skipped == "" || f.failed != "" {
		t.Fatalf("without %s: skipped %q, failed %q; want a skip", EnvRequireDB, f.skipped, f.failed)
	}

	t.Setenv(EnvRequireDB, "1")
	f = &fakeTB{}
	run(f)
	if f.failed == "" || f.skipped != "" {
		t.Fatalf("with %s=1: skipped %q, failed %q; want a failure", EnvRequireDB, f.skipped, f.failed)
	}
}
