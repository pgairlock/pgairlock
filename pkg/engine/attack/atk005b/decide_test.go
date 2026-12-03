package atk005b

import (
	"errors"
	"testing"
	"time"

	"github.com/pgairlock/pgairlock/pkg/engine/probe"
	"github.com/pgairlock/pgairlock/pkg/proof"
)

var t0 = time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)

func ms(n int) time.Time { return t0.Add(time.Duration(n) * time.Millisecond) }

// series of write samples every 10 ms from fromMs to toMs, each lasting durMs.
func series(fromMs, toMs, durMs int) []probe.Sample {
	var out []probe.Sample
	for at := fromMs; at < toMs; at += 10 {
		out = append(out, probe.Sample{ScheduledAt: ms(at), StartedAt: ms(at), Duration: time.Duration(durMs) * time.Millisecond})
	}
	return out
}

// locked is a write sample that took durMs, with lock-wait bounds [lower, upper] ms.
func locked(atMs, durMs, lower, upper int) probe.Sample {
	d := func(n int) time.Duration { return time.Duration(n) * time.Millisecond }
	return probe.Sample{ScheduledAt: ms(atMs), StartedAt: ms(atMs), Duration: d(durMs),
		Lock: &probe.SampleLockWait{Lower: d(lower), Upper: d(upper), Complete: true}}
}

// #289: the budget is judged on the in-window samples' lock-wait bounds, not
// on their total latency; start delays and timeouts never count as lock time.
func TestDecide_LockWaitBounds(t *testing.T) {
	window := Window{Start: ms(100), End: ms(300), Observed: true}
	dropped := locked(150, 190, 0, 190)
	dropped.Lock.SamplerErr = errors.New("lock sampler: connection reset")
	droppedAfterBreak := locked(150, 250, 220, 250)
	droppedAfterBreak.Lock.SamplerErr = dropped.Lock.SamplerErr
	unsampled := locked(150, 250, 0, 0)
	unsampled.Lock = nil
	timedOut := locked(150, 250, 0, 5)
	timedOut.LowerBound, timedOut.Err = true, errors.New("timeout")
	timedOutLocked := locked(150, 250, 240, 250)
	timedOutLocked.LowerBound, timedOutLocked.Err = true, errors.New("timeout")
	late := locked(150, 2, 0, 2)
	late.StartedAt = ms(400) // no write ran between 150 and 400 ms
	for _, c := range []struct {
		name string
		s    probe.Sample
		want proof.AttackStatus
	}{
		{"broke: lower bound over the budget", locked(150, 250, 201, 250), proof.AttackBroke},
		{"held: long latency without a lock wait", locked(150, 250, 0, 9), proof.AttackHeld},
		{"held: bounds exactly at the budget", locked(150, 250, 200, 200), proof.AttackHeld},
		{"inconclusive: bounds straddle the budget", locked(150, 250, 195, 205), proof.AttackInconclusive},
		{"inconclusive: long latency, lock wait unknown", unsampled, proof.AttackInconclusive},
		{"inconclusive: sampler dropped", dropped, proof.AttackInconclusive},
		{"broke: a proven break survives a sampler drop", droppedAfterBreak, proof.AttackBroke},
		{"inconclusive: timeout without a proven lock wait", timedOut, proof.AttackInconclusive},
		{"broke: timeout with a proven lock wait", timedOutLocked, proof.AttackBroke},
		{"inconclusive: a late start left writes unmeasured", late, proof.AttackInconclusive},
	} {
		s := append(append(series(0, 150, 2), c.s), series(400, 500, 2)...)
		if got, why := Decide(s, window, 200, probe.DefaultInterval); got.Status != c.want {
			t.Errorf("%s: %s (%s)", c.name, got.Status, why)
		}
	}
	// A lock wait over the budget outside the window never decides.
	s := append(series(0, 500, 2), locked(600, 900, 890, 900))
	if got, why := Decide(s, window, 200, probe.DefaultInterval); got.Status != proof.AttackHeld {
		t.Errorf("out-of-window lock wait: %s (%s)", got.Status, why)
	}
}

func TestDecide(t *testing.T) {
	window := Window{Start: ms(100), End: ms(300), Observed: true}
	const budget = 200

	// Held: window observed, every slot covered, in-window stalls small.
	if st, why := Decide(series(0, 500, 2), window, budget, probe.DefaultInterval); st.Status != proof.AttackHeld {
		t.Fatalf("held case: %s (%s)", st.Status, why)
	}

	// A long stall outside the window (after it) is reported, never decisive.
	s := series(0, 500, 2)
	s = append(s, probe.Sample{ScheduledAt: ms(600), StartedAt: ms(600), Duration: 900 * time.Millisecond})
	st, _ := Decide(s, window, budget, probe.DefaultInterval)
	if st.Status != proof.AttackHeld || st.OutOfWindowMaxMS < 899 || st.InWindowMaxMS > 3 {
		t.Fatalf("out-of-window stall decided the attack: %+v", st)
	}

	// Broke: one in-window sample over budget (blocked for 250 ms from inside the window).
	s = append(series(0, 150, 2), locked(150, 250, 240, 250))
	s = append(s, series(400, 500, 2)...)
	if st, why := Decide(s, window, budget, probe.DefaultInterval); st.Status != proof.AttackBroke {
		t.Fatalf("in-window stall over budget: %s (%s)", st.Status, why)
	}

	// A sample scheduled before the window but still running inside it is in-window.
	s = append(series(0, 90, 2), locked(90, 400, 390, 400))
	s = append(s, series(490, 600, 2)...)
	if st, _ := Decide(s, window, budget, probe.DefaultInterval); st.Status != proof.AttackBroke {
		t.Fatalf("sample overlapping the window start: %s", st.Status)
	}

	// A timed-out sample counts as [scheduled, scheduled+60 s], so it is in-window here.
	out := locked(50, 10, 0, 10)
	out.LowerBound, out.Err, out.Lock.Lower = true, errors.New("timeout"), 300*time.Millisecond
	s = append(series(0, 100, 2), out)
	if st, _ := Decide(s, window, budget, probe.DefaultInterval); st.Status != proof.AttackBroke {
		t.Fatalf("timed-out sample: %s", st.Status)
	}

	// Inconclusive: no window observed.
	if st, _ := Decide(series(0, 500, 2), Window{}, budget, probe.DefaultInterval); st.Status != proof.AttackInconclusive {
		t.Fatalf("no window: %s", st.Status)
	}
	// Inconclusive: window observed but no write slot scheduled inside it (too small).
	tiny := Window{Start: ms(101), End: ms(104), Observed: true}
	if st, _ := Decide(series(0, 500, 2), tiny, budget, probe.DefaultInterval); st.Status != proof.AttackInconclusive {
		t.Fatalf("no slot in window: %s", st.Status)
	}
	// Inconclusive: a hole in coverage inside the window, no stall over budget.
	holey := append(series(0, 150, 2), series(250, 500, 2)...)
	if st, why := Decide(holey, window, budget, probe.DefaultInterval); st.Status != proof.AttackInconclusive {
		t.Fatalf("coverage hole: %s (%s)", st.Status, why)
	}
	// Inconclusive: an in-window probe error (not a stall over budget).
	errs := series(0, 500, 2)
	errs[20].Err = errors.New("connection reset")
	if st, _ := Decide(errs, window, budget, probe.DefaultInterval); st.Status != proof.AttackInconclusive {
		t.Fatalf("in-window error: %s", st.Status)
	}
	// An out-of-window error does not decide.
	errs = series(0, 500, 2)
	errs[45].Err = errors.New("connection reset")
	if st, _ := Decide(errs, window, budget, probe.DefaultInterval); st.Status != proof.AttackHeld {
		t.Fatalf("out-of-window error decided: %s", st.Status)
	}
}

func TestDecideRun(t *testing.T) {
	held := Result{Status: proof.AttackHeld}
	for _, c := range []struct {
		name    string
		f       runFacts
		r       Result
		want    proof.AttackStatus
		why, in string
	}{
		{"inconclusive: stopped before measuring", runFacts{stopped: "no clone: boom"}, Result{}, proof.AttackInconclusive, "no clone: boom", ""},
		{"inconclusive: held but the migration failed", runFacts{sqlState: "23505"}, held, proof.AttackInconclusive,
			"the migration failed on the attack clone (23505)", "within budget"},
		{"held: the migration completed", runFacts{migrationCompleted: true}, held, proof.AttackHeld, "within budget", "within budget"},
		{"broke: stall over budget even when the migration failed", runFacts{sqlState: "23505"}, Result{Status: proof.AttackBroke}, proof.AttackBroke, "over", "over"},
		{"inconclusive: window verdict kept", runFacts{migrationCompleted: true}, Result{Status: proof.AttackInconclusive}, proof.AttackInconclusive, "no build window observed", "no build window observed"},
	} {
		got, why := decideRun(c.f, c.r, c.in)
		if got != c.want || why != c.why {
			t.Errorf("%s: got %q %q, want %q %q", c.name, got, why, c.want, c.why)
		}
	}
}
