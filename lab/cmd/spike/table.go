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

var probeCols = []string{"read:customer_interactions", "write:customer_interactions", "read:customers", "write:customers"}

// markdown renders one row per scenario: median / max over its runs.
func markdown(rep Report) string {
	var b strings.Builder
	fmt.Fprintf(&b, "\nPostgres %s, template %s (~%d rows in customer_interactions), probe interval %.0f ms, %s\n\n",
		rep.ServerVersion, rep.Template, rep.Rows, rep.IntervalMs, "values are median / max over runs, in ms")
	b.WriteString("| Scenario | Runs | DDL result | DDL ms | Read stall CI | Write stall CI | Read stall C | Write stall C | Clone ms | Wall ms | Gaps | Probe errors |\n")
	b.WriteString("|---|---|---|---|---|---|---|---|---|---|---|---|\n")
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
		gaps, errs := 0, 0
		perProbe := map[string][]float64{}
		for _, r := range rs {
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
			ddl, cl, wall = append(ddl, total), append(cl, r.CloneMs), append(wall, r.WallMs)
			for _, p := range r.Probes {
				perProbe[p.Probe] = append(perProbe[p.Probe], p.MaxStallMs)
				gaps += p.Gaps
				errs += p.Errors
			}
		}
		var resParts []string
		for k, v := range results {
			resParts = append(resParts, fmt.Sprintf("%s ×%d", k, v))
		}
		slices.Sort(resParts)
		cell := func(xs []float64) string {
			m, x := medMax(xs)
			return fmt.Sprintf("%.0f / %.0f", m, x)
		}
		fmt.Fprintf(&b, "| %s %s | %d | %s | %s |", sc.ID, sc.Title, len(rs), strings.Join(resParts, ", "), cell(ddl))
		for _, p := range probeCols {
			fmt.Fprintf(&b, " %s |", cell(perProbe[p]))
		}
		fmt.Fprintf(&b, " %s | %s | %d | %d |\n", cell(cl), cell(wall), gaps, errs)
	}
	b.WriteString("\nCI = customer_interactions, C = customers. Stall = max single probe duration in a run.\n")
	return b.String()
}
