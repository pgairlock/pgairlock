package probe

import (
	"context"
	"errors"
	"testing"
	"time"
)

// Fixture times are milliseconds after lt0, on one clock (client = server).
var lt0 = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

func at(v float64) time.Time          { return lt0.Add(dms(v)) }
func dms(v float64) time.Duration     { return time.Duration(v * float64(time.Millisecond)) }
func lsample(from, to float64) Sample { return sampleOn(be, from, to) }

var be = Backend{PID: 101, Gen: 1}

func sampleOn(b Backend, from, to float64) Sample {
	return Sample{ScheduledAt: at(from), StartedAt: at(from), Duration: dms(to - from), ExecStart: at(from), ExecEnd: at(to), Backend: b}
}

// pollAt is a poll bracketed [tb, ta] whose catalog read happens at read.
type pollAt struct{ tb, ta, read float64 }

// ep is a ground-truth lock-wait episode [from, to) of the probe backend.
type ep struct{ from, to float64 }

func every(from, to, step, width float64) []pollAt {
	var out []pollAt
	for tb := from; tb < to; tb += step {
		out = append(out, pollAt{tb, tb + width, tb})
	}
	return out
}

// world renders polls of backend be: a poll sees an episode when its read
// falls inside it; query_start is the start of the sample executing at the read.
func world(samples []Sample, ps []pollAt, eps ...ep) []Poll {
	var out []Poll
	for _, pa := range ps {
		p := Poll{ClientBefore: at(pa.tb), ClientAfter: at(pa.tb), TBefore: at(pa.tb), TAfter: at(pa.ta), Watched: []Backend{be}}
		a := Activity{PID: be.PID, State: "idle"}
		for _, s := range samples {
			if !at(pa.read).Before(s.ExecStart) && at(pa.read).Before(s.ExecEnd) {
				a.State, a.QueryStart = "active", s.ExecStart
			}
		}
		for _, e := range eps {
			if e.from <= pa.read && pa.read < e.to {
				ws := at(e.from)
				a.WaitEventType, a.WaitEvent = "Lock", "relation"
				p.Locks = append(p.Locks, LockRow{PID: be.PID, Target: "relation/5/16384////////", WaitStart: &ws, Blockers: []int32{202}})
			}
		}
		p.Activity = []Activity{a}
		out = append(out, p)
	}
	return out
}

type scripted struct {
	polls     []Poll
	i         int
	exhausted chan struct{}
}

func (s *scripted) Poll(context.Context, []Backend) (Poll, error) {
	if s.i >= len(s.polls) {
		close(s.exhausted)
		return Poll{}, errors.New("sampler connection lost")
	}
	s.i++
	return s.polls[s.i-1], nil
}

func TestLockSampler_FaultInjection(t *testing.T) {
	one := []Sample{lsample(0, 400)}
	reg := every(0, 400, 5, 1)
	mutate := func(ps []Poll, f func(i int, p *Poll)) []Poll {
		for i := range ps {
			f(i, &ps[i])
		}
		return ps
	}
	type tc struct {
		name      string
		samples   []Sample
		polls     []Poll
		interval  float64 // ms, 5 when zero
		dropAfter int     // >0: run through a Sampler that drops after this many polls; -1: drops before any
		budget    float64 // ms, 200 when zero
		want      LockVerdict
		check     func(t *testing.T, lw LockWait)
	}
	reconnected := lsample(0, 400)
	reconnected.Reconnected = true
	cases := []tc{
		{name: "no lock wait is held", samples: one, polls: world(one, reg), want: LockHeld,
			check: func(t *testing.T, lw LockWait) { eq(t, "upper", lw.Upper, dms(6)); eq(t, "lower", lw.Lower, 0) }},
		{name: "observed 300ms wait is broken", samples: one, polls: world(one, reg, ep{50, 350}), want: LockBroken,
			check: func(t *testing.T, lw LockWait) {
				eq(t, "lower", lw.Lower, dms(295))
				if lw.WaitEvent != "relation" || len(lw.Blockers) != 1 || lw.Blockers[0] != 202 {
					t.Errorf("wait_event %q blockers %v", lw.WaitEvent, lw.Blockers)
				}
			}},
		// L-AC3
		{name: "L-AC3a sampler dropped before any observation", samples: one, polls: world(one, reg), dropAfter: -1, want: LockUnobserved},
		{name: "L-AC3b sampler dropped mid-window", samples: one, polls: world(one, reg)[:40], dropAfter: 40, want: LockUnobserved,
			check: func(t *testing.T, lw LockWait) { incomplete(t, lw) }},
		{name: "L-AC3c sampler dropped after a proven break", samples: one, polls: world(one, reg, ep{10, 380})[:61], dropAfter: 61, want: LockBroken},
		// L-AC4
		{name: "L-AC4 straddling budget is unobserved", samples: one, polls: world(one, reg, ep{10, 213}), want: LockUnobserved,
			check: func(t *testing.T, lw LockWait) {
				eq(t, "lower", lw.Lower, dms(200))
				eq(t, "upper", lw.Upper, dms(206))
			}},
		{name: "L-AC4 several episodes under budget are held on maxima", samples: one, polls: world(one, reg, ep{10, 160}, ep{170, 330}), want: LockHeld,
			check: func(t *testing.T, lw LockWait) {
				eq(t, "lower", lw.Lower, dms(155))
				eq(t, "upper", lw.Upper, dms(161))
				eq(t, "cumulative", lw.Cumulative, dms(145+155))
			}},
		// L-AC4b: leave one wait and enter another between polls, same query_start.
		{name: "L-AC4b re-entry between polls is two episodes", samples: one, polls: world(one, reg, ep{10, 101}, ep{102, 190}), want: LockHeld,
			check: func(t *testing.T, lw LockWait) {
				eq(t, "lower", lw.Lower, dms(90))
				eq(t, "cumulative", lw.Cumulative, dms(90+83))
			}},
		// L-AC4c: 190ms episode plus unseen 3ms episodes (ground truth 202ms cumulative).
		{name: "L-AC4c long episode with unseen short ones is held", samples: one,
			polls: world(one, reg, ep{10, 200}, ep{201, 204}, ep{206, 209}, ep{211, 214}, ep{216, 219}), want: LockHeld,
			check: func(t *testing.T, lw LockWait) {
				eq(t, "cumulative", lw.Cumulative, dms(185))
				eq(t, "upper", lw.Upper, dms(191))
			}},
		{name: "L-AC4c poll interval over budget is unobserved", samples: one, polls: world(one, every(0, 400, 250, 1), ep{10, 200}),
			interval: 250, want: LockUnobserved, check: func(t *testing.T, lw LockWait) { eq(t, "upper", lw.Upper, dms(251)) }},
		// L-AC4d: the episode ends inside a poll's bracket; that poll sees it absent.
		{name: "L-AC4d end inside a bracket uses t_after", samples: one,
			polls: world(one, append(append(every(0, 200, 5, 1), pollAt{209, 213, 212}), every(220, 400, 5, 1)...), ep{10, 211}),
			want:  LockUnobserved, check: func(t *testing.T, lw LockWait) { eq(t, "upper", lw.Upper, dms(203)) }},
	}
	// L-AC4e: brackets [0,4] and [5,9]; an episode between the two reads is unseen wherever they fall.
	for _, r := range [][2]float64{{0, 8}, {1, 7}, {4, 5.5}} {
		s := []Sample{lsample(0, 9)}
		e := ep{r[0] + 0.25, r[1] - 0.25}
		cases = append(cases, tc{name: "L-AC4e unseen episode bound", samples: s, polls: world(s, []pollAt{{0, 4, r[0]}, {5, 9, r[1]}}, e),
			budget: 5, want: LockUnobserved, check: func(t *testing.T, lw LockWait) {
				eq(t, "upper", lw.Upper, dms(9))
				if lw.Upper < dms(e.to-e.from) {
					t.Errorf("unseen bound %v below the unseen episode %v", lw.Upper, dms(e.to-e.from))
				}
			}})
	}
	// L-AC5: incomplete coverage raises the upper bound to the sample's total
	// latency. A lock wait never exceeds it, so a total within the budget
	// still proves held (2026-12-02); over the budget it stays unobserved.
	shortReconnected := lsample(0, 120)
	shortReconnected.Reconnected = true
	short := []Sample{lsample(0, 120)}
	cases = append(cases,
		tc{name: "L-AC5 incomplete coverage within budget by total latency is held", samples: []Sample{shortReconnected},
			polls: world(short, every(0, 120, 5, 1)), want: LockHeld,
			check: func(t *testing.T, lw LockWait) { incomplete(t, lw); eq(t, "upper", lw.Upper, dms(120)) }},
		tc{name: "L-AC5 incomplete coverage with a gap but total within budget is held", samples: short, want: LockHeld,
			polls: world(short, append(every(0, 40, 5, 1), every(80, 120, 5, 1)...)),
			check: func(t *testing.T, lw LockWait) { incomplete(t, lw); eq(t, "upper", lw.Upper, dms(120)) }},
		tc{name: "no samples are unobserved", samples: nil, polls: world(one, reg), want: LockUnobserved},
		// The holder can commit between the last poll's pg_locks read and its
		// pg_blocking_pids: the blockers seen earlier in the episode are kept.
		tc{name: "blockers survive an empty last read", samples: one, want: LockBroken,
			check: func(t *testing.T, lw LockWait) {
				if len(lw.Blockers) != 1 || lw.Blockers[0] != 202 {
					t.Errorf("blockers %v, want [202]", lw.Blockers)
				}
			},
			polls: mutate(world(one, reg, ep{50, 352}), func(i int, p *Poll) {
				if i == 70 {
					p.Locks[0].Blockers = nil
				}
			})},
		tc{name: "L-AC5 reconnect", samples: []Sample{reconnected}, polls: world(one, reg), want: LockUnobserved,
			check: func(t *testing.T, lw LockWait) { incomplete(t, lw); eq(t, "upper", lw.Upper, dms(400)) }},
		tc{name: "L-AC5 missing PID row", samples: one, want: LockUnobserved, check: func(t *testing.T, lw LockWait) { incomplete(t, lw) },
			polls: mutate(world(one, reg), func(i int, p *Poll) {
				if i == 30 {
					p.Activity = nil
				}
			})},
		tc{name: "L-AC5 stale query_start", samples: one, want: LockUnobserved, check: func(t *testing.T, lw LockWait) { incomplete(t, lw) },
			polls: mutate(world(one, reg), func(i int, p *Poll) { p.Activity[0].QueryStart = at(-50) })},
		tc{name: "L-AC5 generation changed", samples: one, want: LockUnobserved, check: func(t *testing.T, lw LockWait) { incomplete(t, lw) },
			polls: mutate(world(one, reg), func(i int, p *Poll) { p.Watched = []Backend{{PID: be.PID, Gen: 2}} })},
		// Review of #284: ambiguous polls (Lock without a usable row) never prove an episode ended.
		tc{name: "ambiguous polls do not end an observed episode", samples: one, want: LockUnobserved,
			check: func(t *testing.T, lw LockWait) {
				if lw.Upper < dms(203) {
					t.Errorf("upper = %v, want at least the 203 ms episode", lw.Upper)
				}
			},
			polls: mutate(world(one, reg, ep{10, 213}), func(i int, p *Poll) {
				if r := float64(i) * 5; r == 195 || r == 200 || r == 205 || r == 210 {
					p.Locks = nil
				}
			})},
		tc{name: "Lock wait without a pg_locks row adds nothing", samples: one, want: LockHeld,
			check: func(t *testing.T, lw LockWait) { eq(t, "lower", lw.Lower, 0); eq(t, "upper", lw.Upper, dms(11)) },
			polls: mutate(world(one, reg), func(i int, p *Poll) {
				if i == 30 {
					p.Activity[0].WaitEventType, p.Activity[0].WaitEvent = "Lock", "relation"
				}
			})},
	)
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			iv, budget := dms(c.interval), dms(c.budget)
			if iv == 0 {
				iv = dms(5)
			}
			if budget == 0 {
				budget = dms(200)
			}
			polls, serr := c.polls, error(nil)
			if c.dropAfter != 0 {
				src := &scripted{polls: c.polls[:max(c.dropAfter, 0)], exhausted: make(chan struct{})}
				smp := StartSampler(src, func() []Backend { return []Backend{be} }, time.Microsecond)
				<-src.exhausted
				polls, serr = smp.Stop()
				if serr == nil {
					t.Fatal("a dropped sampler must report its error")
				}
			}
			lw := EstimateLockWait(c.samples, polls, iv, serr)
			if got := Judge(lw, budget); got != c.want {
				t.Fatalf("verdict %s, want %s (%+v)", got, c.want, lw)
			}
			if c.check != nil {
				c.check(t, lw)
			}
		})
	}
}

func eq(t *testing.T, what string, got, want time.Duration) {
	t.Helper()
	if got != want {
		t.Errorf("%s = %v, want %v", what, got, want)
	}
}

func incomplete(t *testing.T, lw LockWait) {
	t.Helper()
	if lw.Complete || lw.Reason == "" {
		t.Errorf("coverage must be incomplete with a reason, got complete=%v reason=%q", lw.Complete, lw.Reason)
	}
}
