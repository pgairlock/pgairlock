package render

import (
	"fmt"
	"sort"
	"strings"

	"github.com/pgairlock/pgairlock/pkg/proof"
)

// Marker is the hidden first line of every PR comment, used to find and update the comment.
const Marker = "<!-- pgairlock-proof -->"

var verdictHeadline = map[proof.Verdict]string{
	proof.VerdictRed:   "RED: do not approve",
	proof.VerdictAmber: "AMBER: incomplete evidence",
	proof.VerdictGreen: "GREEN: evidence holds",
}

// mdEscaper neutralizes Markdown and HTML in untrusted text: links, images, emphasis,
// headings, tables, raw HTML and @mentions render as plain characters.
var mdEscaper = strings.NewReplacer(
	`\`, `\\`, "`", "\\`", "*", `\*`, "_", `\_`, "[", `\[`, "]", `\]`,
	"#", `\#`, "|", `\|`, "!", `\!`, "~", `\~`, ">", "&gt;", "<", "&lt;", "&", "&amp;", "@", "&#64;", "://", ":&#47;&#47;",
	"\r\n", " ", "\n", " ", "\r", " ",
)

// Text neutralizes invisible controls, escapes untrusted text for Markdown,
// and keeps it on one line. Reports may contain notes not sanitized upstream.
func Text(s string) string {
	clean := displayText(s)
	return mdEscaper.Replace(clean)
}

// code renders untrusted text as an inline code span. Backticks cannot close the span
// because the fence is longer than any backtick run inside; @ cannot mention inside code.
func code(s string) string {
	s = displayText(s)
	s = strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ", "|", "\\|").Replace(s)
	fence := "`"
	for strings.Contains(s, fence) {
		fence += "`"
	}
	return fence + " " + s + " " + fence
}

func evidence(ids []string) string {
	if len(ids) == 0 {
		return ""
	}
	return " (" + strings.Join(ids, ", ") + ")"
}

// Markdown renders the proof as a pull request comment.
func Markdown(p proof.Proof) string {
	var b strings.Builder
	w := func(format string, a ...any) { fmt.Fprintf(&b, format, a...) }

	w("%s\n", Marker)
	head, ok := verdictHeadline[p.Verdict]
	if !ok {
		head = "UNKNOWN verdict: treat as not approved"
	}
	w("### pgairlock %s: %s\n\n", Text(p.Change.ID), head)
	w("_%s_\n\n", proof.Label)
	if p.Evaluation == proof.EvalLockWaitV1 {
		w("_Stall budgets judge the longest heavyweight-lock wait of a probe (%s); total latency is shown, not budgeted._\n\n", Text(proof.EvalLockWaitV1))
	}

	concerns := Concerns(p)
	var broken, risk []Concern
	for _, c := range concerns {
		if c.Broken {
			broken = append(broken, c)
		} else {
			risk = append(risk, c)
		}
	}
	for _, t := range p.Trials {
		if !t.MigrationCompleted {
			msg := fmt.Sprintf("migration did not complete in the %s trial", t.Kind)
			if t.MigrationError != "" {
				msg += ": " + t.MigrationError
			}
			broken = append(broken, Concern{Text: msg})
		}
	}
	if len(broken) > 0 {
		w("**Broken**\n")
		for _, c := range broken {
			w("- %s\n", Text(c.Text))
		}
		w("\n")
	}
	if len(risk) > 0 {
		w("**At risk**\n")
		for _, c := range risk {
			w("- %s\n", Text(c.Text))
		}
		w("\n")
	}

	w("**Plan**\n\n| # | File | Operation | Lock | Statement |\n|---|---|---|---|---|\n")
	for _, st := range p.Change.Statements {
		w("| %d | %s | %s | %s | %s |\n", st.N, code(st.File), code(st.Operation), Text(st.Lock), code(st.SQL))
	}
	w("\n")

	if len(p.Invariants) > 0 {
		obs := map[string]proof.Observation{}
		for _, o := range p.Observations {
			obs[o.ID] = o
		}
		w("**Invariants**\n\n| Status | Invariant | Budget | Measured | Evidence |\n|---|---|---|---|---|\n")
		for _, inv := range p.Invariants {
			budget := "—"
			if inv.BudgetMS != nil {
				budget = formatNumber(proof.Number(fmt.Sprint(*inv.BudgetMS))) + " ms"
			}
			req := ""
			if !inv.Required {
				req = " (optional)"
			}
			w("| %s | %s%s | %s | %s | %s |\n", strings.ToUpper(string(inv.Status)), code(inv.ID), req, budget, measuredFor(p, inv, obs), strings.Join(inv.Evidence, ", "))
		}
		w("\n")
	}

	if len(p.Attacks) > 0 {
		w("**Attacks**\n\n")
		for _, a := range p.Attacks {
			w("- **%s** (%s): %s, checks %s%s\n", Text(a.ID), a.Origin, strings.ToUpper(string(a.Status)), code(a.Invariant), evidence(a.Evidence))
			if parts, ok := SplitReport(a.Report); ok {
				w("  - Tried: %s\n  - Expected: %s\n  - Got: %s\n", Text(parts[0]), Text(parts[1]), Text(parts[2]))
			} else {
				w("  - Report: %s\n", Text(a.Report))
			}
			if len(a.Params) > 0 {
				keys := make([]string, 0, len(a.Params))
				for k := range a.Params {
					keys = append(keys, k)
				}
				sort.Strings(keys)
				ps := make([]string, len(keys))
				for i, k := range keys {
					ps[i] = fmt.Sprintf("%s=%v", k, a.Params[k])
				}
				w("  - Parameters: %s\n", code(strings.Join(ps, " ")))
			}
		}
		w("\n")
	}

	w("**Warnings** (never change the verdict)\n")
	if len(p.Warnings) == 0 {
		w("- None reported.\n")
	}
	for _, x := range p.Warnings {
		w("- %s%s\n", Text(x.What), evidence(x.Evidence))
	}
	w("\n**Not checked** (never changes the verdict)\n")
	if len(p.NotChecked) == 0 {
		w("- None reported.\n")
	}
	for _, x := range p.NotChecked {
		w("- %s: %s\n", Text(x.What), Text(x.Why))
	}

	if len(p.AINotes) > 0 {
		w("\n<details><summary>Model notes (cite observations, never decide the verdict)</summary>\n\n")
		for _, n := range p.AINotes {
			w("- %s%s\n", Text(n.Text), evidence(n.Cites))
		}
		w("\n</details>\n")
	}

	w("\nProof %s · manifest %s\n", code(ShortSHA(p.ProofDigest)), code(ShortSHA(p.ManifestSHA)))
	return displayText(b.String())
}

// SplitReport splits a code-generated report "<tried>, expected <y>, got|but <z>." into its parts.
func SplitReport(r string) ([3]string, bool) {
	tried, rest, ok := strings.Cut(r, ", expected ")
	if !ok {
		return [3]string{}, false
	}
	idx, sepLen := -1, 0
	for _, sep := range []string{", got ", ", but "} {
		if i := strings.Index(rest, sep); i >= 0 && (idx < 0 || i < idx) {
			idx, sepLen = i, len(sep)
		}
	}
	if idx < 0 {
		return [3]string{}, false
	}
	tried = strings.TrimPrefix(tried, "Tried ")
	expected, got := rest[:idx], strings.TrimSuffix(rest[idx+sepLen:], ".")
	if tried == "" || expected == "" || got == "" {
		return [3]string{}, false
	}
	return [3]string{tried, expected, got}, true
}
