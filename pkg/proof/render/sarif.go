package render

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"github.com/pgairlock/pgairlock/pkg/proof"
)

// SARIF levels.
const (
	LevelError   = "error"
	LevelWarning = "warning"
	LevelNote    = "note"
)

// DocsBaseURL is where rule, invariant and attack pages live.
const DocsBaseURL = "https://pgairlock.dev/docs"

// FingerprintKey names the partialFingerprints entry.
const FingerprintKey = "pgairlockStatement/v1"

// Rule is SARIF rule metadata (lint rules come from the registry; proof rules are derived).
type Rule struct {
	ID      string
	Name    string
	Short   string
	HelpURI string // defaults to DocsBaseURL/rules/<id>
	Level   string
}

// Finding is one result candidate. Findings without File are not reported:
// SARIF consumers can only show results pinned to a file.
type Finding struct {
	RuleID    string
	Level     string
	Message   string
	File      string
	StartLine int // 0 when unknown: the result points at the file only
	Statement string
}

// StatementRef identifies a statement in a proof for line lookup.
type StatementRef struct {
	File string
	N    int
}

// SARIFInput is everything needed for one SARIF log.
type SARIFInput struct {
	ToolVersion string
	// Verdict is the proof verdict, written to runs[0].properties.verdict. Empty for a
	// lint-only log, which has no proof and so no verdict.
	Verdict  proof.Verdict
	Rules    []Rule
	Findings []Finding
}

var (
	lineComment  = regexp.MustCompile(`--[^\n]*`)
	blockComment = regexp.MustCompile(`(?s)/\*.*?\*/`)
	spaces       = regexp.MustCompile(`\s+`)
)

// NormalizeStatement removes comments, collapses whitespace and trims a trailing semicolon,
// so formatting-only edits keep a finding's fingerprint.
func NormalizeStatement(sql string) string {
	s := blockComment.ReplaceAllString(sql, " ")
	s = lineComment.ReplaceAllString(s, " ")
	s = strings.TrimSpace(spaces.ReplaceAllString(s, " "))
	return strings.TrimSpace(strings.TrimSuffix(s, ";"))
}

// Fingerprint is a stable hash of rule id, file and normalized statement text.
func Fingerprint(ruleID, file, statement string) string {
	h := sha256.Sum256([]byte(ruleID + "\x00" + file + "\x00" + NormalizeStatement(statement)))
	return hex.EncodeToString(h[:])
}

// ProofFindings derives located findings from a proof: each broken required invariant and
// each attack that broke is pinned to the statements that require it. lines maps statements
// to their first line (0 or missing: file-level result).
func ProofFindings(p proof.Proof, lines map[StatementRef]int) []Finding {
	var out []Finding
	concernText := map[string][]string{}
	for _, c := range Concerns(p) {
		if c.Broken {
			concernText[c.InvariantID] = append(concernText[c.InvariantID], c.Text)
		}
	}
	for _, inv := range p.Invariants {
		texts := concernText[inv.ID]
		if !inv.Required || len(texts) == 0 {
			continue
		}
		kind, subject := proof.SplitInvariantID(inv.ID)
		for _, st := range p.Change.Statements {
			if st.File == "" || !contains(st.Requires, kind) || (subject != "" && !contains(st.Subjects, subject)) {
				continue
			}
			out = append(out, Finding{
				RuleID: kind, Level: LevelError, File: st.File, StartLine: lines[StatementRef{st.File, st.N}], Statement: st.SQL,
				Message: inv.ID + " broken: " + strings.Join(texts, "; ") + ". " + proof.Label + ".",
			})
		}
	}
	for _, a := range p.Attacks {
		if a.Status != proof.AttackBroke {
			continue
		}
		for _, st := range p.Change.Statements {
			if st.File == "" || !contains(st.Requires, a.ID) {
				continue
			}
			out = append(out, Finding{
				RuleID: a.ID, Level: LevelError, File: st.File, StartLine: lines[StatementRef{st.File, st.N}], Statement: st.SQL,
				Message: a.ID + " broke " + a.Invariant + ": " + a.Report,
			})
		}
	}
	return out
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func derivedRule(id string) Rule {
	if strings.HasPrefix(id, "ATK-") || strings.HasPrefix(id, "ADV-") {
		return Rule{ID: id, Name: id, Short: "Attack " + id + " broke an invariant", HelpURI: DocsBaseURL + "/attacks/" + id, Level: LevelError}
	}
	if strings.HasPrefix(id, "PGA") {
		return Rule{ID: id, Name: id, Short: "Lint rule " + id, HelpURI: DocsBaseURL + "/rules/" + id, Level: LevelWarning}
	}
	return Rule{ID: id, Name: id, Short: "Invariant " + id + " broken", HelpURI: DocsBaseURL + "/invariants/" + id, Level: LevelError}
}

// SARIF renders a SARIF 2.1.0 log with one run.
func SARIF(in SARIFInput) ([]byte, error) {
	rules := map[string]Rule{}
	for _, r := range in.Rules {
		if r.HelpURI == "" {
			r.HelpURI = DocsBaseURL + "/rules/" + r.ID
		}
		rules[r.ID] = r
	}
	results := []sarifResult{}
	for _, f := range in.Findings {
		if f.File == "" {
			continue
		}
		if _, ok := rules[f.RuleID]; !ok {
			rules[f.RuleID] = derivedRule(f.RuleID)
		}
		loc := sarifPhysical{ArtifactLocation: sarifArtifact{URI: artifactURI(f.File)}}
		if f.StartLine > 0 {
			loc.Region = &sarifRegion{StartLine: f.StartLine}
		}
		level := f.Level
		if level == "" {
			level = rules[f.RuleID].Level
		}
		results = append(results, sarifResult{
			RuleID:              f.RuleID,
			Level:               level,
			Message:             sarifText{Text: displayText(f.Message)},
			Locations:           []sarifLocation{{PhysicalLocation: loc}},
			PartialFingerprints: map[string]string{FingerprintKey: Fingerprint(f.RuleID, f.File, f.Statement)},
		})
	}
	ids := make([]string, 0, len(rules))
	for id := range rules {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	driverRules := make([]sarifRule, 0, len(ids))
	index := map[string]int{}
	for i, id := range ids {
		r := rules[id]
		lvl := r.Level
		if lvl == "" {
			lvl = LevelWarning
		}
		index[id] = i
		driverRules = append(driverRules, sarifRule{
			ID: r.ID, Name: displayText(r.Name), ShortDescription: sarifText{Text: displayText(r.Short)}, HelpURI: r.HelpURI,
			DefaultConfiguration: sarifConfig{Level: lvl},
		})
	}
	for i := range results {
		results[i].RuleIndex = index[results[i].RuleID]
	}
	version := in.ToolVersion
	if version == "" {
		version = "dev"
	}
	log := sarifLog{
		Schema:  "https://json.schemastore.org/sarif-2.1.0.json",
		Version: "2.1.0",
		Runs: []sarifRun{{
			Tool:       sarifTool{Driver: sarifDriver{Name: "pgairlock", InformationURI: "https://pgairlock.dev", Version: version, Rules: driverRules}},
			Results:    results,
			Properties: sarifProperties{Label: proof.Label, Verdict: in.Verdict},
		}},
	}
	b, err := json.MarshalIndent(log, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

type sarifLog struct {
	Schema  string     `json:"$schema"`
	Version string     `json:"version"`
	Runs    []sarifRun `json:"runs"`
}
type sarifProperties struct {
	Label   string        `json:"label"`
	Verdict proof.Verdict `json:"verdict,omitempty"`
}
type sarifRun struct {
	Properties sarifProperties `json:"properties"`
	Tool       sarifTool       `json:"tool"`
	Results    []sarifResult   `json:"results"`
}
type sarifTool struct {
	Driver sarifDriver `json:"driver"`
}
type sarifDriver struct {
	Name           string      `json:"name"`
	InformationURI string      `json:"informationUri"`
	Version        string      `json:"version"`
	Rules          []sarifRule `json:"rules"`
}
type sarifRule struct {
	ID                   string      `json:"id"`
	Name                 string      `json:"name"`
	ShortDescription     sarifText   `json:"shortDescription"`
	HelpURI              string      `json:"helpUri"`
	DefaultConfiguration sarifConfig `json:"defaultConfiguration"`
}
type sarifConfig struct {
	Level string `json:"level"`
}
type sarifText struct {
	Text string `json:"text"`
}
type sarifResult struct {
	RuleID              string            `json:"ruleId"`
	RuleIndex           int               `json:"ruleIndex"`
	Level               string            `json:"level"`
	Message             sarifText         `json:"message"`
	Locations           []sarifLocation   `json:"locations"`
	PartialFingerprints map[string]string `json:"partialFingerprints"`
}
type sarifLocation struct {
	PhysicalLocation sarifPhysical `json:"physicalLocation"`
}
type sarifPhysical struct {
	ArtifactLocation sarifArtifact `json:"artifactLocation"`
	Region           *sarifRegion  `json:"region,omitempty"`
}
type sarifArtifact struct {
	URI string `json:"uri"`
}
type sarifRegion struct {
	StartLine int `json:"startLine"`
}

// Encode unsafe filename characters rather than renaming the referenced artifact.
func artifactURI(file string) string {
	var b strings.Builder
	for _, r := range file {
		if unicode.Is(unicode.Cf, r) || unicode.IsControl(r) {
			b.WriteString(url.PathEscape(string(r)))
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}
