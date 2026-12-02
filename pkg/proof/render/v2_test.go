package render

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/pgairlock/pgairlock/pkg/proof"
)

// #307: a v2 (script) proof rendered without a line map (pgairlock prove
// --proof … --format sarif, as the GitHub Action does) locates its results at
// the statement's origin: the file under the tool's directory and its line.
func TestProofFindingsV2_AtStatementOrigin(t *testing.T) {
	p := loadExample(t, "v2-red")
	fs := ProofFindings(p, nil)
	if len(fs) == 0 {
		t.Fatal("a red v2 proof has no SARIF finding: its broken source invariant is not located")
	}
	for _, f := range fs {
		if f.File != "V2__idx.sql" || f.StartLine != 1 {
			t.Errorf("finding %s at %s:%d, want V2__idx.sql:1 (the statement's origin)", f.RuleID, f.File, f.StartLine)
		}
	}
	f := fs[0]
	if f.RuleID != proof.InvToolRunnerCompletes || !strings.Contains(f.Message, "set flyway.postgresql.transactional.lock=false") {
		t.Errorf("finding %s: %q, want the broken tool_runner_completes with the fix", f.RuleID, f.Message)
	}
}

// A real script proof lists in change.statements only the statements with
// subjects (a CREATE INDEX on a table the script creates has none): the
// location still comes from the script's origins.
func TestProofFindingsV2_LocatedWithoutChangeStatements(t *testing.T) {
	p := loadExample(t, "v2-red")
	p.Change.Statements = nil
	fs := ProofFindings(p, nil)
	if len(fs) != 1 || fs[0].File != "V2__idx.sql" || fs[0].StartLine != 1 {
		t.Fatalf("findings %+v, want one at V2__idx.sql:1", fs)
	}
}

// A statement that requires a broken invariant is located at its origin line
// when no line map is given (v1 needs the map; v2 carries the origins).
func TestProofFindingsV2_StatementRequirementUsesOriginLine(t *testing.T) {
	p := loadExample(t, "v2-red")
	p.Change.Segments[0].Batches[0].Statements[0].Origin.Line = 7
	for i := range p.Invariants {
		if p.Invariants[i].ID == "write_stall_budget.public.t" {
			p.Invariants[i].Status = proof.StatusBroken
		}
	}
	for i := range p.Observations {
		if p.Observations[i].ID == "O-1" {
			v := proof.Number("900")
			p.Observations[i].Value = &v
		}
	}
	var got []string
	for _, f := range ProofFindings(p, nil) {
		got = append(got, f.RuleID+"@"+f.File+":"+strconv.Itoa(f.StartLine))
	}
	if !strings.Contains(strings.Join(got, " "), "write_stall_budget@V2__idx.sql:7") {
		t.Fatalf("findings %v, want write_stall_budget at the origin line V2__idx.sql:7", got)
	}
}

// The SARIF log of a red v2 proof has results (parity: results iff red) with a region.
func TestSARIFV2_HasLocatedResults(t *testing.T) {
	p := loadExample(t, "v2-red")
	b, err := SARIF(SARIFInput{ToolVersion: "0.0.0-test", Verdict: p.Verdict, Findings: ProofFindings(p, nil)})
	if err != nil {
		t.Fatal(err)
	}
	var log struct {
		Runs []struct {
			Results []struct {
				Locations []struct {
					PhysicalLocation struct {
						ArtifactLocation struct{ URI string }     `json:"artifactLocation"`
						Region           *struct{ StartLine int } `json:"region"`
					} `json:"physicalLocation"`
				} `json:"locations"`
			} `json:"results"`
		} `json:"runs"`
	}
	if err := json.Unmarshal(b, &log); err != nil {
		t.Fatal(err)
	}
	rs := log.Runs[0].Results
	if len(rs) == 0 {
		t.Fatalf("red v2 SARIF has no results:\n%s", b)
	}
	loc := rs[0].Locations[0].PhysicalLocation
	if loc.ArtifactLocation.URI != "V2__idx.sql" || loc.Region == nil || loc.Region.StartLine != 1 {
		t.Fatalf("location %+v, want V2__idx.sql line 1", loc)
	}
}

// The PR comment of a red v2 proof says how to fix a broken source invariant.
func TestMarkdownV2_BrokenSourceInvariantNamesTheFix(t *testing.T) {
	md := Markdown(loadExample(t, "v2-red"))
	if !strings.Contains(md, "set flyway.postgresql.transactional.lock=false") {
		t.Fatalf("no fix in the comment:\n%s", md)
	}
}
