package cli

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/pgairlock/pgairlock/pkg/engine/attack"
	_ "github.com/pgairlock/pgairlock/pkg/engine/attack/catalog" // register attacks
	"github.com/pgairlock/pgairlock/pkg/engine/lint"
)

const skillPath = "../../skills/safe-postgres-migrations/SKILL.md"

var (
	skillCode    = regexp.MustCompile("`pgairlock ([a-z]+)([^`]*)`")
	skillFlag    = regexp.MustCompile(`--[a-z][a-z-]*`)
	skillRuleID  = regexp.MustCompile(`\bPGA[0-9]{3}\b`)
	skillAttack  = regexp.MustCompile(`\bATK-[0-9]{3}[a-z]?\b`)
	skillLoneFlg = regexp.MustCompile("`(--[a-z][a-z-]*)`")
	helpCacheCLI = map[string]string{}
)

// cliHelp returns `pgairlock <cmd> --help`, or "" when the command does not exist.
func cliHelp(cmd string) string {
	if h, ok := helpCacheCLI[cmd]; ok {
		return h
	}
	var out, errb bytes.Buffer
	code := Run(context.Background(), []string{cmd, "--help"}, Deps{Stdout: &out, Stderr: &errb, Getenv: func(string) string { return "" }})
	h := out.String()
	if code != 0 || !strings.Contains(h, "pgairlock "+cmd) {
		h = ""
	}
	helpCacheCLI[cmd] = h
	return h
}

// skillReferenceErrors lists every CLI command or flag (in `pgairlock …` code
// spans), lint rule id and attack id the text mentions that does not exist.
func skillReferenceErrors(text string) []string {
	var errs []string
	for _, m := range skillCode.FindAllStringSubmatch(text, -1) {
		help := cliHelp(m[1])
		if help == "" {
			errs = append(errs, fmt.Sprintf("command `pgairlock %s` does not exist", m[1]))
			continue
		}
		for _, f := range skillFlag.FindAllString(m[2], -1) {
			if !regexp.MustCompile(regexp.QuoteMeta(f) + `\b`).MatchString(help) {
				errs = append(errs, fmt.Sprintf("`pgairlock %s` has no flag %s", m[1], f))
			}
		}
	}
	// A flag named on its own (`--lab-dsn`) must exist on at least one command the skill uses.
	for _, m := range skillLoneFlg.FindAllStringSubmatch(text, -1) {
		found := false
		for _, c := range skillCode.FindAllStringSubmatch(text, -1) {
			found = found || regexp.MustCompile(regexp.QuoteMeta(m[1])+`\b`).MatchString(cliHelp(c[1]))
		}
		if !found {
			errs = append(errs, "flag "+m[1]+" is not a flag of any command the text uses")
		}
	}
	var rules []string
	for _, r := range lint.Rules() {
		rules = append(rules, r.ID())
	}
	for _, id := range skillRuleID.FindAllString(text, -1) {
		if !slices.Contains(rules, id) {
			errs = append(errs, "lint rule "+id+" does not exist")
		}
	}
	var attacks []string
	for _, a := range attack.All() {
		attacks = append(attacks, a.ID())
	}
	for _, id := range skillAttack.FindAllString(text, -1) {
		if !slices.Contains(attacks, id) {
			errs = append(errs, "attack "+id+" does not exist")
		}
	}
	return errs
}

// Issue #34: every command, flag, rule id and attack id the agent skill
// mentions exists, so the skill cannot drift from the CLI.
func TestSkillReferencesExist(t *testing.T) {
	b, err := os.ReadFile(skillPath)
	if err != nil {
		t.Fatal(err)
	}
	text := string(b)
	if len(skillCode.FindAllString(text, -1)) < 4 || len(skillRuleID.FindAllString(text, -1)) == 0 {
		t.Fatalf("the check found too few references in %s; did the skill's format change?", skillPath)
	}
	for _, e := range skillReferenceErrors(text) {
		t.Error(e)
	}
}

// The check fails on references that do not exist (RED for the check itself).
func TestSkillReferenceCheckRejectsUnknownNames(t *testing.T) {
	got := skillReferenceErrors("`pgairlock frobnicate --json` and `pgairlock lint --no-such-flag x.sql`, `--lonely`, PGA999, ATK-999")
	want := []string{
		"command `pgairlock frobnicate` does not exist",
		"`pgairlock lint` has no flag --no-such-flag",
		"flag --lonely is not a flag of any command the text uses",
		"lint rule PGA999 does not exist",
		"attack ATK-999 does not exist",
	}
	if !slices.Equal(got, want) {
		t.Errorf("got %q\nwant %q", got, want)
	}
	if errs := skillReferenceErrors("`pgairlock lint --json V1.sql` PGA001 ATK-003"); len(errs) != 0 {
		t.Errorf("existing names reported: %q", errs)
	}
}
