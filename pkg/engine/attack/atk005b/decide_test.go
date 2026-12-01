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
	s = append(series(0, 150, 2), probe.Sample{ScheduledAt: ms(150), StartedAt: ms(150), Duration: 250 * time.Millisecond})
	s = append(s, series(400, 500, 2)...)
	if st, why := Decide(s, window, budget, probe.DefaultInterval); st.Status != proof.AttackBroke {
		t.Fatalf("in-window stall over budget: %s (%s)", st.Status, why)
	}

	// A sample scheduled before the window but still running inside it is in-window.
	s = append(series(0, 90, 2), probe.Sample{ScheduledAt: ms(90), StartedAt: ms(90), Duration: 400 * time.Millisecond})
	s = append(s, series(490, 600, 2)...)
	if st, _ := Decide(s, window, budget, probe.DefaultInterval); st.Status != proof.AttackBroke {
		t.Fatalf("sample overlapping the window start: %s", st.Status)
	}

	// A timed-out sample counts as [scheduled, scheduled+60 s] and is over budget.
	s = append(series(0, 100, 2), probe.Sample{ScheduledAt: ms(50), StartedAt: ms(50), Duration: 10 * time.Millisecond, LowerBound: true, Err: errors.New("timeout")})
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
