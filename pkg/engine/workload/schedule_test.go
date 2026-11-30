package workload

import (
	"reflect"
	"testing"
)

func mixConfig(seed int64) Config {
	return Config{Seed: seed, OfferedQPS: 100, Concurrency: 4, HotTables: []string{"customers"}, Mix: []Query{
		{Name: "read", SQL: "SELECT $1::bigint", Weight: 80, Params: []Parameter{{Generator: "uniform_int", Min: 1, Max: 50000}}},
		{Name: "write", SQL: "SELECT $1::bigint, $2::bigint", Weight: 20, Params: []Parameter{
			{Generator: "uniform_int", Min: 7, Max: 7}, {Generator: "uniform_int", Min: 0, Max: 9223372036854775807}}},
	}}
}

func take(s *Schedule, n int) []Item {
	out := make([]Item, n)
	for i := range out {
		out[i] = s.Next()
	}
	return out
}

// Same seed, same query sequence and parameters; another seed, another sequence.
func TestScheduleDeterministic(t *testing.T) {
	a, b := take(NewSchedule(mixConfig(42)), 1000), take(NewSchedule(mixConfig(42)), 1000)
	if !reflect.DeepEqual(a, b) {
		t.Fatal("same seed produced different sequences")
	}
	if c := take(NewSchedule(mixConfig(43)), 1000); reflect.DeepEqual(a, c) {
		t.Fatal("different seeds produced the same sequence")
	}
}

// The sequence for a seed is pinned: changing the generator changes every
// recorded workload's replay, so it must be a deliberate change.
func TestSchedulePinned(t *testing.T) {
	got := take(NewSchedule(mixConfig(42)), 3)
	want := pinned42
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("seed 42 sequence changed:\n got %+v\nwant %+v", got, want)
	}
}

// Over many draws the mix follows its weights.
func TestScheduleWeights(t *testing.T) {
	s := NewSchedule(mixConfig(1))
	const n = 100000
	counts := make([]int, 2)
	for range n {
		counts[s.Next().Query]++
	}
	if share := float64(counts[0]) / n; share < 0.79 || share > 0.81 {
		t.Fatalf("read share %.4f, want 0.80±0.01 (%v)", share, counts)
	}
}

// Every parameter is an int64 inside its generator's inclusive range, in declared order.
func TestScheduleParams(t *testing.T) {
	c := mixConfig(5)
	s := NewSchedule(c)
	seenMin, seenMax := false, false
	for range 20000 {
		it := s.Next()
		q := c.Mix[it.Query]
		if len(it.Args) != len(q.Params) {
			t.Fatalf("%s: %d args, want %d", q.Name, len(it.Args), len(q.Params))
		}
		for i, a := range it.Args {
			v, ok := a.(int64)
			if !ok || v < q.Params[i].Min || v > q.Params[i].Max {
				t.Fatalf("%s arg %d = %v, want int64 in [%d, %d]", q.Name, i, a, q.Params[i].Min, q.Params[i].Max)
			}
			if q.Name == "read" {
				seenMin, seenMax = seenMin || v <= 10, seenMax || v >= 49990
			}
		}
	}
	if !seenMin || !seenMax {
		t.Fatalf("uniform_int does not reach both ends of [1, 50000]: low %v high %v", seenMin, seenMax)
	}
	empty := NewSchedule(Config{Seed: 1, Mix: []Query{{Name: "q", SQL: "SELECT 1", Weight: 100}}})
	if it := empty.Next(); it.Query != 0 || len(it.Args) != 0 {
		t.Fatalf("no params: %+v", it)
	}
}

var pinned42 = []Item{{Query: 0, Args: []any{int64(1259)}}, {Query: 0, Args: []any{int64(10526)}}, {Query: 1, Args: []any{int64(7), int64(9030673590024140205)}}}
