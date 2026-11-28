package llm

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/pgairlock/pgairlock/pkg/llm/sanitize"
)

// Input is the only payload a model can receive (injection-containment spec):
// schema DDL, migration SQL, the attack template catalog and engine-generated
// metadata. It has no free-form, map or interface field, so row data, DSNs,
// environment values or credentials cannot be passed by construction;
// TestInput_OnlyAllowedFields pins the field set.
type Input struct {
	SchemaDDL string
	Migration []MigrationText
	Catalog   []Template
	Engine    EngineMetadata
}

// MigrationText is one migration file as authored (untrusted text).
type MigrationText struct {
	File string
	SQL  string
}

// Template is one attack template the model may choose (trusted, from the registry).
type Template struct {
	ID       string
	Summary  string
	Params   json.RawMessage // the template's parameter JSON Schema
	Required bool
}

// EngineMetadata is code-generated: plan operations, previous rounds and the
// observation ids a model may cite.
type EngineMetadata struct {
	Operations     []Operation
	Previous       []PreviousRun
	Missing        []string // required templates not yet run or rejected with a reason
	ObservationIDs []string
}

type Operation struct {
	N         int
	Operation string
	Lock      string
	Subjects  []string
}

type PreviousRun struct {
	Template string
	Status   string
	Evidence []string
}

// ErrUnsafeFileName: a migration file name outside SafeFileName; nothing was sent.
var ErrUnsafeFileName = errors.New("llm: unsafe migration file name")

var safeFileName = regexp.MustCompile(`^[A-Za-z0-9._/-]{1,200}$`)

// SafeFileName reports whether a migration file name may appear in a data
// block header (no spaces, control characters, delimiters or newlines).
func SafeFileName(name string) bool { return safeFileName.MatchString(name) }

// newNonce returns 128 random bits as hex, for one request's delimiters.
func newNonce() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic("llm: crypto/rand: " + err.Error())
	}
	return hex.EncodeToString(b)
}

// render builds the user message. Every untrusted text sits in a block
// opened by "<<<DATA-<kind>-<nonce>" and closed by "DATA-<kind>-<nonce>>>>",
// with a random nonce per request; bodies are sanitized and can contain
// neither the nonce nor "<<<" / ">>>", so they cannot close or fake a block.
func (in Input) render(nonce string) (string, error) {
	for _, m := range in.Migration {
		if !SafeFileName(m.File) {
			return "", fmt.Errorf("%w: %q", ErrUnsafeFileName, m.File)
		}
	}
	var b strings.Builder
	block := func(kind, file, body string) {
		clean, _ := sanitize.Text(file, body)
		clean = strings.ReplaceAll(clean, nonce, "[nonce]")
		clean = strings.NewReplacer("<<<", "‹‹‹", ">>>", "›››").Replace(clean)
		header := "<<<DATA-" + kind + "-" + nonce
		if file != "" {
			header += " file=" + file
		}
		fmt.Fprintf(&b, "%s\n%s\nDATA-%s-%s>>>\n\n", header, clean, kind, nonce)
	}
	block("schema_ddl", "", in.SchemaDDL)
	for _, m := range in.Migration {
		block("migration_sql", m.File, m.SQL)
	}
	b.WriteString("## Attack template catalog (trusted)\n\n")
	for _, t := range in.Catalog {
		req := ""
		if t.Required {
			req = " (required: run it or reject it with a reason)"
		}
		fmt.Fprintf(&b, "- %s%s: %s\n  parameters schema: %s\n", t.ID, req, t.Summary, string(t.Params))
	}
	b.WriteString("\n## Engine metadata (trusted)\n\n")
	for _, o := range in.Engine.Operations {
		fmt.Fprintf(&b, "- statement %d: %s, lock %s, subjects %s\n", o.N, o.Operation, o.Lock, strings.Join(o.Subjects, ", "))
	}
	for _, p := range in.Engine.Previous {
		fmt.Fprintf(&b, "- previous run %s: %s (evidence %s)\n", p.Template, p.Status, strings.Join(p.Evidence, ", "))
	}
	if len(in.Engine.Missing) > 0 {
		fmt.Fprintf(&b, "- still to consider (required): %s\n", strings.Join(in.Engine.Missing, ", "))
	}
	fmt.Fprintf(&b, "- observation ids you may cite: %s\n", strings.Join(in.Engine.ObservationIDs, ", "))
	return b.String(), nil
}

var secretPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\b[a-z][a-z0-9+.-]*://[^\s/:@]+:[^\s@]+@`), // URL with credentials (DSNs)
	regexp.MustCompile(`(?i)\bpassword\s*=`),
	regexp.MustCompile(`\bsk-(or|ant|proj)-[A-Za-z0-9_-]{16,}`),
	regexp.MustCompile(`\bsk-[A-Za-z0-9]{32,}`),
	regexp.MustCompile(`\bxai-[A-Za-z0-9]{20,}`),
	regexp.MustCompile(`\bpgal_[A-Za-z0-9_-]{20,}`),
	regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9]{20,}`),
	regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`),
	regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----`),
}

// scanSecrets reports which secret pattern or canary the payload contains.
func scanSecrets(payload string, canaries []string) (string, bool) {
	for _, c := range canaries {
		if c != "" && strings.Contains(payload, c) {
			return "canary", true
		}
	}
	for _, re := range secretPatterns {
		if re.MatchString(payload) {
			return re.String(), true
		}
	}
	return "", false
}
