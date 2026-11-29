package rules

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/pgairlock/pgairlock/pkg/engine/lint"
	"github.com/pgairlock/pgairlock/pkg/engine/parse"
	"github.com/pgairlock/pgairlock/pkg/engine/plan"
)

func run(r lint.Rule, sql string) []lint.Finding {
	var own []lint.Finding
	for _, f := range lint.Run(plan.BuildWith(parse.ParseFile("V1__t.sql", sql), plan.Options{PublicSearchPath: true}), []lint.Rule{r}) {
		if f.Rule == r.ID() {
			own = append(own, f)
		}
	}
	return own
}

// Every registered rule has a package dir with all required files, a doc with
// a Squawk-style alias, and its bad fixture yields a finding while good is clean.
func TestRegistry_EveryRuleHasBadAndGood(t *testing.T) {
	rules := lint.Rules()
	for _, want := range []string{"PGA001", "PGA006", "PGA007", "PGA008", "PGA009"} {
		found := false
		for _, r := range rules {
			found = found || r.ID() == want
		}
		if !found {
			t.Errorf("P0 rule %s is not registered", want)
		}
	}
	idRe := regexp.MustCompile(`^PGA\d{3}$`)
	for _, r := range rules {
		if !idRe.MatchString(r.ID()) {
			t.Errorf("bad rule id %q", r.ID())
		}
		dir := strings.ToLower(r.ID())
		for _, f := range []string{"rule.go", "doc.md", "bad.sql", "good.sql", "rule_test.go"} {
			if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
				t.Errorf("%s: missing %s/%s", r.ID(), dir, f)
			}
		}
		fx := r.Fixtures()
		if strings.TrimSpace(fx.Bad) == "" || strings.TrimSpace(fx.Good) == "" {
			t.Errorf("%s: empty fixture", r.ID())
			continue
		}
		if len(r.Aliases()) == 0 || !strings.Contains(fx.Doc, r.Aliases()[0]) {
			t.Errorf("%s: doc.md must name its alias", r.ID())
		}
		if len(run(r, fx.Bad)) == 0 {
			t.Errorf("%s: bad.sql produced no finding", r.ID())
		}
		if f := run(r, fx.Good); len(f) != 0 {
			t.Errorf("%s: good.sql produced findings %+v", r.ID(), f)
		}
	}
}

func TestIgnoreDirectives(t *testing.T) {
	all := lint.Rules()
	codes := func(sql string) []string {
		var out []string
		for _, f := range lint.Run(plan.BuildWith(parse.ParseFile("V.sql", sql), plan.Options{PublicSearchPath: true}), all) {
			out = append(out, f.Rule+":"+string(f.Severity))
		}
		return out
	}
	// Suppressed with a reason: PGA001 gone, PGA006 still reported.
	got := codes("-- pgairlock:ignore PGA001 reason=\"table has 200 rows\"\nCREATE INDEX ON customers (name);")
	if strings.Join(got, ",") != "PGA006:error" {
		t.Errorf("with reason: %v", got)
	}
	// Two rules in one directive.
	if got := codes("-- pgairlock:ignore PGA001,PGA006 reason=\"tiny\"\nCREATE INDEX ON customers (name);"); len(got) != 0 {
		t.Errorf("two rules: %v", got)
	}
	// Missing reason: PGA000 error and nothing suppressed.
	got = codes("-- pgairlock:ignore PGA001\nCREATE INDEX ON customers (name);")
	if strings.Join(got, ",") != "PGA000:error,PGA001:error,PGA006:error" {
		t.Errorf("no reason: %v", got)
	}
	// Unused: PGA000 warning.
	got = codes("-- pgairlock:ignore PGA009 reason=\"x\"\nSET lock_timeout = '1s';\nCREATE TABLE t (id int);")
	if strings.Join(got, ",") != "PGA000:warning" {
		t.Errorf("unused: %v", got)
	}
	// Applies only to the next statement.
	got = codes("-- pgairlock:ignore PGA009 reason=\"x\"\nSELECT 1;\nALTER TABLE customers RENAME COLUMN name TO n;")
	if strings.Join(got, ",") != "PGA000:warning,PGA006:error,PGA009:error" {
		t.Errorf("scope: %v", got)
	}
}
