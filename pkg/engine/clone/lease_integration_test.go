//go:build integration

package clone

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// Short timings so the protocol's waits fit in a test: heartbeat every 300 ms.
const (
	testTTL          = 900 * time.Millisecond
	testTakeoverWait = 300 * time.Millisecond
	testGrace        = 300 * time.Millisecond
)

func testDSN(t *testing.T) string {
	t.Helper()
	dsn := os.Getenv("PGAIRLOCK_TEST_DSN")
	if dsn == "" {
		t.Skip("PGAIRLOCK_TEST_DSN not set")
	}
	return dsn
}

func connector(t *testing.T) func(ctx context.Context) (*pgx.Conn, error) {
	dsn := testDSN(t)
	return func(ctx context.Context) (*pgx.Conn, error) { return pgx.Connect(ctx, dsn) }
}

func adminConn(t *testing.T) *pgx.Conn {
	t.Helper()
	c, err := pgx.Connect(context.Background(), testDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close(context.Background()) })
	return c
}

// ensureTinyTemplate creates a one-table template under a fresh per-call name
// (so clone tests are fast) and drops it when the test ends. It only drops
// the template it created: a taken name fails the test (round-5 #82).
func ensureTinyTemplate(t *testing.T, a *pgx.Conn) string {
	t.Helper()
	name := fmt.Sprintf("pgairlock_lease_tpl_%08x", rand.Uint32())
	if err := createTinyTemplate(context.Background(), a, name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx := context.Background()
		_, _ = a.Exec(ctx, "ALTER DATABASE "+pgx.Identifier{name}.Sanitize()+" IS_TEMPLATE false")
		if _, err := a.Exec(ctx, "DROP DATABASE IF EXISTS "+pgx.Identifier{name}.Sanitize()+" WITH (FORCE)"); err != nil {
			t.Errorf("drop template %s: %v", name, err)
		}
	})
	return name
}

// createTinyTemplate creates the template name. It never drops anything: a
// name that exists already fails with duplicate_database.
func createTinyTemplate(ctx context.Context, a *pgx.Conn, name string) error {
	if _, err := a.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{name}.Sanitize()); err != nil {
		return err
	}
	cfg := a.Config().Copy()
	cfg.Database = name
	c, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return err
	}
	_, err = c.Exec(ctx, "CREATE TABLE t (id bigint PRIMARY KEY, v text); INSERT INTO t VALUES (1, 'a')")
	_ = c.Close(ctx)
	if err != nil {
		return err
	}
	_, err = a.Exec(ctx, "ALTER DATABASE "+pgx.Identifier{name}.Sanitize()+" IS_TEMPLATE true ALLOW_CONNECTIONS false")
	return err
}

// testConfig returns a lease config with a unique server and advisory key, so
// these tests never contend with other users of the lab.
func testConfig(t *testing.T, holder string) Config {
	server := fmt.Sprintf("it-%s-%d", t.Name(), rand.Int64())
	if len(server) > 60 {
		server = server[len(server)-60:]
	}
	return Config{Server: server, Holder: holder, Connect: connector(t), Key: rand.Int64N(1<<62) + 1,
		TTL: testTTL, TakeoverWait: testTakeoverWait, CancelGrace: testGrace, WaitTimeout: 30 * time.Second}
}

func cloneName(t *testing.T, s string) string {
	return fmt.Sprintf("%sit_%s_%d", Prefix, s, rand.IntN(1_000_000))
}

func dbExists(t *testing.T, a *pgx.Conn, name string) bool {
	t.Helper()
	var ok bool
	if err := a.QueryRow(context.Background(), `SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = $1)`, name).Scan(&ok); err != nil {
		t.Fatal(err)
	}
	return ok
}

func backendAlive(t *testing.T, a *pgx.Conn, pid uint32) bool {
	t.Helper()
	var ok bool
	if err := a.QueryRow(context.Background(), `SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE pid = $1)`, pid).Scan(&ok); err != nil {
		t.Fatal(err)
	}
	return ok
}

func holdsKey(t *testing.T, a *pgx.Conn, pid uint32, key int64) bool {
	t.Helper()
	var ok bool
	if err := a.QueryRow(context.Background(), `SELECT EXISTS (SELECT 1 FROM pg_locks WHERE locktype = 'advisory' AND granted
		AND objsubid = 1 AND ((classid::bigint << 32) | objid::bigint) = $1 AND pid = $2)`, key, pid).Scan(&ok); err != nil {
		t.Fatal(err)
	}
	return ok
}

func cleanupDB(t *testing.T, a *pgx.Conn, names ...string) {
	t.Cleanup(func() {
		for _, n := range names {
			_, _ = a.Exec(context.Background(), "DROP DATABASE IF EXISTS "+pgx.Identifier{n}.Sanitize()+" WITH (FORCE)")
		}
	})
}

// R-AC3 + R-AC3g: W1 runs a lab step longer than takeover_wait and the TTL while
// heartbeating; W2 waits, fences nothing, and starts only after W1 releases.
func TestClone_LeaseSerializes(t *testing.T) {
	a := adminConn(t)
	tinyTemplate := ensureTinyTemplate(t, a)
	ctx := context.Background()
	cfg1 := testConfig(t, "w1")
	cfg2 := cfg1
	cfg2.Holder = "w2"
	c1, c2 := cloneName(t, "ser1"), cloneName(t, "ser2")
	cleanupDB(t, a, c1, c2)

	w1, err := Acquire(ctx, cfg1)
	if err != nil {
		t.Fatal(err)
	}
	token := w1.Token()
	lockPID, labPID := w1.LockPID(), w1.LabPID()
	if _, err := w1.CreateClone(ctx, tinyTemplate, c1); err != nil {
		t.Fatal(err)
	}

	var w2At atomic.Int64
	w2c := make(chan *Lease, 1)
	go func() {
		w2, err := Acquire(ctx, cfg2)
		if err != nil {
			t.Error(err)
			w2c <- nil
			return
		}
		w2At.Store(time.Now().UnixNano())
		w2c <- w2
	}()

	// A step of 2.5 s: longer than takeover_wait (300 ms) and the TTL (900 ms).
	if err := w1.Step(ctx, func(ctx context.Context, lab *pgx.Conn) error {
		_, err := lab.Exec(ctx, "SELECT pg_sleep(2.5)")
		return err
	}); err != nil {
		t.Fatalf("live holder was fenced out during a long step: %v", err)
	}
	if !backendAlive(t, a, lockPID) || !backendAlive(t, a, labPID) {
		t.Fatal("a backend of the live holder was cancelled or terminated")
	}
	if w1.Token() != token || w2At.Load() != 0 {
		t.Fatalf("token changed or W2 got the lease while W1 held it")
	}
	if err := w1.DropClone(ctx, c1); err != nil {
		t.Fatal(err)
	}
	released := time.Now()
	w1.Release()

	w2 := <-w2c
	if w2 == nil {
		t.FailNow()
	}
	defer w2.Release()
	if time.Unix(0, w2At.Load()).Before(released) {
		t.Fatal("W2 obtained the lease before W1 released it")
	}
	if w2.Token() == token {
		t.Fatal("W2 must hold a new fencing token")
	}
	if _, err := w2.CreateClone(ctx, tinyTemplate, c2); err != nil {
		t.Fatal(err)
	}
	if dbExists(t, a, c1) {
		t.Fatal("two clones exist at once")
	}
	if err := w2.DropClone(ctx, c2); err != nil {
		t.Fatal(err)
	}
}

// R-AC3h: W1's heartbeats stop; once expires_at <= now(), W2 cancels W1's lab
// backend and terminates its lock backend from the admin connection, and takes
// over only after none of W1's backends remains. W1's step ends with lease_lost.
func TestLease_StaleHolderFencedFromAdmin(t *testing.T) {
	a := adminConn(t)
	ctx := context.Background()
	cfg1 := testConfig(t, "w1")
	block := make(chan struct{})
	cfg1.Hooks.BeforeHeartbeat = func() { <-block } // heartbeats stop
	t.Cleanup(func() { close(block) })
	cfg2 := cfg1
	cfg2.Holder = "w2"
	cfg2.Hooks = Hooks{}
	var w1Left atomic.Int64
	w1Left.Store(-1)
	cfg2.Hooks.BeforeTakeoverUpdate = func() error {
		var n int64
		// A failed read must fail the takeover, never count as "no backends left".
		if err := a.QueryRow(context.Background(), `SELECT count(*) FROM pg_stat_activity WHERE application_name = $1`, cfg1.appName()).Scan(&n); err != nil {
			return fmt.Errorf("sample W1 backends: %w", err)
		}
		w1Left.Store(n)
		return nil
	}

	w1, err := Acquire(ctx, cfg1)
	if err != nil {
		t.Fatal(err)
	}
	defer w1.Release()
	lockPID, labPID := w1.LockPID(), w1.LabPID()
	stepErr := make(chan error, 1)
	go func() {
		stepErr <- w1.Step(ctx, func(ctx context.Context, lab *pgx.Conn) error {
			_, err := lab.Exec(ctx, "SELECT pg_sleep(30)")
			return err
		})
	}()
	start := time.Now()
	w2, err := Acquire(ctx, cfg2)
	if err != nil {
		t.Fatal(err)
	}
	defer w2.Release()
	if time.Since(start) < testTTL {
		t.Fatal("W2 took over before the lease could have expired")
	}
	if n := w1Left.Load(); n != 0 {
		t.Fatalf("takeover update ran while %d backend(s) of W1 remained", n)
	}
	if backendAlive(t, a, lockPID) || backendAlive(t, a, labPID) {
		t.Fatal("W1 backends still present after takeover")
	}
	select {
	case err := <-stepErr:
		if !errors.Is(err, ErrLeaseLost) {
			t.Fatalf("W1 step: %v, want lease_lost (result discarded)", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("W1 step still running after takeover")
	}
	if err := w1.Step(ctx, func(context.Context, *pgx.Conn) error { return nil }); !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("W1 next step: %v, want lease_lost", err)
	}
}

// R-AC3b: W1 pauses past expiry; W2 takes over, drops W1's recorded clone and
// creates its own; W1 is refused with lease_lost and drops nothing.
func TestClone_LeaseExpiryOldWorkerRefused(t *testing.T) {
	a := adminConn(t)
	tinyTemplate := ensureTinyTemplate(t, a)
	ctx := context.Background()
	cfg1 := testConfig(t, "w1")
	cfg2 := cfg1
	cfg2.Holder = "w2"
	c1, c2 := cloneName(t, "exp1"), cloneName(t, "exp2")
	cleanupDB(t, a, c1, c2)

	w1, err := Acquire(ctx, cfg1)
	if err != nil {
		t.Fatal(err)
	}
	defer w1.Release()
	if _, err := w1.CreateClone(ctx, tinyTemplate, c1); err != nil {
		t.Fatal(err)
	}
	// W1 is paused: no steps, no heartbeats.
	w2, err := Acquire(ctx, cfg2)
	if err != nil {
		t.Fatal(err)
	}
	defer w2.Release()
	if dbExists(t, a, c1) {
		t.Fatal("W2 must drop W1's recorded clone before creating its own")
	}
	if _, err := w2.CreateClone(ctx, tinyTemplate, c2); err != nil {
		t.Fatal(err)
	}
	if _, err := w1.CreateClone(ctx, tinyTemplate, cloneName(t, "exp3")); !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("W1 create after takeover: %v, want lease_lost", err)
	}
	if err := w1.DropClone(ctx, c2); !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("W1 drop after takeover: %v, want lease_lost", err)
	}
	if !dbExists(t, a, c2) {
		t.Fatal("W1 touched W2's clone")
	}
	if err := w2.DropClone(ctx, c2); err != nil {
		t.Fatal(err)
	}
}

// R-AC3c: two racers run the conditional update on the same observed token:
// exactly one wins; the loser gets lease_lost.
func TestClone_TakeoverTwoRacers(t *testing.T) {
	a := adminConn(t)
	ctx := context.Background()
	cfg := testConfig(t, "crashed")
	if _, err := a.Exec(ctx, schemaSQL); err != nil {
		t.Fatal(err)
	}
	var observed int64
	if err := a.QueryRow(ctx, `INSERT INTO pgairlock_clone_leases (server, fencing_token, holder_run, clone_name, expires_at)
		VALUES ($1, nextval('pgairlock_lease_fence'), 'crashed', 'pgairlock_clone_gone', now() - interval '1 second')
		RETURNING fencing_token`, cfg.Server).Scan(&observed); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	barrier := make(chan struct{})
	results := make([]error, 2)
	for i := range 2 {
		c, err := pgx.Connect(ctx, testDSN(t))
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close(ctx)
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-barrier
			_, _, results[i] = takeoverUpdate(ctx, c, cfg.Server, fmt.Sprintf("racer%d", i), observed, testTTL)
		}()
	}
	close(barrier)
	wg.Wait()
	wins, lost := 0, 0
	for _, err := range results {
		switch {
		case err == nil:
			wins++
		case errors.Is(err, ErrLeaseLost):
			lost++
		default:
			t.Fatal(err)
		}
	}
	if wins != 1 || lost != 1 {
		t.Fatalf("wins=%d lost=%d, want exactly one winner", wins, lost)
	}
	var pending *string
	_ = a.QueryRow(ctx, `SELECT pending_drop FROM pgairlock_clone_leases WHERE server = $1`, cfg.Server).Scan(&pending)
	if pending == nil || *pending != "pgairlock_clone_gone" {
		t.Fatalf("the winner must carry the old clone as pending_drop, got %v", pending)
	}
}

// R-AC3d: W1 pauses after validation, before CREATE DATABASE. Its lease expires,
// W2 takes over; when W1 resumes, its step fails with lease_lost and its clone
// is never created.
func TestClone_PauseBetweenValidationAndExecution(t *testing.T) {
	a := adminConn(t)
	tinyTemplate := ensureTinyTemplate(t, a)
	ctx := context.Background()
	cfg1 := testConfig(t, "w1")
	pause := make(chan struct{})
	paused := make(chan struct{})
	var once sync.Once
	cfg1.Hooks.AfterValidate = func() { once.Do(func() { close(paused); <-pause }) }
	cfg2 := cfg1
	cfg2.Holder = "w2"
	cfg2.Hooks = Hooks{}
	c1 := cloneName(t, "pause1")
	cleanupDB(t, a, c1)

	w1, err := Acquire(ctx, cfg1)
	if err != nil {
		t.Fatal(err)
	}
	defer w1.Release()
	createErr := make(chan error, 1)
	go func() { _, err := w1.CreateClone(ctx, tinyTemplate, c1); createErr <- err }()
	<-paused
	w2, err := Acquire(ctx, cfg2)
	if err != nil {
		t.Fatal(err)
	}
	defer w2.Release()
	close(pause)
	if err := <-createErr; !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("W1 create after resuming: %v, want lease_lost", err)
	}
	if dbExists(t, a, c1) {
		t.Fatal("W1 created a clone after losing the lease")
	}
}

// R-AC3f: the winner crashes after the takeover update, before dropping
// pending_drop; the startup sweep drops it and clears pending_drop.
func TestLease_PendingDropSweep(t *testing.T) {
	a := adminConn(t)
	tinyTemplate := ensureTinyTemplate(t, a)
	ctx := context.Background()
	cfg1 := testConfig(t, "w1")
	c1 := cloneName(t, "sweep1")
	cleanupDB(t, a, c1)
	w1, err := Acquire(ctx, cfg1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w1.CreateClone(ctx, tinyTemplate, c1); err != nil {
		t.Fatal(err)
	}
	w1.closeConns() // crash: no release, the clone stays recorded

	cfg2 := cfg1
	cfg2.Holder = "w2"
	cfg2.Hooks.AfterTakeoverUpdate = func(pending string) error {
		if pending != c1 {
			t.Errorf("pending_drop = %q, want %q", pending, c1)
		}
		return errors.New("crash after takeover update")
	}
	if _, err := Acquire(ctx, cfg2); err == nil {
		t.Fatal("expected the simulated crash")
	}
	if !dbExists(t, a, c1) {
		t.Fatal("the crashed winner must not have dropped anything")
	}

	cfg3 := cfg1
	cfg3.Holder = "sweeper"
	if err := Sweep(ctx, cfg3); err != nil {
		t.Fatal(err)
	}
	if dbExists(t, a, c1) {
		t.Fatal("startup sweep did not drop pending_drop")
	}
	var pending *string
	if err := a.QueryRow(ctx, `SELECT pending_drop FROM pgairlock_clone_leases WHERE server = $1`, cfg1.Server).Scan(&pending); err != nil {
		t.Fatalf("read pending_drop: %v", err) // a failed read is not a cleared record
	}
	if pending != nil {
		t.Fatalf("pending_drop not cleared: %q", *pending)
	}
}

// R-AC3i: the advisory lock is released on every exit path.
func TestLease_UnlockOnEveryExitPath(t *testing.T) {
	a := adminConn(t)
	ctx := context.Background()
	paths := map[string]func(ctx context.Context, cancel context.CancelFunc, l *Lease) error{
		"success": func(context.Context, context.CancelFunc, *Lease) error { return nil },
		"error":   func(context.Context, context.CancelFunc, *Lease) error { return errors.New("boom") },
		"lease_lost": func(ctx context.Context, _ context.CancelFunc, l *Lease) error {
			if _, err := a.Exec(ctx, `UPDATE pgairlock_clone_leases SET fencing_token = fencing_token + 1000000 WHERE server = $1`, l.cfg.Server); err != nil {
				return err
			}
			return l.Step(ctx, func(context.Context, *pgx.Conn) error { return nil })
		},
		"panic": func(context.Context, context.CancelFunc, *Lease) error { panic("step panicked") },
		"sigint": func(ctx context.Context, cancel context.CancelFunc, l *Lease) error {
			return l.Step(ctx, func(ctx context.Context, lab *pgx.Conn) error {
				time.AfterFunc(200*time.Millisecond, cancel) // SIGINT cancels the context
				_, err := lab.Exec(ctx, "SELECT pg_sleep(10)")
				return err
			})
		},
	}
	for name, fn := range paths {
		t.Run(name, func(t *testing.T) {
			cfg := testConfig(t, "exit-"+name)
			var pid uint32
			runCtx, cancel := context.WithCancel(ctx)
			defer cancel()
			func() {
				defer func() { _ = recover() }()
				_ = WithLease(runCtx, cfg, func(ctx context.Context, l *Lease) error {
					pid = l.LockPID()
					if !holdsKey(t, a, pid, cfg.Key) {
						t.Error("advisory lock not held during the operation")
					}
					return fn(ctx, cancel, l)
				})
			}()
			if pid == 0 {
				t.Fatal("operation did not start")
			}
			if holdsKey(t, a, pid, cfg.Key) {
				t.Fatalf("advisory lock still held after %s", name)
			}
		})
	}
}

// R-AC3e: during a long step, a concurrent acquire attempt blocks on the advisory
// lock (advisory lock first, then the row) and times out cleanly; validation and
// heartbeats are short committed transactions and the lab statement runs in autocommit.
func TestLease_LockOrderNoDeadlock(t *testing.T) {
	a := adminConn(t)
	ctx := context.Background()
	cfg1 := testConfig(t, "w1")
	cfg2 := cfg1
	cfg2.Holder = "w2"
	cfg2.WaitTimeout = 1200 * time.Millisecond

	w1, err := Acquire(ctx, cfg1)
	if err != nil {
		t.Fatal(err)
	}
	defer w1.Release()
	w2err := make(chan error, 1)
	go func() {
		w2, err := Acquire(ctx, cfg2)
		if err == nil {
			w2.Release()
		}
		w2err <- err
	}()
	err = w1.Step(ctx, func(ctx context.Context, lab *pgx.Conn) error {
		if lab.PgConn().TxStatus() != 'I' {
			return errors.New("lab connection has an open transaction")
		}
		var lockIdle string
		if err := a.QueryRow(ctx, `SELECT state FROM pg_stat_activity WHERE pid = $1`, w1.LockPID()).Scan(&lockIdle); err != nil {
			return err
		}
		if lockIdle == "idle in transaction" {
			return errors.New("lock connection holds an open transaction during the step")
		}
		_, err := lab.Exec(ctx, "SELECT pg_sleep(2)")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-w2err:
		if !errors.Is(err, ErrLeaseTimeout) {
			t.Fatalf("W2: %v, want lease_timeout while W1 is alive", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("deadlock: W2 neither acquired nor timed out")
	}
}
