package main

import (
	"fmt"
	"slices"
	"strings"
)

// medMax returns the median and the max of xs (median of an even count is the mean of the middle two).
func medMax(xs []float64) (float64, float64) {
	if len(xs) == 0 {
		return 0, 0
	}
	s := slices.Clone(xs)
	slices.Sort(s)
	n := len(s)
	med := s[n/2]
	if n%2 == 0 {
		med = (s[n/2-1] + s[n/2]) / 2
	}
	return med, s[n-1]
}

// value is one measured number; lb marks a lower bound (statement_timeout hit).
type value struct {
	v  float64
	lb bool
}

// medMaxLB is medMax for values that may be lower bounds. A median or max
// derived from a lower bound is itself a lower bound.
func medMaxLB(xs []value) (med, mx value) {
	s := slices.Clone(xs)
	slices.SortFunc(s, func(a, b value) int {
		switch {
		case a.v < b.v:
			return -1
		case a.v > b.v:
			return 1
		}
		return 0
	})
	n := len(s)
	med = s[n/2]
	if n%2 == 0 {
		med = value{(s[n/2-1].v + s[n/2].v) / 2, false}
	}
	mx = s[n-1]
	// Censoring is conservative: a lower bound's true value may be anywhere
	// above it. Any lower bound can raise the max; one at or below the
	// (upper) median position can raise the median.
	for i, x := range s {
		if !x.lb {
			continue
		}
		mx.lb = true
		if i <= n/2 {
			med.lb = true
		}
	}
	return med, mx
}

func (v value) String() string {
	if v.lb {
		return fmt.Sprintf("≥ %.0f", v.v)
	}
	return fmt.Sprintf("%.0f", v.v)
}

var probeCols = []string{"read:customer_interactions", "write:customer_interactions", "read:customers", "write:customers"}

// probeCell renders median / max over the runs that measured the probe.
// No measurement is "n/a" (never 0 ms); fewer runs than total is marked.
func probeCell(xs []value, total int) string {
	if len(xs) == 0 {
		return "n/a"
	}
	m, x := medMaxLB(xs)
	s := m.String() + " / " + x.String()
	if len(xs) < total {
		s += fmt.Sprintf(" (%d/%d runs)", len(xs), total)
	}
	return s
}

// markdown renders one row per scenario: median / max over its runs.
func markdown(rep Report) string {
	var b strings.Builder
	fmt.Fprintf(&b, "\nPostgres %s, template %s (~%d rows in customer_interactions), probe interval %.0f ms, %s\n\n",
		rep.ServerVersion, rep.Template, rep.Rows, rep.IntervalMs, "values are median / max over runs, in ms")
	b.WriteString("| Scenario | Runs | Complete | DDL result | DDL ms | Read stall CI | Write stall CI | Read stall C | Write stall C | Clone ms | Wall ms | Gaps | Probe errors |\n")
	b.WriteString("|---|---|---|---|---|---|---|---|---|---|---|---|---|\n")
	var issues []string
	for _, sc := range scenarios {
		var rs []RunResult
		for _, r := range rep.Runs {
			if r.Scenario == sc.ID {
				rs = append(rs, r)
			}
		}
		if len(rs) == 0 {
			continue
		}
		results := map[string]int{}
		var ddl, cl, wall []float64
		gaps, errs, complete := 0, 0, 0
		perProbe := map[string][]value{}
		for _, r := range rs {
			if r.Complete {
				complete++
			} else {
				issues = append(issues, fmt.Sprintf("- %s run %d: %s", r.Scenario, r.Run, strings.Join(r.Issues, "; ")))
			}
			res := "ok"
			if r.Error != "" {
				res = "run error"
			}
			var total float64
			for _, s := range r.Steps {
				if strings.HasPrefix(s.SQL, "SET ") {
					continue
				}
				total += s.DurationMs
				if s.Error != "" {
					res = s.SQLState
				}
			}
			results[res]++
			for _, p := range r.Probes {
				gaps += p.Gaps
				errs += p.Errors
			}
			if !r.Complete {
				continue // numbers come from complete runs only; incomplete runs are listed below the table
			}
			if len(r.Steps) > 0 {
				ddl = append(ddl, total)
			}
			if r.CloneMs > 0 {
				cl = append(cl, r.CloneMs)
			}
			if r.WallMs > 0 {
				wall = append(wall, r.WallMs)
			}
			for _, p := range r.Probes {
				if p.Samples == 0 {
					continue // no measurement: rendered as n/a, never as 0 ms
				}
				perProbe[p.Probe] = append(perProbe[p.Probe], value{p.MaxStallMs, p.LowerBound})
			}
		}
		var resParts []string
		for k, v := range results {
			resParts = append(resParts, fmt.Sprintf("%s ×%d", k, v))
		}
		slices.Sort(resParts)
		plain := func(xs []float64) string {
			if len(xs) == 0 {
				return "n/a"
			}
			m, x := medMax(xs)
			return fmt.Sprintf("%.0f / %.0f", m, x)
		}
		fmt.Fprintf(&b, "| %s %s | %d | %d/%d | %s | %s |", sc.ID, sc.Title, len(rs), complete, len(rs), strings.Join(resParts, ", "), plain(ddl))
		for _, p := range probeCols {
			fmt.Fprintf(&b, " %s |", probeCell(perProbe[p], len(rs)))
		}
		fmt.Fprintf(&b, " %s | %s | %d | %d |\n", plain(cl), plain(wall), gaps, errs)
	}
	b.WriteString("\nCI = customer_interactions, C = customers. Stall = max single probe duration in a run; \"≥\" = statement_timeout hit (lower bound); n/a = not measured.\n")
	if len(issues) > 0 {
		b.WriteString("\nIncomplete runs (not usable as complete evidence):\n")
		b.WriteString(strings.Join(issues, "\n") + "\n")
	}
	return b.String()
}
