// Package render turns a Change Proof into a pull request comment (Markdown)
// and into SARIF 2.1.0. Rendering never changes or recomputes the verdict:
// the color shown is the proof's verdict field, which proof.Evaluate checks.
package render

import (
	"fmt"
	"math/big"
	"regexp"
	"strconv"
	"strings"

	"github.com/pgairlock/pgairlock/pkg/proof"
)

// Concern is one line explaining why an invariant is broken or at risk,
// with the measured value next to the budget where there is one.
type Concern struct {
	InvariantID string
	Broken      bool // false: at risk (unobserved, lower bound within budget, probe error)
	Text        string
	Evidence    []string
}

// budgetLabel turns "write_stall_budget" into "write stall".
func budgetLabel(kind string) string {
	return strings.ReplaceAll(strings.TrimSuffix(kind, "_budget"), "_", " ")
}

// applicable mirrors proof.checkBudget: an empty invariant subject matches observations on any table.
func applicable(kind, subject string, o proof.Observation) bool {
	if subject != "" && o.Subject != subject {
		return false
	}
	switch kind {
	case "read_stall_budget":
		return o.Type == "probe_stall_ms" && o.Probe == proof.ProbeRead
	case "write_stall_budget":
		return o.Type == "probe_stall_ms" && o.Probe == proof.ProbeWrite
	default:
		return strings.HasSuffix(o.Type, "_ms")
	}
}

var jsonNumber = regexp.MustCompile(`^-?(0|[1-9][0-9]*)(\.[0-9]+)?([eE]([+-]?[0-9]+))?$`)

// maxExponent bounds the decimal exponent rendered exactly, so a literal such as
// 1e999999999 cannot make big.Rat allocate without limit. Larger values are shown as written.
const maxExponent = 400

// ratOf parses a JSON number literal exactly; ok is false for non-numbers and huge exponents.
func ratOf(n proof.Number) (*big.Rat, bool) {
	m := jsonNumber.FindStringSubmatch(string(n))
	if m == nil {
		return nil, false
	}
	if m[4] != "" {
		e, err := strconv.Atoi(m[4])
		if err != nil || e > maxExponent || e < -maxExponent {
			return nil, false
		}
	}
	r, ok := new(big.Rat).SetString(string(n))
	return r, ok
}

func rat(n *proof.Number) (*big.Rat, bool) {
	if n == nil {
		return nil, false
	}
	return ratOf(*n)
}

// Concerns lists broken and at-risk required invariants in proof order.
func Concerns(p proof.Proof) []Concern {
	obs := map[string]proof.Observation{}
	for _, o := range p.Observations {
		obs[o.ID] = o
	}
	why := brokenReasons(p)
	var out []Concern
	for _, inv := range p.Invariants {
		if !inv.Required {
			continue
		}
		kind, subject := proof.SplitInvariantID(inv.ID)
		var lines []Concern
		if lockStall(p, kind) && inv.BudgetMS != nil {
			lines = lockConcerns(inv, kind, subject, obs)
		} else if inv.BudgetMS != nil && strings.HasSuffix(kind, "_budget") {
			budget := big.NewRat(*inv.BudgetMS, 1)
			for _, id := range inv.Evidence {
				o, ok := obs[id]
				if !ok || !applicable(kind, subject, o) {
					continue
				}
				if o.Error != "" {
					probe := string(o.Probe)
					if probe == "" {
						probe = "probe"
					} else {
						probe += " probe"
					}
					lines = append(lines, Concern{inv.ID, false, fmt.Sprintf("%s error: %s (%s)", probe, o.Error, o.ID), []string{o.ID}})
					continue
				}
				v, ok := rat(o.Value)
				if !ok {
					continue
				}
				over := v.Cmp(budget) > 0
				if !over && !o.LowerBound && inv.Status == proof.StatusHeld {
					continue
				}
				prefix := ""
				if o.LowerBound {
					prefix = "≥ "
				}
				text := fmt.Sprintf("%s %s%s ms vs budget %s ms (%s)", budgetLabel(kind), prefix, formatNumber(*o.Value), formatNumber(proof.Number(fmt.Sprint(*inv.BudgetMS))), o.ID)
				lines = append(lines, Concern{inv.ID, over, text, []string{o.ID}})
			}
		}
		switch {
		case len(lines) > 0:
			if inv.Status == proof.StatusBroken {
				for i := range lines {
					lines[i].Broken = true
				}
			}
			out = append(out, lines...)
		case inv.Status == proof.StatusBroken && len(why[inv.ID]) > 0:
			// The verdict's own reason says what broke and, for a source fact, the fix.
			out = append(out, Concern{inv.ID, true, inv.ID + " broken: " + strings.Join(why[inv.ID], "; "), inv.Evidence})
		case inv.Status == proof.StatusBroken:
			out = append(out, Concern{inv.ID, true, fmt.Sprintf("%s broken (%s)", inv.ID, joinIDs(inv.Evidence)), inv.Evidence})
		case inv.Status == proof.StatusUnobserved:
			out = append(out, Concern{inv.ID, false, fmt.Sprintf("%s unobserved (%s)", inv.ID, joinIDs(inv.Evidence)), inv.Evidence})
		}
	}
	return out
}

// measuredCell lists every measured value an invariant's budget is compared to, held or not,
// as "[≥ ]<n> ms (<observation>)": the cited observations of the invariant's probe and subject.
// Failed probes are left out (Concerns lists them); "—" when there is no budget or no value.
func measuredCell(inv proof.Invariant, obs map[string]proof.Observation) string {
	kind, subject := proof.SplitInvariantID(inv.ID)
	if inv.BudgetMS == nil || !strings.HasSuffix(kind, "_budget") {
		return "—"
	}
	var cells []string
	for _, id := range inv.Evidence {
		o, ok := obs[id]
		if !ok || !applicable(kind, subject, o) || o.Error != "" {
			continue
		}
		if _, ok := rat(o.Value); !ok {
			continue
		}
		prefix := ""
		if o.LowerBound {
			prefix = "≥ "
		}
		cells = append(cells, fmt.Sprintf("%s%s ms (%s)", prefix, formatNumber(*o.Value), o.ID))
	}
	if len(cells) == 0 {
		return "—"
	}
	return strings.Join(cells, ", ")
}

func joinIDs(ids []string) string {
	if len(ids) == 0 {
		return "no evidence"
	}
	return strings.Join(ids, ", ")
}

// formatNumber groups the integer part of a JSON number literal by thousands: 1580 → 1,580.
func formatNumber(n proof.Number) string {
	s := string(n)
	if strings.ContainsAny(s, "eE") {
		r, ok := ratOf(n)
		if !ok {
			return s // not expanded: shown exactly as written
		}
		s = r.FloatString(3)
		if strings.Contains(s, ".") {
			s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
		}
	}
	sign := ""
	if strings.HasPrefix(s, "-") {
		sign, s = "-", s[1:]
	}
	intPart, frac, hasFrac := strings.Cut(s, ".")
	var b strings.Builder
	for i, c := range intPart {
		if i > 0 && (len(intPart)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	if hasFrac {
		return sign + b.String() + "." + frac
	}
	return sign + b.String()
}

// ShortSHA shortens "sha256:<hex>" to its first 12 hex digits.
func ShortSHA(s string) string {
	hex := strings.TrimPrefix(s, "sha256:")
	if len(hex) > 12 {
		hex = hex[:12]
	}
	return "sha256:" + hex
}

// brokenReasons maps a broken source invariant of a v2 proof (a fact the tool's
// runner breaks, which no budget measures) to the details of its red reasons
// in proof.Evaluate. Other invariants keep their measured concerns.
func brokenReasons(p proof.Proof) map[string][]string {
	if p.Change.Source == nil {
		return nil
	}
	out := map[string][]string{}
	_, reasons := proof.Evaluate(p)
	for _, inv := range p.Invariants {
		kind, _ := proof.SplitInvariantID(inv.ID)
		if inv.Status != proof.StatusBroken || !sourceKind(kind) {
			continue
		}
		prefix := "required invariant " + inv.ID + " broken: "
		for _, r := range reasons {
			if d, ok := strings.CutPrefix(r, prefix); ok {
				out[inv.ID] = append(out[inv.ID], d)
			}
		}
	}
	return out
}

// sourceKind reports an invariant kind that covers a source fact.
func sourceKind(kind string) bool {
	return kind == proof.InvToolRunnerCompletes || kind == proof.InvSourceUnreproduced || kind == proof.InvSourceDeclared
}
