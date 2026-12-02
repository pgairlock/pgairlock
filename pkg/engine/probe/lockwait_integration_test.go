//go:build integration

package probe_test

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/pgairlock/pgairlock/lab/golden"
	"github.com/pgairlock/pgairlock/lab/labtest"
	"github.com/pgairlock/pgairlock/pkg/engine/probe"
)

// waitingSince blocks until pid waits on an ungranted lock with a recorded
// waitstart and returns that server time.
func waitingSince(t *testing.T, c *pgx.Conn, pid int32) time.Time {
	t.Helper()
	ctx := context.Background()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(2 * time.Millisecond) {
		var ws *time.Time
		err := c.QueryRow(ctx, "SELECT waitstart FROM pg_locks WHERE NOT granted AND pid = $1 AND waitstart IS NOT NULL", pid).Scan(&ws)
		if err == nil && ws != nil {
			return *ws
		}
	}
	t.Fatalf("backend %d never waited on a lock", pid)
	return time.Time{}
}

func serverNow(t *testing.T, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}) time.Time {
	t.Helper()
	var ts time.Time
	if err := q.QueryRow(context.Background(), "SELECT clock_timestamp()").Scan(&ts); err != nil {
		t.Fatal(err)
	}
	return ts
}

// checkBounds asserts the estimate contains the true wait, which ended
// between endLo and endHi (server time) and started at ws.
func checkBounds(t *testing.T, lw probe.LockWait, ws, endLo, endHi time.Time, event string, blocker int32, budget time.Duration) {
	t.Helper()
	t.Logf("lower=%v upper=%v cumulative=%v complete=%v reason=%q event=%s blockers=%v poll median=%v max=%v true=[%v,%v]",
		lw.Lower, lw.Upper, lw.Cumulative, lw.Complete, lw.Reason, lw.WaitEvent, lw.Blockers, lw.PollMedian, lw.PollMax, endLo.Sub(ws), endHi.Sub(ws))
	if lw.Lower > endHi.Sub(ws) || lw.Upper < endLo.Sub(ws) {
		t.Fatalf("bounds [%v, %v] do not contain the measured wait [%v, %v]", lw.Lower, lw.Upper, endLo.Sub(ws), endHi.Sub(ws))
	}
	if lw.Lower < endLo.Sub(ws)-50*time.Millisecond {
		t.Fatalf("lower bound %v far below the measured wait %v at a 5ms poll interval", lw.Lower, endLo.Sub(ws))
	}
	if lw.WaitEvent != event || !slices.Contains(lw.Blockers, blocker) {
		t.Fatalf("wait_event %q blockers %v, want %q with blocker %d", lw.WaitEvent, lw.Blockers, event, blocker)
	}
	if v := probe.Judge(lw, budget); v != probe.LockBroken {
		t.Fatalf("verdict %s, want broken", v)
	}
}

// L-AC1 (sampler part): a write probe blocked by ACCESS EXCLUSIVE for 300ms
// after it was seen waiting.
func TestLockWait_ControlledBlockerBreaks(t *testing.T) {
	ctx := context.Background()
	cfg := freshClone(t, "it_lockwait_blocker")
	r, err := probe.StartWith(ctx, cfg, []probe.Target{{Kind: probe.Write, Table: "customer_interactions", Key: golden.SentinelID, Column: "kind"}}, probe.Options{})
	if err != nil {
		t.Fatal(err)
	}
	smp, err := probe.StartLockSampler(ctx, cfg, r.Backends, 0)
	if err != nil {
		r.Stop()
		t.Fatal(err)
	}
	admin, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close(ctx)
	holder, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Close(ctx)
	time.Sleep(100 * time.Millisecond)
	tx, err := holder.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, "LOCK TABLE customer_interactions IN ACCESS EXCLUSIVE MODE"); err != nil {
		t.Fatal(err)
	}
	ws := waitingSince(t, admin, r.Backends()[0].PID) // the timer starts once the probe is seen waiting
	time.Sleep(300 * time.Millisecond)
	endLo := serverNow(t, tx)
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	endHi := serverNow(t, admin)
	time.Sleep(100 * time.Millisecond)
	series := r.Stop()
	polls, serr := smp.Stop()
	if serr != nil {
		t.Fatalf("sampler dropped: %v", serr)
	}
	lw := probe.EstimateLockWait(series[0].Samples, polls, probe.DefaultLockPollInterval, serr)
	checkBounds(t, lw, ws, endLo, endHi, "relation", int32(holder.PgConn().PID()), 200*time.Millisecond)
}

// L-AC7 (advisory part): an advisory-lock wait counts as a lock wait.
func TestLockWait_Advisory(t *testing.T) {
	ctx := context.Background()
	cfg, err := pgx.ParseConfig(labtest.DSN(t))
	if err != nil {
		t.Fatal(err)
	}
	conns := make([]*pgx.Conn, 3)
	for i := range conns {
		if conns[i], err = pgx.ConnectConfig(ctx, cfg); err != nil {
			t.Fatal(err)
		}
		defer conns[i].Close(ctx)
	}
	holder, waiter, admin := conns[0], conns[1], conns[2]
	const key = 914_098
	if _, err := holder.Exec(ctx, "SELECT pg_advisory_lock($1)", key); err != nil {
		t.Fatal(err)
	}
	be := probe.Backend{PID: int32(waiter.PgConn().PID()), Gen: 1}
	smp, err := probe.StartLockSampler(ctx, cfg, func() []probe.Backend { return []probe.Backend{be} }, 0)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(20 * time.Millisecond)
	s := probe.Sample{Backend: be, ExecStart: time.Now()}
	s.ScheduledAt, s.StartedAt = s.ExecStart, s.ExecStart
	done := make(chan error, 1)
	go func() {
		_, err := waiter.Exec(ctx, "SELECT pg_advisory_lock($1)", key)
		s.ExecEnd = time.Now()
		done <- err
	}()
	ws := waitingSince(t, admin, be.PID)
	time.Sleep(150 * time.Millisecond)
	endLo := serverNow(t, holder)
	if _, err := holder.Exec(ctx, "SELECT pg_advisory_unlock($1)", key); err != nil {
		t.Fatal(err)
	}
	endHi := serverNow(t, admin)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	s.Duration = s.ExecEnd.Sub(s.ExecStart)
	time.Sleep(20 * time.Millisecond)
	polls, serr := smp.Stop()
	if _, err := waiter.Exec(ctx, "SELECT pg_advisory_unlock($1)", key); err != nil {
		t.Fatal(err)
	}
	lw := probe.EstimateLockWait([]probe.Sample{s}, polls, probe.DefaultLockPollInterval, serr)
	checkBounds(t, lw, ws, endLo, endHi, "advisory", int32(holder.PgConn().PID()), 100*time.Millisecond)
}

// One poll is one simple-protocol call of four statements (spec "Sampler"):
// its server bracket lies inside the client's round trip, every watched
// backend is returned with its query_start parsed on server time, and an empty
// watch list polls cleanly (the sampler starts before the probes report PIDs).
func TestLockSampler_OnePollOneCall(t *testing.T) {
	ctx := context.Background()
	cfg, err := pgx.ParseConfig(labtest.DSN(t))
	if err != nil {
		t.Fatal(err)
	}
	busy, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close(ctx)
	be := probe.Backend{PID: int32(busy.PgConn().PID()), Gen: 1}
	watch := []probe.Backend{}
	var mu sync.Mutex
	smp, err := probe.StartLockSampler(ctx, cfg, func() []probe.Backend { mu.Lock(); defer mu.Unlock(); return watch }, 0)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(30 * time.Millisecond)
	mu.Lock()
	watch = []probe.Backend{be}
	mu.Unlock()
	before := serverNow(t, busy)
	done := make(chan error, 1)
	go func() { _, err := busy.Exec(ctx, "SELECT pg_sleep(0.1)"); done <- err }()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	polls, serr := smp.Stop()
	if serr != nil {
		t.Fatalf("sampler dropped: %v", serr)
	}
	var active bool
	for _, p := range polls {
		if p.TAfter.Before(p.TBefore) || p.ClientAfter.Before(p.ClientBefore) {
			t.Fatalf("poll bracket out of order: %+v", p)
		}
		for _, a := range p.Activity {
			if a.PID == be.PID && a.State == "active" {
				active = true
				if d := a.QueryStart.Sub(before); d < -time.Second || d > time.Second {
					t.Fatalf("query_start %v not within a second of %v", a.QueryStart, before)
				}
			}
		}
	}
	if len(polls) < 10 || !active {
		t.Fatalf("%d polls, saw the busy backend active: %v", len(polls), active)
	}
	lw := probe.EstimateLockWait(nil, polls, probe.DefaultLockPollInterval, nil)
	var bracket []time.Duration
	for _, p := range polls {
		bracket = append(bracket, p.TAfter.Sub(p.TBefore))
	}
	slices.Sort(bracket)
	t.Logf("%d polls, poll spacing median=%v max=%v, server bracket t_after-t_before median=%v max=%v",
		len(polls), lw.PollMedian, lw.PollMax, bracket[len(bracket)/2], bracket[len(bracket)-1])
}
