package labtest

import (
	"fmt"
	"testing"
)

// fakeTB records whether DSN skipped or failed. Both stop the caller, like
// the real testing.TB methods, by panicking with a marker.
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

func dsn(f *fakeTB) (got string) {
	defer func() {
		if r := recover(); r != nil {
			if _, ok := r.(stop); !ok {
				panic(r)
			}
		}
	}()
	return DSN(f)
}

// Without a DSN an integration test skips, unless PGAIRLOCK_REQUIRE_DB=1 (CI),
// where it fails: a misconfigured job cannot pass by skipping.
func TestDSN_RequireDB(t *testing.T) {
	t.Setenv(EnvDSN, "")
	t.Setenv(EnvRequireDB, "")
	f := &fakeTB{}
	dsn(f)
	if f.skipped == "" || f.failed != "" {
		t.Fatalf("without %s: skipped %q, failed %q; want a skip", EnvRequireDB, f.skipped, f.failed)
	}

	t.Setenv(EnvRequireDB, "1")
	f = &fakeTB{}
	dsn(f)
	if f.failed == "" || f.skipped != "" {
		t.Fatalf("with %s=1: skipped %q, failed %q; want a failure", EnvRequireDB, f.skipped, f.failed)
	}

	t.Setenv(EnvDSN, "postgres://x@127.0.0.1:55432/postgres")
	f = &fakeTB{}
	if got := dsn(f); got != "postgres://x@127.0.0.1:55432/postgres" || f.failed != "" || f.skipped != "" {
		t.Fatalf("with a DSN: got %q, skipped %q, failed %q", got, f.skipped, f.failed)
	}
}

// Tests create databases and roles, so a DSN with any non-loopback host fails.
func TestDSN_LoopbackOnly(t *testing.T) {
	for v, ok := range map[string]bool{
		"postgres://u@127.0.0.1:55432/db": true, "postgres://u@localhost:5432/db": true, "postgres://u@[::1]/db": true,
		"postgres://u@db.example.com/db": false, "postgres://u@localhost,db.example.com/db": false, "host=10.0.0.5 user=u": false,
	} {
		t.Setenv(EnvDSN, v)
		f := &fakeTB{}
		if got := dsn(f); (got == v && f.failed == "") != ok {
			t.Errorf("%s: got %q, failed %q", v, got, f.failed)
		}
	}
}
