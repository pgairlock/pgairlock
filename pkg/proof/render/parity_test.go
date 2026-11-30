package render

// Cross-surface parity (issue #21): the Markdown comment, the SARIF log and the console
// must never disagree about a proof's verdict, invariant statuses or measured numbers.
// Each example proof has ONE expected summary in parity/summary-<verdict>.json. This file
// checks the Markdown and SARIF renders against it; web/src/routes/parity.test.tsx checks
// the rendered console against the same files.
//
// Rules for every surface:
//   - verdict, invariant list (status, budget) and attack list (status) match exactly;
//     SARIF carries the verdict in runs[0].properties.verdict and only what broke as
//     results: its proof results name exactly the broken invariants and the attacks that
//     broke, and it has results if and only if the verdict is red;
//   - every measured stall a surface shows ("<label> [≥ ]<n> ms vs budget <m> ms" in the
//     concerns and verdict reasons, or the Measured column of the invariants table) matches a
//     summary entry. Every entry is shown, held invariants included, so a reviewer sees the
//     margin and not only failures: Markdown shows every entry; the console shows, per
//     invariant, the largest entry (the observations of that invariant's probe and subject);
//     SARIF carries only what broke, so it must show every entry of a broken invariant.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/pgairlock/pgairlock/pkg/proof"
)

type parityInvariant struct {
	ID       string `json:"id"`
	Status   string `json:"status"`
	BudgetMS *int64 `json:"budget_ms"`
}

type parityAttack struct {
	ID     string `json:"id"`
	Status string `json:"status"`
}

type parityMeasure struct {
	Invariant   string  `json:"invariant"`
	Observation string  `json:"observation"`
	Label       string  `json:"label"`
	Value       float64 `json:"value"`
	LowerBound  bool    `json:"lower_bound"`
	BudgetMS    int64   `json:"budget_ms"`
}

type paritySummary struct {
	Proof       string            `json:"proof"`
	Verdict     string            `json:"verdict"`
	Invariants  []parityInvariant `json:"invariants"`
	Attacks     []parityAttack    `json:"attacks"`
	Measured    []parityMeasure   `json:"measured"`
	ProbeErrors []string          `json:"probe_errors"`
}

func loadSummary(t *testing.T, verdict string) paritySummary {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("parity", "summary-"+verdict+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var s paritySummary
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&s); err != nil {
		t.Fatalf("parity/summary-%s.json: %v", verdict, err)
	}
	return s
}

// mismatch reports one field that differs between a surface and the expected summary.
func mismatch(t *testing.T, surface, proofName, field string, got, want any) {
	t.Helper()
	t.Errorf("%s surface disagrees with parity/summary for %s: field %s: got %v, want %v", surface, proofName, field, got, want)
}

func budgetString(b *int64) string {
	if b == nil {
		return "none"
	}
	return strconv.FormatInt(*b, 10)
}

func invariantList(invs []parityInvariant) []string {
	out := make([]string, len(invs))
	for i, inv := range invs {
		out[i] = inv.ID + "=" + inv.Status + "/budget:" + budgetString(inv.BudgetMS)
	}
	return out
}

func attackList(as []parityAttack) []string {
	out := make([]string, len(as))
	for i, a := range as {
		out[i] = a.ID + "=" + a.Status
	}
	return out
}

func parseNum(t *testing.T, s string) float64 {
	t.Helper()
	f, err := strconv.ParseFloat(strings.ReplaceAll(s, ",", ""), 64)
	if err != nil {
		t.Fatalf("not a number %q: %v", s, err)
	}
	return f
}

// shownMeasure is one "<label> [≥ ]<n> ms vs budget <m> ms" a surface shows.
// Invariant or Observation is empty when the surface does not name it next to the number.
type shownMeasure struct {
	Invariant, Observation, Label string
	Value                         float64
	LowerBound                    bool
	BudgetMS                      int64
}

func (m shownMeasure) String() string {
	lb := ""
	if m.LowerBound {
		lb = "≥ "
	}
	return fmt.Sprintf("%s %s%g ms vs budget %d ms (invariant %q, observation %q)", m.Label, lb, m.Value, m.BudgetMS, m.Invariant, m.Observation)
}

func (m shownMeasure) matches(e parityMeasure) bool {
	return (m.Invariant == "" || m.Invariant == e.Invariant) && (m.Observation == "" || m.Observation == e.Observation) &&
		m.Label == e.Label && m.Value == e.Value && m.LowerBound == e.LowerBound && m.BudgetMS == e.BudgetMS
}

// checkMeasured applies the measured-number rule; mustShow says which entries the surface must show.
func checkMeasured(t *testing.T, surface string, s paritySummary, shown []shownMeasure, mustShow func(parityMeasure) bool) {
	t.Helper()
	for _, m := range shown {
		if !slices.ContainsFunc(s.Measured, m.matches) {
			mismatch(t, surface, s.Proof, "measured", m.String(), "an entry of summary.measured")
		}
	}
	for _, e := range s.Measured {
		if !mustShow(e) {
			continue
		}
		if !slices.ContainsFunc(shown, func(m shownMeasure) bool { return m.matches(e) }) {
			mismatch(t, surface, s.Proof, "measured["+e.Observation+"]", "not shown", shownMeasure{e.Invariant, e.Observation, e.Label, e.Value, e.LowerBound, e.BudgetMS}.String())
		}
	}
}

func statusOf(s paritySummary, invariant string) string {
	for _, inv := range s.Invariants {
		if inv.ID == invariant {
			return inv.Status
		}
	}
	return ""
}

var (
	mdVerdict   = regexp.MustCompile(`(?m)^### pgairlock \S+: (RED|AMBER|GREEN|UNKNOWN)\b`)
	mdInvariant = regexp.MustCompile("(?m)^\\| (HELD|BROKEN|UNOBSERVED) \\| `+ (\\S+) `+(?: \\(optional\\))? \\| (—|[0-9,]+ ms) \\| (—|[^|]+?) \\| ")
	// mdMeasuredCell is one "[≥ ]<n> ms (<observation>)" of the invariants table's Measured column.
	mdMeasuredCell = regexp.MustCompile(`^(≥ )?([0-9][0-9,.]*) ms \((O-[^)\s]+)\)$`)
	mdAttack       = regexp.MustCompile(`(?m)^- \*\*(.+?)\*\* \((?:catalog|adversary)\): (HELD|BROKE|INCONCLUSIVE), checks `)
	mdProbeErr     = regexp.MustCompile(`(?m)^- (?:\S+ )?probe error: .* \((O-[^)\s]+)\)$`)
	// measured is "<label> [≥ ]<n> ms vs budget <m> ms (<observation>)", as Concerns writes it.
	measured = regexp.MustCompile(`([a-z][a-z ]*?) (≥ )?([0-9][0-9,.]*) ms vs budget ([0-9][0-9,]*) ms \((O-[^)\s]+)\)`)
)

// markdownSection returns the bullet lines of a "**Title**" section of the comment.
func markdownSection(md, title string) string {
	_, rest, ok := strings.Cut(md, "\n**"+title+"**\n")
	if !ok {
		return ""
	}
	end := strings.Index(rest, "\n\n")
	if end < 0 {
		return rest
	}
	return rest[:end]
}

func TestParityMarkdown(t *testing.T) {
	for _, v := range []string{"red", "amber", "green"} {
		t.Run(v, func(t *testing.T) {
			s := loadSummary(t, v)
			md := Markdown(loadExample(t, v))
			const surface = "markdown"

			if m := mdVerdict.FindStringSubmatch(md); m == nil {
				mismatch(t, surface, s.Proof, "verdict", "no verdict headline", s.Verdict)
			} else if got := strings.ToLower(m[1]); got != s.Verdict {
				mismatch(t, surface, s.Proof, "verdict", got, s.Verdict)
			}

			var invs []parityInvariant
			var shown []shownMeasure
			for _, m := range mdInvariant.FindAllStringSubmatch(md, -1) {
				inv := parityInvariant{ID: m[2], Status: strings.ToLower(m[1])}
				if m[3] != "—" {
					b := int64(parseNum(t, strings.TrimSuffix(m[3], " ms")))
					inv.BudgetMS = &b
				}
				invs = append(invs, inv)
				if m[4] == "—" {
					continue
				}
				if inv.BudgetMS == nil {
					mismatch(t, surface, s.Proof, "invariants["+inv.ID+"].measured", m[4], "— (no budget)")
					continue
				}
				kind, _ := proof.SplitInvariantID(inv.ID)
				for _, cell := range strings.Split(m[4], ", ") {
					c := mdMeasuredCell.FindStringSubmatch(cell)
					if c == nil {
						mismatch(t, surface, s.Proof, "invariants["+inv.ID+"].measured", cell, "[≥ ]<n> ms (<observation>)")
						continue
					}
					shown = append(shown, shownMeasure{Invariant: inv.ID, Observation: c[3], Label: budgetLabel(kind), Value: parseNum(t, c[2]), LowerBound: c[1] != "", BudgetMS: *inv.BudgetMS})
				}
			}
			if got, want := invariantList(invs), invariantList(s.Invariants); !slices.Equal(got, want) {
				mismatch(t, surface, s.Proof, "invariants", got, want)
			}

			var atks []parityAttack
			for _, m := range mdAttack.FindAllStringSubmatch(md, -1) {
				atks = append(atks, parityAttack{ID: m[1], Status: strings.ToLower(m[2])})
			}
			if got, want := attackList(atks), attackList(s.Attacks); !slices.Equal(got, want) {
				mismatch(t, surface, s.Proof, "attacks", got, want)
			}

			concerns := markdownSection(md, "Broken") + "\n" + markdownSection(md, "At risk")
			for _, m := range measured.FindAllStringSubmatch(concerns, -1) {
				shown = append(shown, shownMeasure{Observation: m[5], Label: m[1], Value: parseNum(t, m[3]), LowerBound: m[2] != "", BudgetMS: int64(parseNum(t, m[4]))})
			}
			checkMeasured(t, surface, s, shown, func(parityMeasure) bool { return true })

			var errs []string
			for _, m := range mdProbeErr.FindAllStringSubmatch(concerns, -1) {
				errs = append(errs, m[1])
			}
			if !slices.Equal(errs, s.ProbeErrors) && !(len(errs) == 0 && len(s.ProbeErrors) == 0) {
				mismatch(t, surface, s.Proof, "probe_errors", errs, s.ProbeErrors)
			}
		})
	}
}

var (
	sarifBroken = regexp.MustCompile(`^(\S+) broken: `)
	sarifBroke  = regexp.MustCompile(`^((?:ATK|ADV)-\S+) broke (\S+): `)
)

func TestParitySARIF(t *testing.T) {
	for _, v := range []string{"red", "amber", "green"} {
		t.Run(v, func(t *testing.T) {
			s := loadSummary(t, v)
			p := loadExample(t, v)
			out, err := SARIF(SARIFInput{Verdict: p.Verdict, Findings: ProofFindings(p, exampleLines(p))})
			if err != nil {
				t.Fatal(err)
			}
			var log struct {
				Runs []struct {
					Properties struct {
						Verdict string `json:"verdict"`
					} `json:"properties"`
					Results []struct {
						RuleID  string `json:"ruleId"`
						Message struct {
							Text string `json:"text"`
						} `json:"message"`
					} `json:"results"`
				} `json:"runs"`
			}
			if err := json.Unmarshal(out, &log); err != nil || len(log.Runs) != 1 {
				t.Fatalf("SARIF log does not parse into one run: %v", err)
			}
			const surface = "sarif"
			results := log.Runs[0].Results

			// Amber and green both have zero results, so the verdict must be stated explicitly.
			if got := log.Runs[0].Properties.Verdict; got != s.Verdict {
				mismatch(t, surface, s.Proof, "verdict (runs[0].properties.verdict)", got, s.Verdict)
			}
			// Results exist if and only if something broke.
			if got, want := len(results) > 0, s.Verdict == "red"; got != want {
				mismatch(t, surface, s.Proof, "verdict (results present iff red)", fmt.Sprintf("%d results", len(results)), s.Verdict)
			}

			var broken, broke []string
			var shown []shownMeasure
			for _, r := range results {
				msg := r.Message.Text
				switch {
				case sarifBroke.MatchString(msg):
					broke = append(broke, sarifBroke.FindStringSubmatch(msg)[1]+"=broke")
				case sarifBroken.MatchString(msg):
					inv := sarifBroken.FindStringSubmatch(msg)[1]
					broken = append(broken, inv+"=broken")
					for _, m := range measured.FindAllStringSubmatch(msg, -1) {
						shown = append(shown, shownMeasure{Invariant: inv, Observation: m[5], Label: m[1], Value: parseNum(t, m[3]), LowerBound: m[2] != "", BudgetMS: int64(parseNum(t, m[4]))})
					}
				default:
					mismatch(t, surface, s.Proof, "results["+r.RuleID+"].message", msg, "an invariant or attack result")
				}
			}
			var wantBroken, wantBroke []string
			for _, inv := range s.Invariants {
				if inv.Status == "broken" {
					wantBroken = append(wantBroken, inv.ID+"=broken")
				}
			}
			for _, a := range s.Attacks {
				if a.Status == "broke" {
					wantBroke = append(wantBroke, a.ID+"=broke")
				}
			}
			if !slices.Equal(broken, wantBroken) {
				mismatch(t, surface, s.Proof, "invariants (broken)", broken, wantBroken)
			}
			if !slices.Equal(broke, wantBroke) {
				mismatch(t, surface, s.Proof, "attacks (broke)", broke, wantBroke)
			}
			checkMeasured(t, surface, s, shown, func(e parityMeasure) bool { return statusOf(s, e.Invariant) == "broken" })
		})
	}
}

// TestParitySummaryMatchesProof keeps the summaries honest: they restate the proof's own fields.
func TestParitySummaryMatchesProof(t *testing.T) {
	for _, v := range []string{"red", "amber", "green"} {
		t.Run(v, func(t *testing.T) {
			s := loadSummary(t, v)
			p := loadExample(t, v)
			const surface = "proof JSON"
			if s.Proof != "proof-"+v+".json" {
				mismatch(t, surface, s.Proof, "proof", s.Proof, "proof-"+v+".json")
			}
			if string(p.Verdict) != s.Verdict {
				mismatch(t, surface, s.Proof, "verdict", p.Verdict, s.Verdict)
			}
			var invs []parityInvariant
			for _, inv := range p.Invariants {
				invs = append(invs, parityInvariant{ID: inv.ID, Status: string(inv.Status), BudgetMS: inv.BudgetMS})
			}
			if got, want := invariantList(invs), invariantList(s.Invariants); !slices.Equal(got, want) {
				mismatch(t, surface, s.Proof, "invariants", got, want)
			}
			var atks []parityAttack
			for _, a := range p.Attacks {
				atks = append(atks, parityAttack{ID: a.ID, Status: string(a.Status)})
			}
			if got, want := attackList(atks), attackList(s.Attacks); !slices.Equal(got, want) {
				mismatch(t, surface, s.Proof, "attacks", got, want)
			}
			obs := map[string]proof.Observation{}
			for _, o := range p.Observations {
				obs[o.ID] = o
			}
			for _, e := range s.Measured {
				o, ok := obs[e.Observation]
				if !ok || o.Value == nil {
					mismatch(t, surface, s.Proof, "measured["+e.Observation+"]", "no such observation with a value", e.Value)
					continue
				}
				if got := parseNum(t, string(*o.Value)); got != e.Value || o.LowerBound != e.LowerBound {
					mismatch(t, surface, s.Proof, "measured["+e.Observation+"]", fmt.Sprintf("%g lower_bound=%v", got, o.LowerBound), fmt.Sprintf("%g lower_bound=%v", e.Value, e.LowerBound))
				}
			}
			var errs []string
			for _, o := range p.Observations {
				if o.Error != "" {
					errs = append(errs, o.ID)
				}
			}
			if !slices.Equal(errs, s.ProbeErrors) && !(len(errs) == 0 && len(s.ProbeErrors) == 0) {
				mismatch(t, surface, s.Proof, "probe_errors", errs, s.ProbeErrors)
			}
		})
	}
}
