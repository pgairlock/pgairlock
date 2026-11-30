package workload

import "math/rand/v2"

// Item is one scheduled query of a replay: the index of its template in
// Config.Mix and its bind parameters (int64, in declared order).
type Item struct {
	Query int
	Args  []any
}

// Schedule yields a workload's query sequence. It is a pure function of the
// config: the same seed and mix give the same sequence of templates and
// parameters, independent of timing (the replay's clock only decides when
// each item is due). It uses PCG from math/rand/v2, whose output is fixed
// by its specification.
type Schedule struct {
	mix []Query
	cum []int // cumulative weights
	rng *rand.Rand
}

// pcgStream separates this generator from any other use of the same seed.
const pcgStream = 0x7067_6169_726c_6f63 // "pgairloc"

// NewSchedule starts the sequence of c (a Config from Load: weights total 100).
func NewSchedule(c Config) *Schedule {
	s := &Schedule{mix: c.Mix, rng: rand.New(rand.NewPCG(uint64(c.Seed), pcgStream))}
	total := 0
	for _, q := range c.Mix {
		total += q.Weight
		s.cum = append(s.cum, total)
	}
	return s
}

// Next returns the next item: a template chosen by weight, then its
// parameters from their uniform_int generators.
func (s *Schedule) Next() Item {
	r := s.rng.IntN(s.cum[len(s.cum)-1])
	q := 0
	for r >= s.cum[q] {
		q++
	}
	it := Item{Query: q, Args: make([]any, 0, len(s.mix[q].Params))}
	for _, p := range s.mix[q].Params {
		// Max−Min+1 fits in a uint64 for every nonnegative range Load accepts.
		it.Args = append(it.Args, p.Min+int64(s.rng.Uint64N(uint64(p.Max-p.Min)+1)))
	}
	return it
}
