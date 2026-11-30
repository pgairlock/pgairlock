package render

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"testing"

	"github.com/pgairlock/pgairlock/pkg/proof"
)

func TestRenderInvisibleUnicode(t *testing.T) {
	for _, r := range []rune{'\u202a', '\u202b', '\u202c', '\u202d', '\u202e', '\u2066', '\u2067', '\u2068', '\u2069', '\u200e', '\u200f', '\u061c', '\u200b', '\u200c', '\u200d', '\u2060', '\ufeff', '\u00ad', '\u0600', '\U000e0001', 0, 0x1b, 0x7f, 0x85, '\r'} {
		t.Run(fmt.Sprintf("U+%04X", r), func(t *testing.T) {
			payload := "before" + string(r) + "after"
			for _, field := range []string{"sql", "file", "ai_note", "error", "rejection"} {
				t.Run(field, func(t *testing.T) {
					p := loadExample(t, "red")
					switch field {
					case "sql":
						p.Change.Statements[0].SQL = payload
					case "file":
						p.Change.Statements[0].File = payload
					case "ai_note":
						p.AINotes = []proof.AINote{{Text: payload, Cites: []string{"O-7"}}}
					case "error":
						p.Trials[0].MigrationCompleted = false
						p.Trials[0].MigrationError = payload
					case "rejection":
						p.NotChecked = []proof.NotChecked{{What: "Rejected", Why: payload}}
					}
					md := Markdown(p)
					if strings.ContainsRune(md, r) || !strings.Contains(md, fmt.Sprintf(`\u{%X}`, r)) {
						t.Errorf("Markdown did not expose %U in %s", r, field)
					}
					// Notes never enter SARIF. SQL/file names may occur in lint messages.
					fs := ProofFindings(p, exampleLines(p))
					if field != "ai_note" {
						fs = append(fs, Finding{RuleID: "PGA001", File: "V1.sql", Message: payload, Statement: p.Change.Statements[0].SQL})
					}
					b, err := SARIF(SARIFInput{Findings: fs})
					if err != nil {
						t.Fatal(err)
					}
					var log sarifLog
					if err = json.Unmarshal(b, &log); err != nil {
						t.Fatal(err)
					}
					for _, result := range log.Runs[0].Results {
						if strings.ContainsRune(result.Message.Text, r) {
							t.Errorf("unsafe SARIF message %q", result.Message.Text)
						}
					}
					if field != "ai_note" && !strings.Contains(log.Runs[0].Results[len(fs)-1].Message.Text, fmt.Sprintf(`\u{%X}`, r)) {
						t.Error("SARIF lost visible escape")
					}
				})
			}
		})
	}
}

func TestSARIFUnsafeFileIdentity(t *testing.T) {
	file := "V1__\u202e\u200b\u0600\x1b.sql"
	b, err := SARIF(SARIFInput{Findings: []Finding{{RuleID: "PGA001", File: file, Statement: "SELECT 1", Message: "finding"}}})
	if err != nil {
		t.Fatal(err)
	}
	var log sarifLog
	if err := json.Unmarshal(b, &log); err != nil {
		t.Fatal(err)
	}
	result := log.Runs[0].Results[0]
	uri := result.Locations[0].PhysicalLocation.ArtifactLocation.URI
	decoded, err := url.PathUnescape(uri)
	if err != nil || decoded != file {
		t.Errorf("artifact identity lost: %q (%v)", decoded, err)
	}
	if strings.ContainsAny(uri, "\u202e\u200b\u0600\x1b") {
		t.Errorf("unsafe URI: %q", uri)
	}
	if result.PartialFingerprints[FingerprintKey] != Fingerprint("PGA001", file, "SELECT 1") {
		t.Error("fingerprint changed")
	}
}

func TestDisplayPreservesReadableUnicode(t *testing.T) {
	text := "Żółw 日本語 العربية\n\t"
	if displayText(text) != text {
		t.Error("readable text changed")
	}
}
