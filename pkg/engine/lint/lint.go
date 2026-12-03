package lint

import (
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/pgairlock/pgairlock/pkg/engine/plan"
	"github.com/pgairlock/pgairlock/pkg/engine/script"
)

// Severity of a finding.
type Severity string

const (
	Error   Severity = "error"
	Warning Severity = "warning"
)

// Status of a finding. An active finding has no status (the field is omitted
// in JSON); a finding suppressed by an ignore directive is StatusIgnored and
// carries the directive's reason. Ignored findings never fail a lint run.
type Status string

const StatusIgnored Status = "ignored"

// Finding is one lint result, located at a statement (or a comment line).
type Finding struct {
	Rule      string   `json:"rule"`
	Severity  Severity `json:"severity"`
	File      string   `json:"file"`
	Statement int      `json:"statement,omitempty"`
	Line      int      `json:"line"`
	Message   string   `json:"message"`
	// Fix is the safe alternative, short and concrete; empty when the rule has none.
	Fix string `json:"fix,omitempty"`
	// Status is empty for an active finding and StatusIgnored when an ignore
	// directive suppressed it; Reason is then the directive's reason.
	Status Status `json:"status,omitempty"`
	Reason string `json:"reason,omitempty"`
}

// Ignored reports whether an ignore directive suppressed the finding.
func (f Finding) Ignored() bool { return f.Status == StatusIgnored }

// Active returns the findings no ignore directive suppressed, in order.
func Active(fs []Finding) []Finding {
	var out []Finding
	for _, f := range fs {
		if !f.Ignored() {
			out = append(out, f)
		}
	}
	return out
}

// Rule is a registered lint rule. Each rule lives in its own package under
// rules/ with rule.go, doc.md, bad.sql, good.sql and rule_test.go.
type Rule interface {
	ID() string        // PGAnnn
	Version() string   // Bump when rule behavior changes; recorded in the manifest.
	Aliases() []string // Squawk-style names
	Check(p plan.Plan) []Finding
	Fixtures() Fixtures
}

// Fixtures are a rule's documentation and its bad and good examples.
type Fixtures struct {
	Doc, Bad, Good string
}

var (
	mu       sync.Mutex
	registry = map[string]Rule{}
)

// Register adds a rule; a duplicate id panics at init.
func Register(r Rule) {
	mu.Lock()
	defer mu.Unlock()
	if _, dup := registry[r.ID()]; dup {
		panic("lint: duplicate rule " + r.ID())
	}
	registry[r.ID()] = r
}

// Rules returns the registered rules sorted by id.
func Rules() []Rule {
	mu.Lock()
	defer mu.Unlock()
	out := make([]Rule, 0, len(registry))
	for _, r := range registry {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID() < out[j].ID() })
	return out
}

// IgnoreCode is reported for an ignore directive without a reason (error)
// and for an ignore directive that suppressed nothing (warning).
const IgnoreCode = "PGA000"

var ignoreRe = regexp.MustCompile(`^--\s*pgairlock:ignore\s+([A-Z0-9_,\s]+?)(?:\s+reason="([^"]*)")?\s*$`)

type ignore struct {
	file   string
	line   int
	rules  []string
	reason string
	target int // statement number it applies to
	used   bool
}

// Run applies rules to the plan and the file's ignore directives:
// `-- pgairlock:ignore PGA001 reason="…"` suppresses the listed rules on the
// next statement (or a statement on the same line). A suppressed finding stays
// in the result with Status ignored and the directive's reason; use Active for
// the findings that count. A directive without a reason is a PGA000 error and
// suppresses nothing; an unused one is a PGA000 warning. PGA000 findings are
// about the directives themselves: always active, never suppressible.
func Run(p plan.Plan, rules []Rule) []Finding {
	var raw []Finding
	for _, r := range rules {
		raw = append(raw, r.Check(p)...)
	}
	ignores, out := directives(p)
	for _, f := range raw {
		if i := slices.IndexFunc(ignores, func(ig *ignore) bool {
			return ig.reason != "" && ig.target == f.Statement && slices.Contains(ig.rules, f.Rule)
		}); i >= 0 {
			ignores[i].used = true
			f.Status, f.Reason = StatusIgnored, ignores[i].reason
		}
		out = append(out, f)
	}
	for _, ig := range ignores {
		if ig.reason != "" && !ig.used {
			out = append(out, Finding{Rule: IgnoreCode, Severity: Warning, File: ig.file, Line: ig.line,
				Message: fmt.Sprintf("unused ignore of %s: nothing to suppress on the next statement", strings.Join(ig.rules, ","))})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Line < out[j].Line })
	return out
}

func directives(p plan.Plan) ([]*ignore, []Finding) {
	var igs []*ignore
	var out []Finding
	var comments []script.Comment
	for _, seg := range p.Script.Segments {
		comments = append(comments, seg.Comments...)
	}
	for _, c := range comments {
		file, line := c.Origin.Path, c.Origin.Line
		m := ignoreRe.FindStringSubmatch(strings.TrimSpace(c.Text))
		if m == nil {
			if strings.Contains(c.Text, "pgairlock:ignore") {
				out = append(out, Finding{Rule: IgnoreCode, Severity: Error, File: file, Line: line,
					Message: `malformed ignore directive; use -- pgairlock:ignore PGA001 reason="…"`})
			}
			continue
		}
		ig := &ignore{file: file, line: line, reason: strings.TrimSpace(m[2])}
		for _, r := range strings.FieldsFunc(m[1], func(r rune) bool { return r == ',' || r == ' ' }) {
			ig.rules = append(ig.rules, r)
		}
		// Target: a statement ending on the directive's line (trailing comment),
		// else the first statement starting after it in the same file. Never a
		// statement the tool itself sends.
		for _, s := range p.Statements {
			if !s.Tool && s.File == file && ((s.Line <= line && s.EndLine == line) || s.Line > line) {
				ig.target = s.N
				break
			}
		}
		if ig.reason == "" {
			out = append(out, Finding{Rule: IgnoreCode, Severity: Error, File: file, Line: line,
				Message: "ignore directive without a reason; add reason=\"…\""})
			continue
		}
		igs = append(igs, ig)
	}
	return igs, out
}

// At builds a finding located at statement s.
func At(rule string, sev Severity, s plan.Statement, msg string) Finding {
	return Finding{Rule: rule, Severity: sev, File: s.File, Statement: s.N, Line: s.Line, Message: msg}
}

// WithFix returns the finding with its safe alternative set.
func (f Finding) WithFix(fix string) Finding {
	f.Fix = fix
	return f
}
