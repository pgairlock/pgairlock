package proof

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// Schema identifiers of an execution script read from a migration tool's
// layout (migration sources spec, "Contracts"). A single pgairlock file keeps
// writing v1.
const (
	SchemaProofV2    = "pgairlock.proof/v2"
	SchemaManifestV2 = "pgairlock.manifest/v2"
)

// Issuers and savepoint modes of the script description.
const (
	IssuerMigration        = "migration"
	IssuerTool             = "tool"
	SavepointsNone         = "none"
	SavepointsPerMigration = "per_migration"
)

// Fact kinds (pkg/engine/source). Any other kind is unknown and amber.
const (
	FactUnreproduced = "unreproduced"
	FactDeclared     = "declared"
)

// Observation types and invariant kinds of source facts. Each fact is one
// observation (subject FactSubject) and one required invariant of that subject:
//   - source_semantics_declared: a fact the user declared; never verified (amber);
//   - source_semantics_unreproduced: a fact the rehearsal does not reproduce (amber);
//   - tool_runner_completes: the tool's runner is known never to finish the
//     migration (tool_runner_hang observation; value = the statement that waits): red.
const (
	ObsSourceFact          = "source_fact"
	ObsToolRunnerHang      = "tool_runner_hang"
	InvSourceDeclared      = "source_semantics_declared"
	InvSourceUnreproduced  = "source_semantics_unreproduced"
	InvToolRunnerCompletes = "tool_runner_completes"
)

// FlywayTransactionalLock is the Flyway fact recorded for a non-transactional
// migration under postgresql.transactional.lock=true (the default).
const FlywayTransactionalLock = "flyway.postgresql.transactional.lock"

// runnerHangs explains, per fact name, why the runner never finishes and how to fix it.
var runnerHangs = map[string]string{
	FlywayTransactionalLock: "Flyway (postgresql.transactional.lock=true, the default) keeps its lock transaction open on a second " +
		"connection while this non-transactional migration runs, and CREATE INDEX CONCURRENTLY or REINDEX CONCURRENTLY waits for that transaction " +
		"forever (verified with Flyway 13.13.0); set flyway.postgresql.transactional.lock=false",
}

// Source mirrors manifest.v2.json#/$defs/source: the tool and the facts that
// decide the script's semantics.
type Source struct {
	Tool          string            `json:"tool"`
	ToolVersion   string            `json:"tool_version"`
	VersionSource string            `json:"version_source"`
	Driver        string            `json:"driver,omitempty"`
	Config        map[string]string `json:"config"`
	Files         []SourceFile      `json:"files"`
	Pending       []string          `json:"pending"`
	Facts         []SourceFact      `json:"facts"`
}

// SourceFile is one file the adapter read.
type SourceFile struct {
	Path string `json:"path"`
	SHA  string `json:"sha"` // FileSHA of the file bytes
}

// SourceFact is a semantic fact the rehearsal does not establish by itself.
type SourceFact struct {
	Kind      string `json:"kind"`
	Name      string `json:"name"`
	Migration string `json:"migration,omitempty"`
	Path      string `json:"path,omitempty"`
	Detail    string `json:"detail"`
}

// FactSubject is the subject of a fact's observation and invariant: its name,
// and the migration it applies to after '@'.
func FactSubject(f SourceFact) string {
	if f.Migration == "" {
		return f.Name
	}
	return f.Name + "@" + f.Migration
}

// ScriptSegment is one segment: Tx when the tool sends BEGIN and COMMIT around it.
type ScriptSegment struct {
	Tx         bool          `json:"tx"`
	Savepoints string        `json:"savepoints"`
	Batches    []ScriptBatch `json:"batches"`
}

// ScriptBatch is one simple-protocol call; SHA is FileSHA of the text sent.
type ScriptBatch struct {
	Issuer     string            `json:"issuer"`
	SHA        string            `json:"sha"`
	Statements []ScriptStatement `json:"statements"`
}

// ScriptStatement is statement N of the script (change.statements[].n) and where it was written.
type ScriptStatement struct {
	N      int    `json:"n"`
	Origin Origin `json:"origin"`
}

// Origin is the file, line and migration a statement was written in.
type Origin struct {
	Path      string `json:"path"`
	Line      int    `json:"line"`
	Migration string `json:"migration"`
}

func (s Source) normalized() Source {
	if s.Config == nil {
		s.Config = map[string]string{}
	}
	s.Files, s.Pending, s.Facts = orEmpty(s.Files), orEmpty(s.Pending), orEmpty(s.Facts)
	return s
}

func normalizedSegments(segs []ScriptSegment) []ScriptSegment {
	return cloneMap(segs, func(g ScriptSegment) ScriptSegment {
		g.Batches = cloneMap(g.Batches, func(b ScriptBatch) ScriptBatch { b.Statements = orEmpty(b.Statements); return b })
		return g
	})
}

// ScriptSHA is the binding of an execution script: sha256 of the canonical
// JSON of the segments (batch text shas, order, segment and batch boundaries,
// issuers, savepoints, statement origins), the tool, its version and driver,
// source.config and every fact (declared or not).
func ScriptSHA(src Source, segs []ScriptSegment) (string, error) {
	src = src.normalized()
	b, err := CanonicalJSON(map[string]any{
		"tool": src.Tool, "tool_version": src.ToolVersion, "driver": src.Driver,
		"config": src.Config, "facts": src.Facts, "segments": normalizedSegments(segs),
	})
	if err != nil {
		return "", err
	}
	return sha256Hex(b), nil
}

// changeV2 is change in proof.v2.json: the script replaces files.
type changeV2 struct {
	Class      ChangeClass     `json:"class"`
	ID         string          `json:"id"`
	ScriptSHA  string          `json:"script_sha"`
	Source     Source          `json:"source"`
	Segments   []ScriptSegment `json:"segments"`
	Statements []Statement     `json:"statements"`
}

func (c Change) v2() changeV2 {
	var src Source
	if c.Source != nil {
		src = *c.Source
	}
	return changeV2{Class: c.Class, ID: c.ID, ScriptSHA: c.ScriptSHA, Source: src.normalized(),
		Segments: normalizedSegments(c.Segments), Statements: c.Statements}
}

// dropKey re-encodes a JSON object without key (manifest.v2 has no files).
func dropKey(b []byte, key string) ([]byte, error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	delete(m, key)
	return json.Marshal(m)
}

// place is where a statement of a v2 proof runs.
type place struct {
	seg, batch int // 1-based
	tx         bool
	implicit   bool // several statements in one call outside a transaction segment
	origin     Origin
}

// scriptPlaces maps each statement number of the script to its place.
func scriptPlaces(segs []ScriptSegment) map[int][]place {
	out := map[int][]place{}
	for i, g := range segs {
		for j, b := range g.Batches {
			for _, s := range b.Statements {
				out[s.N] = append(out[s.N], place{seg: i + 1, batch: j + 1, tx: g.Tx, implicit: !g.Tx && len(b.Statements) > 1, origin: s.Origin})
			}
		}
	}
	return out
}

// scriptStatementGaps checks a v2 statement against the script: it must run
// exactly once, from the file it names; a concurrent form PostgreSQL refuses
// in a transaction block is red in a transaction segment or an implicit one.
func scriptStatementGaps(st Statement, places map[int][]place) (red, amber []string) {
	ps := places[st.N]
	if len(ps) != 1 {
		return nil, []string{fmt.Sprintf("statement %d appears %d times in the script", st.N, len(ps))}
	}
	pl := ps[0]
	if st.File == "" {
		amber = append(amber, fmt.Sprintf("statement %d names no file", st.N))
	} else if pl.origin.Path != st.File {
		amber = append(amber, fmt.Sprintf("statement %d names file %s, but the script runs it from %s", st.N, st.File, pl.origin.Path))
	}
	where := fmt.Sprintf("a transaction block (segment %d, batch %d)", pl.seg, pl.batch)
	if pl.implicit {
		where = fmt.Sprintf("the implicit transaction of a multi-statement call (segment %d, batch %d)", pl.seg, pl.batch)
	}
	r, a := concurrentGaps(st, pl.tx || pl.implicit, where)
	return append(red, r...), append(amber, a...)
}

// factGaps: every source fact must be covered by a required invariant of a
// kind its kind allows; a fact of unknown kind is amber whatever covers it.
func factGaps(src *Source, byID map[string]Invariant) []string {
	if src == nil {
		return nil
	}
	var gaps []string
	for _, f := range src.Facts {
		kinds := []string{InvSourceUnreproduced, InvToolRunnerCompletes}
		switch f.Kind {
		case FactDeclared:
			kinds = []string{InvSourceDeclared}
		case FactUnreproduced:
		default:
			gaps = append(gaps, fmt.Sprintf("source fact %s has unknown kind %q; it is not verified", FactSubject(f), f.Kind))
		}
		if !slices.ContainsFunc(kinds, func(k string) bool { inv, ok := byID[k+"."+FactSubject(f)]; return ok && inv.Required }) {
			gaps = append(gaps, fmt.Sprintf("source fact %s (%s) is not covered by a required invariant %s.%s", FactSubject(f), f.Kind, kinds[0], FactSubject(f)))
		}
	}
	return gaps
}

// unverifiedFact is the predicate of facts the rehearsal cannot check: always amber.
func unverifiedFact(why string) predicate {
	return func(label string, ev []Observation) (red, amber []string) {
		return nil, []string{fmt.Sprintf("%s: %s", label, why)}
	}
}

// runnerCompletes is broken by every tool_runner_hang observation of its subject.
func runnerCompletes(label string, ev []Observation) (red, amber []string) {
	for _, o := range ofType(ev, ObsToolRunnerHang) {
		name, _, _ := strings.Cut(o.Subject, "@")
		why, ok := runnerHangs[name]
		if !ok {
			why = "the tool's runner never finishes this migration"
		}
		red = append(red, fmt.Sprintf("%s broken: %s (statement %s): %s", label, o.ID, o.Value, why))
	}
	// pgairlock never runs the tool's own runner, so completion is never
	// observed: without a proven hang the invariant is unobserved, never held
	// (review of #297).
	if len(red) == 0 {
		amber = append(amber, label+" unobserved: the tool's runner was not run, so its completion is not verified")
	}
	return red, amber
}
