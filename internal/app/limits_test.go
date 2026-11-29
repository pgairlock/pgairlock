//go:build integration

package app

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/pgairlock/pgairlock/internal/auth"
	"github.com/pgairlock/pgairlock/internal/policy"
	"github.com/pgairlock/pgairlock/internal/store"
	"github.com/pgairlock/pgairlock/internal/store/storetest"
	"github.com/pgairlock/pgairlock/pkg/proof"
)

// blockingEngine is the fake engine whose Rehearse waits on gate when set,
// or fails when fail is set.
type blockingEngine struct {
	*FakeEngine
	entered chan struct{}
	gate    chan struct{}
	fail    bool
}

func (e *blockingEngine) Rehearse(ctx context.Context, c Change, m proof.Manifest) (proof.Proof, error) {
	if e.gate != nil {
		e.entered <- struct{}{}
		<-e.gate
	}
	if e.fail {
		return proof.Proof{}, errors.New("engine failed")
	}
	return e.FakeEngine.Rehearse(ctx, c, m)
}

type limitsWorld struct {
	a      *App
	eng    *blockingEngine
	agent  auth.Principal
	change store.Change
	now    time.Time
}

func newLimitsWorld(t *testing.T) *limitsWorld {
	t.Helper()
	ctx := context.Background()
	dsn := storetest.NewDatabase(t)
	if err := store.Migrate(ctx, dsn); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(ctx, dsn, store.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	admin := store.Actor{Kind: store.ActorAdminCLI, Name: "admin_cli:test"}
	team, err := st.CreateTeam(ctx, admin, "team-limits")
	must(err)
	u, err := st.CreateUser(ctx, admin, "dev@limits.test", "x")
	must(err)
	must(st.AddMember(ctx, admin, u.ID, team.ID, store.RoleDeveloper))
	pr, err := st.CreateProject(ctx, admin, team.ID, "limits")
	must(err)
	must(st.SetBudget(ctx, admin, pr.ID, "write_stall_budget.public.customer_interactions", 200))
	_, h, err := auth.NewToken()
	must(err)
	tok, err := st.CreateToken(ctx, admin, store.TokenInput{OwnerID: u.ID, ProjectID: pr.ID, Scope: store.ScopeAgentPropose,
		Name: "agent", Hash: h, ExpiresAt: time.Now().Add(time.Hour)})
	must(err)
	roles, err := st.Roles(ctx, u.ID)
	must(err)
	w := &limitsWorld{eng: &blockingEngine{FakeEngine: &FakeEngine{}}, agent: auth.TokenPrincipal(tok, roles), now: time.Now()}
	w.a = New(st, w.eng)
	w.a.Now = func() time.Time { return w.now }
	w.a.RunLimits = policy.RunLimits{Concurrent: 1, PerHour: 2}
	c, err := w.a.CreateChange(ctx, w.agent, pr.ID, "limits", "",
		[]store.File{{Kind: "V", Name: "V1__limits.sql", Body: []byte("ALTER TABLE t ADD COLUMN c int;")}}, "")
	must(err)
	c, _, err = w.a.Lint(ctx, w.agent, c.ID, c.Version)
	must(err)
	w.change = c
	return w
}

// rehearse queues v (each verdict once per change: the same proof twice has
// the same digest) and rehearses the change.
func (w *limitsWorld) rehearse(t *testing.T, v proof.Verdict) error {
	t.Helper()
	w.eng.Queue(v)
	c, err := w.a.Rehearse(context.Background(), w.agent, w.change.ID, w.change.Version)
	if err == nil {
		w.change = c
	}
	return err
}

func refusedWith(err error, code string) bool {
	var pe *policy.Error
	return errors.As(err, &pe) && pe.Code == code
}

// A second rehearsal by the same agent token while one runs is refused; the
// slot is free again once the first one finishes.
func TestRehearse_ConcurrencyLimitPerToken(t *testing.T) {
	w := newLimitsWorld(t)
	w.eng.entered, w.eng.gate = make(chan struct{}, 1), make(chan struct{})
	var wg sync.WaitGroup
	var firstErr error
	wg.Add(1)
	go func() { defer wg.Done(); firstErr = w.rehearse(t, proof.VerdictRed) }()
	<-w.eng.entered
	if err := w.rehearse(t, proof.VerdictGreen); !refusedWith(err, policy.CodeRunConcurrencyLimit) {
		t.Fatalf("second concurrent rehearse: %v, want %s", err, policy.CodeRunConcurrencyLimit)
	}
	close(w.eng.gate)
	wg.Wait()
	if firstErr != nil {
		t.Fatal(firstErr)
	}
	w.eng.gate, w.eng.FakeEngine = nil, &FakeEngine{}
	if err := w.rehearse(t, proof.VerdictGreen); err != nil {
		t.Fatalf("rehearse after the first finished: %v", err)
	}
}

// A failed rehearsal releases its slot, and still counts toward the hourly cap.
func TestRehearse_SlotReleasedOnError(t *testing.T) {
	w := newLimitsWorld(t)
	w.eng.fail = true
	if err := w.rehearse(t, proof.VerdictRed); err == nil || refusedWith(err, policy.CodeRunConcurrencyLimit) {
		t.Fatalf("failing engine: %v", err)
	}
	w.eng.fail = false
	w.eng.FakeEngine = &FakeEngine{} // the failed run left its verdict queued
	if err := w.rehearse(t, proof.VerdictRed); err != nil {
		t.Fatalf("rehearse after a failed run: %v", err)
	}
}

// The N+1-th rehearsal within an hour is refused, failed runs included; an
// hour later the token may run again.
func TestRehearse_HourlyLimitPerToken(t *testing.T) {
	w := newLimitsWorld(t)
	w.a.RunLimits.PerHour = 3
	step := func(v proof.Verdict, fail bool) error {
		w.eng.FakeEngine, w.eng.fail = &FakeEngine{}, fail
		w.now = w.now.Add(time.Minute)
		return w.rehearse(t, v)
	}
	if err := step(proof.VerdictRed, false); err != nil {
		t.Fatalf("run 1: %v", err)
	}
	if err := step(proof.VerdictRed, true); err == nil || refusedWith(err, policy.CodeRunHourlyLimit) {
		t.Fatalf("run 2 (engine fails): %v", err)
	}
	if err := step(proof.VerdictGreen, false); err != nil {
		t.Fatalf("run 3: %v", err)
	}
	if err := step(proof.VerdictAmber, false); !refusedWith(err, policy.CodeRunHourlyLimit) {
		t.Fatalf("run 4 within the hour: %v, want %s", err, policy.CodeRunHourlyLimit)
	}
	w.now = w.now.Add(time.Hour)
	if err := step(proof.VerdictRed, true); err == nil || refusedWith(err, policy.CodeRunHourlyLimit) {
		t.Fatalf("run an hour later must reach the engine: %v", err)
	}
}

func TestRun_WithoutHeartbeatReleasesSlot(t *testing.T) {
	w := newLimitsWorld(t)
	ctx := context.Background()
	if _, err := w.a.st.StartRun(ctx, w.change.ID, w.agent.TokenID, w.now, w.a.RunLimits); err != nil {
		t.Fatal(err)
	}
	if _, err := w.a.st.StartRun(ctx, w.change.ID, w.agent.TokenID, w.now.Add(29*time.Second), w.a.RunLimits); !refusedWith(err, policy.CodeRunConcurrencyLimit) {
		t.Fatalf("fresh initial heartbeat lost slot: %v", err)
	}
	w.now = w.now.Add(30 * time.Second)
	if _, err := w.a.st.StartRun(ctx, w.change.ID, w.agent.TokenID, w.now, w.a.RunLimits); err != nil {
		t.Fatalf("stale run holds slot: %v", err)
	}
}

func TestRehearse_HeartbeatKeepsLongRunCounting(t *testing.T) {
	w := newLimitsWorld(t)
	ctx := context.Background()
	ticks := make(chan time.Time)
	stopped := make(chan struct{})
	w.a.runHeartbeatTicker = func() (<-chan time.Time, func()) { return ticks, func() { close(stopped) } }
	var clock sync.Mutex
	w.a.Now = func() time.Time { clock.Lock(); defer clock.Unlock(); return w.now }
	w.a.RunLimits.PerHour = 1000
	w.eng.entered, w.eng.gate = make(chan struct{}, 1), make(chan struct{})
	done := make(chan error, 1)
	go func() { done <- w.rehearse(t, proof.VerdictRed) }()
	<-w.eng.entered
	defer func() {
		close(w.eng.gate)
		if err := <-done; err != nil {
			t.Error(err)
		}
		<-stopped
	}()
	// Advance a fake clock through 31 minutes, delivering every heartbeat.
	for i := 0; i < 186; i++ {
		clock.Lock()
		w.now = w.now.Add(10 * time.Second)
		now := w.now
		clock.Unlock()
		for j := 0; j < 2; j++ {
			// The second rendezvous proves the preceding write completed.
			select {
			case ticks <- now:
			case <-time.After(30 * time.Second):
				t.Fatal("heartbeat loop did not receive tick")
			}
		}
	}
	if _, err := w.a.st.StartRun(ctx, w.change.ID, w.agent.TokenID, w.a.Now(), w.a.RunLimits); !refusedWith(err, policy.CodeRunConcurrencyLimit) {
		t.Fatalf("live run older than 30 minutes lost slot: %v", err)
	}
}
