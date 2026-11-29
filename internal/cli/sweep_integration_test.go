//go:build integration

package cli

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/pgairlock/pgairlock/internal/engineadapter"
	"github.com/pgairlock/pgairlock/internal/store/storetest"
	"github.com/pgairlock/pgairlock/lab/golden"
	"github.com/pgairlock/pgairlock/pkg/engine/clone"
)

// Issue #17 (T17.1): a clone recorded in the lease table by a run that
// crashed is dropped when serve starts; a pgairlock_* database the lease
// table does not record is kept.
func TestServe_SweepsAbandonedCloneAtStartup(t *testing.T) {
	dsn := os.Getenv("PGAIRLOCK_TEST_DSN")
	if dsn == "" {
		t.Skip("PGAIRLOCK_TEST_DSN not set")
	}
	ctx := context.Background()
	pc, err := pgx.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(golden.LabPortEnv, fmt.Sprint(pc.Port))
	a, err := pgx.ConnectConfig(ctx, pc)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close(ctx)
	if err := golden.EnsureTestTemplate(ctx, a); err != nil {
		t.Fatal(err)
	}
	id := rand.Uint32()
	abandoned := fmt.Sprintf("%sit_sweep_rec_%08x", clone.Prefix, id)
	unrecorded := fmt.Sprintf("%sit_sweep_unrec_%08x", clone.Prefix, id)
	drop := func(name string) {
		_, _ = a.Exec(ctx, "DROP DATABASE IF EXISTS "+pgx.Identifier{name}.Sanitize()+" WITH (FORCE)")
	}
	t.Cleanup(func() { drop(abandoned); drop(unrecorded) })
	if _, err := a.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{unrecorded}.Sanitize()); err != nil {
		t.Fatal(err)
	}

	// A run takes the lab server's lease (the key rehearsals use), records a
	// clone and crashes: its sessions end and its lease expires.
	l, err := clone.Acquire(ctx, clone.Config{Server: fmt.Sprintf("%s:%d", pc.Host, pc.Port), Holder: "crashed-run",
		TTL: time.Second, Connect: func(ctx context.Context) (*pgx.Conn, error) { return pgx.ConnectConfig(ctx, pc.Copy()) }})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.CreateClone(ctx, golden.TestTemplate, abandoned); err != nil {
		l.Release()
		t.Fatal(err)
	}
	if _, err := a.Exec(ctx, "SELECT pg_terminate_backend(pid) FROM unnest($1::int[]) pid", []int64{int64(l.LockPID()), int64(l.LabPID())}); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(10 * time.Second); ; {
		var left int
		if err := a.QueryRow(ctx, "SELECT count(*) FROM pg_stat_activity WHERE pid = ANY($1::int[])",
			[]int64{int64(l.LockPID()), int64(l.LabPID())}).Scan(&left); err != nil {
			t.Fatal(err)
		}
		if left == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("crashed run's backends did not end")
		}
		time.Sleep(20 * time.Millisecond)
	}
	time.Sleep(1500 * time.Millisecond) // past the crashed run's TTL
	if !dbExistsCLI(t, a, abandoned) {
		t.Fatal("setup: the abandoned clone must exist before serve starts")
	}

	labCfg := filepath.Join(t.TempDir(), "lab.json")
	if err := os.WriteFile(labCfg, []byte(`{"rehearse":{"user":"pgairlock_rehearse","password":"x"},"probe":{"user":"pgairlock_probe","password":"x"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{
		EnvSecretKey:                 base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{5}, 32)),
		engineadapter.EnvLabDSN:      dsn,
		engineadapter.EnvLabTemplate: golden.TestTemplate,
		golden.EnvLabConfig:          labCfg,
	}
	sctx, cancel := context.WithCancel(ctx)
	defer cancel()
	addr := make(chan string, 1)
	done := make(chan int, 1)
	var errb syncBuffer
	go func() {
		done <- Run(sctx, []string{"serve", "--addr", "127.0.0.1:0", "--database-url", storetest.NewDatabase(t), "--web-dir", t.TempDir()}, Deps{
			Stdout: io.Discard, Stderr: &errb, OSUser: "op", Getenv: func(k string) string { return env[k] },
			OnListen: func(s string) { addr <- s },
		})
	}()
	select {
	case <-addr:
	case code := <-done:
		t.Fatalf("serve exited %d: %s", code, errb.String())
	case <-time.After(60 * time.Second):
		t.Fatal("serve did not start")
	}
	if dbExistsCLI(t, a, abandoned) {
		t.Errorf("serve started without dropping the recorded, abandoned clone %s (stderr: %s)", abandoned, errb.String())
	}
	if !dbExistsCLI(t, a, unrecorded) {
		t.Errorf("serve dropped %s, which the lease table never recorded", unrecorded)
	}
	cancel()
	select {
	case code := <-done:
		if code != 0 {
			t.Fatalf("serve exit %d: %s", code, errb.String())
		}
	case <-time.After(10 * time.Second):
		t.Fatal("serve did not stop")
	}
}

func dbExistsCLI(t *testing.T, a *pgx.Conn, name string) bool {
	t.Helper()
	var ok bool
	if err := a.QueryRow(context.Background(), `SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = $1)`, name).Scan(&ok); err != nil {
		t.Fatal(err)
	}
	return ok
}

// Issue #17 (#126 review): a lab that accepts connections and never answers
// cannot keep serve from listening: the startup sweep is bounded and reported.
func TestServe_StartsWhenLabHangs(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var held []net.Conn
	accepted := make(chan struct{})
	go func() {
		defer close(accepted)
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			held = append(held, c)
		}
	}()
	defer func() {
		_ = ln.Close()
		<-accepted
		for _, c := range held {
			_ = c.Close()
		}
	}()
	port := ln.Addr().(*net.TCPAddr).Port
	t.Setenv(golden.LabPortEnv, fmt.Sprint(port))
	old := startupSweepTimeout
	startupSweepTimeout = time.Second
	t.Cleanup(func() { startupSweepTimeout = old })

	labCfg := filepath.Join(t.TempDir(), "lab.json")
	if err := os.WriteFile(labCfg, []byte(`{"rehearse":{"user":"pgairlock_rehearse","password":"x"},"probe":{"user":"pgairlock_probe","password":"x"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{
		EnvSecretKey:            base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{6}, 32)),
		engineadapter.EnvLabDSN: fmt.Sprintf("postgres://postgres:x@127.0.0.1:%d/postgres?sslmode=disable", port),
		golden.EnvLabConfig:     labCfg,
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	addr := make(chan string, 1)
	done := make(chan int, 1)
	var errb syncBuffer
	stateDSN := storetest.NewDatabase(t)
	start := time.Now()
	go func() {
		done <- Run(ctx, []string{"serve", "--addr", "127.0.0.1:0", "--database-url", stateDSN, "--web-dir", t.TempDir()}, Deps{
			Stdout: io.Discard, Stderr: &errb, OSUser: "op", Getenv: func(k string) string { return env[k] },
			OnListen: func(s string) { addr <- s },
		})
	}()
	select {
	case <-addr:
	case code := <-done:
		t.Fatalf("serve exited %d: %s", code, errb.String())
	case <-time.After(10 * time.Second):
		t.Fatalf("serve did not listen within 10 s while the lab hangs (sweep bound %v)", startupSweepTimeout)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("serve took %v to listen, want about the sweep bound %v", d, startupSweepTimeout)
	}
	if !strings.Contains(errb.String(), "startup clone sweep failed") {
		t.Errorf("stderr does not report the failed sweep: %q", errb.String())
	}
	cancel()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("serve did not stop")
	}
}
