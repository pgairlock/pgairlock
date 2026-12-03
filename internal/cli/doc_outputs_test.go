package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/pgairlock/pgairlock/internal/envelope"
	"github.com/pgairlock/pgairlock/internal/mcp"
)

// Issue #263: the outputs the docs quote are compared with real output. A
// quote is marked by an HTML comment on the line before it (invisible on
// GitHub and the site); stacked markers apply to the same quote. The quote is
// the fenced block that follows, or else the paragraph (lines up to a blank
// line or the next marker) or the one list item it starts; indent a marker
// between list items.
//
//	<!-- output: pgairlock <args> -->      offline output, run in a unit test
//	<!-- output-lab: pgairlock <args> -->  lab output, run under -tags integration
//	<!-- proof: <file> [<file> …] -->      numbers copied from committed proofs
//	<!-- exit-codes -->                    "<code> <meaning>" pairs
//
// output: a fenced block must equal the output (stdout and stderr, as a
// terminal shows them) after normaliseOutput. A paragraph is checked by what
// it names: its rule and attack IDs (PGA…, ATK-…) are exactly the IDs in the
// output, a code span `{a, b}` is exactly the top-level keys of the JSON
// output, and a list of three or more code spans is exactly the output's
// lines. `mcp tools/list` is the tool list a client sees.
//
// output-lab: commands run against the lab of PGAIRLOCK_TEST_DSN with the lab
// flags appended; only the structure is compared (see labStructure).
//
// proof: every number with a unit (ms, s) and every code span that starts
// with an SQLSTATE must appear in one of the files. A number written with d
// decimals matches a proof value rounded to d decimals (seconds are proof
// milliseconds / 1000), so "15.3 s" matches 15284.413. Numbers inside code
// spans are inputs (`lock_timeout = '2s'`), not measurements, and are not
// checked. Numbers are never compared with a fresh run.
//
// exit-codes: each pair matches the exit constants of internal/envelope, and
// a command that yields that code offline is run and must exit with it.
var docMarker = regexp.MustCompile(`^<!-- (output|output-lab|proof|exit-codes)(?:: (.+?))? -->$`)

var docListItem = regexp.MustCompile(`^\s*(?:[-*]|\d+\.) `)

type docQuote struct {
	Where  string // file:line of the marker
	Kind   string
	Arg    string
	Fenced bool
	Text   string
}

// docQuotes returns the marked quotes of a Markdown document.
func docQuotes(name, text string) ([]docQuote, error) {
	lines := strings.Split(text, "\n")
	var out, pending []docQuote
	for i := 0; i < len(lines); i++ {
		if m := docMarker.FindStringSubmatch(strings.TrimSpace(lines[i])); m != nil {
			pending = append(pending, docQuote{Where: fmt.Sprintf("%s:%d", name, i+1), Kind: m[1], Arg: m[2]})
			continue
		}
		if len(pending) == 0 || strings.TrimSpace(lines[i]) == "" {
			continue
		}
		var block []string
		fenced := strings.HasPrefix(strings.TrimSpace(lines[i]), "```")
		if fenced {
			for i++; i < len(lines) && !strings.HasPrefix(strings.TrimSpace(lines[i]), "```"); i++ {
				block = append(block, lines[i])
			}
			if i == len(lines) {
				return nil, fmt.Errorf("%s: unterminated fenced block", pending[0].Where)
			}
		} else {
			item := docListItem.MatchString(lines[i])
			for ; i < len(lines) && strings.TrimSpace(lines[i]) != "" && !docMarker.MatchString(strings.TrimSpace(lines[i])); i++ {
				if item && len(block) > 0 && docListItem.MatchString(lines[i]) {
					break
				}
				block = append(block, lines[i])
			}
			i-- // the line that ended the paragraph may be the next marker
		}
		for _, q := range pending {
			q.Fenced, q.Text = fenced, strings.Join(block, "\n")
			out = append(out, q)
		}
		pending = nil
	}
	if len(pending) > 0 {
		return nil, fmt.Errorf("%s: marker without a quote after it", pending[0].Where)
	}
	return out, nil
}

// normaliseOutput masks what changes between runs and machines, on both
// sides: versions (v1.2.3, 0.3.0-dev), the envelope's request_id and
// duration_ms, absolute paths under /Users, /home, /tmp, /private and /var,
// and hex IDs of 12 or more digits. Trailing spaces and blank lines at the
// end are dropped.
func normaliseOutput(s string) string {
	for _, r := range []struct {
		re   *regexp.Regexp
		repl string
	}{
		{regexp.MustCompile(`"(request_id|duration_ms)": ("[^"]*"|\d+)`), `"$1": <volatile>`},
		{regexp.MustCompile(`\bv?\d+\.\d+\.\d+(-[0-9A-Za-z.]+)?\b`), "<version>"},
		{regexp.MustCompile(`(^|[\s"'(=:])/(Users|home|tmp|private|var)/[^\s"'),]*`), "$1<path>"},
		{regexp.MustCompile(`\b[0-9a-f]{12,}\b`), "<id>"},
	} {
		s = r.re.ReplaceAllString(s, r.repl)
	}
	lines := strings.Split(strings.TrimRight(s, "\n "), "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight(l, " \t")
	}
	return strings.Join(lines, "\n")
}

// runDocCommand runs a quoted command in-process from the repository root
// (the working directory) and returns stdout and stderr together.
func runDocCommand(args []string, getenv func(string) string) (string, int, error) {
	if len(args) == 2 && args[0] == "mcp" && args[1] == "tools/list" {
		names, err := mcpToolNames()
		return strings.Join(names, "\n"), 0, err
	}
	var out bytes.Buffer
	code := Run(context.Background(), args, Deps{Stdout: &out, Stderr: &out, Getenv: getenv})
	return out.String(), code, nil
}

func mcpToolNames() ([]string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	st, ct := sdk.NewInMemoryTransports()
	ss, err := mcp.New(nil, mcp.Config{}).Connect(ctx, st, nil)
	if err != nil {
		return nil, err
	}
	defer ss.Close()
	cs, err := sdk.NewClient(&sdk.Implementation{Name: "docs", Version: "0"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		return nil, err
	}
	defer cs.Close()
	res, err := cs.ListTools(ctx, nil)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, t := range res.Tools {
		names = append(names, t.Name)
	}
	return names, nil
}

var (
	docIDs      = regexp.MustCompile(`\b(PGA\d{3}|ATK-\d{3}[ab]?)\b`)
	docKeySet   = regexp.MustCompile("`\\{([a-z_]+(?:, [a-z_]+)*)\\}`")
	docSpanList = regexp.MustCompile("`[a-z_]+`(?:, (?:and )?`[a-z_]+`){2,}")
	docSpan     = regexp.MustCompile("`([^`]+)`")
)

func sortedSet(xs []string) []string {
	out := slices.Clone(xs)
	sort.Strings(out)
	return slices.Compact(out)
}

// checkOutputQuote compares an output quote with the command's real output.
func checkOutputQuote(q docQuote, out string) []string {
	if q.Fenced {
		if got, want := normaliseOutput(out), normaliseOutput(q.Text); got != want {
			return []string{fmt.Sprintf("quoted output differs from `%s`:\n--- docs\n%s\n--- real\n%s", q.Arg, want, got)}
		}
		return nil
	}
	var errs []string
	checked := false
	if ids := docIDs.FindAllString(q.Text, -1); len(ids) > 0 {
		checked = true
		if got, want := sortedSet(docIDs.FindAllString(out, -1)), sortedSet(ids); !slices.Equal(got, want) {
			errs = append(errs, fmt.Sprintf("names %v, `%s` reports %v", want, q.Arg, got))
		}
	}
	if m := docKeySet.FindStringSubmatch(q.Text); m != nil {
		checked = true
		var obj map[string]json.RawMessage
		if err := json.Unmarshal([]byte(out), &obj); err != nil {
			errs = append(errs, fmt.Sprintf("`%s` is not JSON: %v", q.Arg, err))
		}
		var keys []string
		for k := range obj {
			keys = append(keys, k)
		}
		if got, want := sortedSet(keys), sortedSet(strings.Split(m[1], ", ")); !slices.Equal(got, want) {
			errs = append(errs, fmt.Sprintf("keys %v, `%s` prints %v", want, q.Arg, got))
		}
	}
	if list := docSpanList.FindString(q.Text); list != "" {
		checked = true
		var want []string
		for _, m := range docSpan.FindAllStringSubmatch(list, -1) {
			want = append(want, m[1])
		}
		if got := sortedSet(strings.Fields(out)); !slices.Equal(got, sortedSet(want)) {
			errs = append(errs, fmt.Sprintf("lists %v, `%s` prints %v", sortedSet(want), q.Arg, got))
		}
	}
	if !checked {
		errs = append(errs, "the paragraph names no IDs, `{keys}` or list of code spans to compare")
	}
	return errs
}

var (
	docDuration = regexp.MustCompile(`(\d[\d,]*(?:\.\d+)?)(?:–(\d[\d,]*(?:\.\d+)?))? ?(ms|s)\b`)
	docSQLState = regexp.MustCompile("`([0-9A-Z]{5}\\b[^`]*)`")
	proofMS     = regexp.MustCompile(`\b(\d+(?:\.\d+)?) ?ms\b`)
)

// proofDurations collects the milliseconds of a decoded proof: fields named
// *_ms, the value of an observation whose type ends in _ms, and "N ms" in
// text. Counts, hashes and timestamps are not durations.
func proofDurations(v any, isMS bool) (out []float64) {
	switch v := v.(type) {
	case map[string]any:
		typ, _ := v["type"].(string)
		for k, x := range v {
			out = append(out, proofDurations(x, strings.HasSuffix(k, "_ms") || k == "value" && strings.HasSuffix(typ, "_ms"))...)
		}
	case []any:
		for _, x := range v {
			out = append(out, proofDurations(x, false)...)
		}
	case float64:
		if isMS {
			out = append(out, v)
		}
	case string:
		for _, m := range proofMS.FindAllStringSubmatch(v, -1) {
			f, _ := strconv.ParseFloat(m[1], 64)
			out = append(out, f)
		}
	}
	return out
}

// checkProofQuote checks that the numbers and SQLSTATE messages of a quote
// appear in the committed proofs it names (paths from the repository root).
func checkProofQuote(q docQuote) []string {
	var text string
	var values []float64
	for _, f := range strings.Fields(q.Arg) {
		b, err := os.ReadFile(f)
		if err != nil {
			return []string{err.Error()}
		}
		var doc any
		if err := json.Unmarshal(b, &doc); err != nil {
			return []string{f + ": " + err.Error()}
		}
		values = append(values, proofDurations(doc, false)...)
		text += string(b)
	}
	found := func(doc, unit string) bool {
		doc = strings.ReplaceAll(doc, ",", "")
		want, _ := strconv.ParseFloat(doc, 64)
		dec := 0
		if i := strings.IndexByte(doc, '.'); i >= 0 {
			dec = len(doc) - i - 1
		}
		scale := math.Pow(10, float64(dec))
		for _, v := range values {
			if unit == "s" {
				v /= 1000
			}
			if math.Round(v*scale) == math.Round(want*scale) {
				return true
			}
		}
		return false
	}
	var errs []string
	checked := 0
	for _, m := range docDuration.FindAllStringSubmatch(docSpan.ReplaceAllString(q.Text, ""), -1) {
		for _, n := range []string{m[1], m[2]} {
			if n == "" {
				continue
			}
			checked++
			if !found(n, m[3]) {
				errs = append(errs, fmt.Sprintf("%s %s is not in %s", n, m[3], q.Arg))
			}
		}
	}
	for _, m := range docSQLState.FindAllStringSubmatch(q.Text, -1) {
		checked++
		if !strings.Contains(text, m[1]) && !strings.Contains(text, strings.ReplaceAll(m[1], `"`, `\"`)) {
			errs = append(errs, fmt.Sprintf("`%s` is not in %s", m[1], q.Arg))
		}
	}
	if checked == 0 {
		errs = append(errs, "the quote has no number with a unit or SQLSTATE to check")
	}
	return errs
}

var (
	docExitPair    = regexp.MustCompile("`?([0-9])`? (green|red|amber|usage|refused|policy|environment)\\b")
	docExitRefused = regexp.MustCompile("(refused)\\b[^.]{0,20}?exit code `?([0-9])")
	exitByMeaning  = map[string]int{"green": envelope.ExitOK, "red": envelope.ExitFindings, "usage": envelope.ExitUsage,
		"amber": envelope.ExitAmber, "refused": envelope.ExitPolicy, "policy": envelope.ExitPolicy, "environment": envelope.ExitEnvironment}
	// exitRuns yields each exit code offline: the refusal never connects, and
	// the environment error dials a closed loopback port.
	exitRuns = map[int][]string{
		envelope.ExitOK:          {"lint", "docs/demo/V8__customer_idx.sql"},
		envelope.ExitFindings:    {"lint", "docs/demo/V7__customer_idx.sql"},
		envelope.ExitUsage:       {"lint", "--no-such-flag", "docs/demo/V7__customer_idx.sql"},
		envelope.ExitAmber:       {"prove", "--proof", "schema/examples/proof-amber.json", "--format", "md"},
		envelope.ExitPolicy:      {"rehearse", "--file", "docs/demo/V7__customer_idx.sql", "--lab-dsn", "postgres://postgres:lab@db.example.com:5432/postgres"},
		envelope.ExitEnvironment: {"rehearse", "--file", "docs/demo/V7__customer_idx.sql", "--lab-dsn", "postgres://postgres:lab@127.0.0.1:1/postgres?sslmode=disable", "--lab-port", "1"},
	}
)

// checkExitCodes checks each "<code> <meaning>" pair of a quote.
func checkExitCodes(q docQuote, run func([]string) int) []string {
	var pairs [][]string
	for _, m := range docExitPair.FindAllStringSubmatch(q.Text, -1) {
		pairs = append(pairs, m[1:])
	}
	for _, m := range docExitRefused.FindAllStringSubmatch(q.Text, -1) {
		pairs = append(pairs, []string{m[2], m[1]})
	}
	if len(pairs) == 0 {
		return []string{"no exit code pairs found"}
	}
	var errs []string
	for _, p := range pairs {
		code, _ := strconv.Atoi(p[0])
		if want := exitByMeaning[p[1]]; code != want {
			errs = append(errs, fmt.Sprintf("exit code %d %s: the program exits %d for %s", code, p[1], want, p[1]))
		} else if got := run(exitRuns[code]); got != code {
			errs = append(errs, fmt.Sprintf("exit code %d %s: pgairlock %s exited %d", code, p[1], strings.Join(exitRuns[code], " "), got))
		}
	}
	return errs
}

// repoDocQuotes changes to the repository root and returns the quotes of the
// documents TestDocumentedCommandsExist reads.
func repoDocQuotes(t *testing.T) []docQuote {
	t.Helper()
	files := docCommandFiles(t)
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(root)
	var all []docQuote
	for _, f := range files {
		name := strings.TrimPrefix(f, "../../")
		b, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		qs, err := docQuotes(name, string(b))
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, qs...)
	}
	return all
}

func TestDocumentedOutputs(t *testing.T) {
	noEnv := func(string) string { return "" }
	counts := map[string]int{}
	for _, q := range repoDocQuotes(t) {
		counts[q.Kind]++
		var errs []string
		switch q.Kind {
		case "output":
			out, _, err := runDocCommand(strings.Fields(strings.TrimPrefix(q.Arg, "pgairlock ")), noEnv)
			if err != nil {
				errs = []string{err.Error()}
			} else {
				errs = checkOutputQuote(q, out)
			}
		case "proof":
			errs = checkProofQuote(q)
		case "exit-codes":
			errs = checkExitCodes(q, func(args []string) int { _, code, _ := runDocCommand(args, noEnv); return code })
		}
		for _, e := range errs {
			t.Errorf("%s (%s): %s", q.Where, q.Kind, e)
		}
	}
	if counts["output"] < 3 || counts["output-lab"] < 1 || counts["proof"] < 1 || counts["exit-codes"] < 3 {
		t.Fatalf("marked quotes %v; did the markers get lost?", counts)
	}
	t.Logf("marked quotes: %v", counts)
}

// Wrong quotes are rejected (RED for the checks).
func TestDocumentedOutputsRejectWrongQuotes(t *testing.T) {
	text := "<!-- output: pgairlock lint x.sql -->\n```text\nx.sql:1: PGA001 error: old message\n```\n\n" +
		"<!-- output: pgairlock lint --json x.sql -->\n<!-- exit-codes -->\nFlagged by PGA001 and PGA007. Envelope `{ok, data}`. Exit `0` green, `1` amber; refused with exit code 5.\n\n" +
		"<!-- proof: testdata/none.json -->\n"
	if _, err := docQuotes("t.md", text); err == nil || !strings.Contains(err.Error(), "t.md:10: marker without a quote") {
		t.Fatalf("dangling marker: %v", err)
	}
	qs, err := docQuotes("t.md", strings.TrimSuffix(text, "<!-- proof: testdata/none.json -->\n"))
	if err != nil || len(qs) != 3 || !qs[0].Fenced || qs[1].Fenced || qs[2].Where != "t.md:7" {
		t.Fatalf("quotes = %+v, %v", qs, err)
	}
	if errs := checkOutputQuote(qs[0], "x.sql:1: PGA001 error: new message\n"); len(errs) != 1 || !strings.Contains(errs[0], "old message") {
		t.Errorf("fenced mismatch: %q", errs)
	}
	if errs := checkOutputQuote(qs[0], "x.sql:1:  PGA001 error: old message  \n\n"); len(errs) != 1 {
		t.Errorf("inner spacing must still differ: %q", errs)
	}
	errs := checkOutputQuote(qs[1], `{"ok": false, "data": null, "error": null, "f": "PGA001 PGA006"}`)
	if want := []string{"names [PGA001 PGA007], `pgairlock lint --json x.sql` reports [PGA001 PGA006]",
		"keys [data ok], `pgairlock lint --json x.sql` prints [data error f ok]"}; !slices.Equal(errs, want) {
		t.Errorf("paragraph errors = %q", errs)
	}
	ran := 0
	errs = checkExitCodes(qs[2], func([]string) int { ran++; return 0 })
	if want := []string{"exit code 1 amber: the program exits 3 for amber", "exit code 5 refused: the program exits 4 for refused"}; !slices.Equal(errs, want) || ran != 1 {
		t.Errorf("exit code errors = %q (ran %d)", errs, ran)
	}
	if errs := checkExitCodes(docQuote{Text: "`0` green"}, func([]string) int { return 1 }); len(errs) != 1 || !strings.Contains(errs[0], "exited 1") {
		t.Errorf("a real exit code that differs: %q", errs)
	}
	dir := t.TempDir()
	p := filepath.Join(dir, "proof.json")
	if err := os.WriteFile(p, []byte(`{"stall_ms": 15284.413, "o": {"type": "a_ms", "value": 338.651}, "rows": 2000, "m": "42703 column \"name\" does not exist"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	errs = checkProofQuote(docQuote{Arg: p, Text: "stalled **15.3 s**, 338.651 ms, 338.652 ms, 2,000–15,284 ms, `SET x = '7ms'`; `42703 column \"name\" does not exist`, `55P03`"})
	if want := []string{"338.652 ms is not in " + p, "2,000 ms is not in " + p, "`55P03` is not in " + p}; !slices.Equal(errs, want) {
		t.Errorf("proof errors = %q", errs)
	}
	if got := normaliseOutput("pgairlock v0.3.0-dev at /Users/x/lab.json, id 0123456789abcdef  \n\n"); got != "pgairlock <version> at <path>, id <id>" {
		t.Errorf("normalise = %q", got)
	}
}
