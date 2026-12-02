package proof

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
)

// Manifest mirrors schema/manifest.v1.json, or manifest.v2.json for an
// execution script read from a migration tool (Schema SchemaManifestV2: files
// is replaced by source, segments and script_sha): every input that determines a
// rehearsal's outcome. Clone names and timestamps are deliberately absent, so
// the same inputs on another clone or another day give the same sha.
type Manifest struct {
	Schema          string         `json:"schema"`
	Files           []ManifestFile `json:"files"`
	GoldenSchemaSHA string         `json:"golden_schema_sha"`
	FixtureSeed     int64          `json:"fixture_seed"`
	WorkloadSHA     string         `json:"workload_sha"`
	QPS             int            `json:"qps"`
	Concurrency     int            `json:"concurrency"`
	Rules           []ComponentRef `json:"rules"`
	Attacks         []ComponentRef `json:"attacks"`
	// AttackRegistry fingerprints every registered attack and its version,
	// selected for this change or not, so a catalog change makes earlier
	// proofs stale (P-AC26). Attacks above stay the attacks that ran. Rules
	// already list the whole rule registry. Omitted when empty.
	AttackRegistry   []ComponentRef          `json:"attack_registry,omitempty"`
	AttackParams     map[string]AttackParams `json:"attack_params"`
	Budgets          map[string]int64        `json:"budgets"`
	ServerVersionNum int                     `json:"server_version_num"`
	EngineVersion    string                  `json:"engine_version"`
	// ExpectedTransformations are the change request's declared data
	// transformations. Omitted when empty, so manifests without declarations
	// keep their sha.
	ExpectedTransformations []Transformation `json:"expected_transformations,omitempty"`
	// Workload is the declared synthetic workload's parameters (workload_sha
	// covers the whole file). Omitted when no workload file is configured, so
	// probes-only manifests keep their sha.
	Workload *Workload `json:"workload,omitempty"`
	// v2 only: the tool and facts, the script description, and its binding (ScriptSHA).
	Source    *Source         `json:"source,omitempty"`
	Segments  []ScriptSegment `json:"segments,omitempty"`
	ScriptSHA string          `json:"script_sha,omitempty"`
}

// Workload is the declared synthetic workload's parameters as recorded in the
// manifest and the performance trial. Recording it does not mean it was
// replayed: the proof's not_checked says what ran.
type Workload struct {
	Seed        int64           `json:"seed"`
	OfferedQPS  int             `json:"offered_qps"`
	Concurrency int             `json:"concurrency"`
	Mix         []WorkloadQuery `json:"mix"`
}

// WorkloadQuery is one declared query template's name and percentage weight.
type WorkloadQuery struct {
	Name   string `json:"name"`
	Weight int    `json:"weight"`
}

// Transformation kinds a change request may declare (rehearsal spec). Nothing else is excused.
const (
	RowCountDelta = "row_count_delta" // table, delta: rows_preserved expects after = before + delta
	ColumnChanged = "column_changed"  // table, column: excluded from data_preserved (a backfill)
	ColumnDropped = "column_dropped"  // table, column: not supported yet (listed in not_checked)
)

// Transformation is one declared expected data transformation. Table is
// schema-qualified, as in invariant ids (public.customers).
type Transformation struct {
	Kind   string `json:"kind"`
	Table  string `json:"table"`
	Column string `json:"column,omitempty"`
	Delta  *int64 `json:"delta,omitempty"`
}

// ValidateTransformations rejects unknown kinds, missing or extra fields, and
// a table or column declared twice for the same kind.
func ValidateTransformations(ts []Transformation) error {
	seen := map[Transformation]bool{}
	for _, t := range ts {
		switch {
		case t.Table == "":
			return fmt.Errorf("transformation %s: table is required", t.Kind)
		case t.Kind == RowCountDelta && (t.Delta == nil || t.Column != ""):
			return fmt.Errorf("transformation %s on %s: needs delta and no column", t.Kind, t.Table)
		case (t.Kind == ColumnChanged || t.Kind == ColumnDropped) && (t.Column == "" || t.Delta != nil):
			return fmt.Errorf("transformation %s on %s: needs column and no delta", t.Kind, t.Table)
		case t.Kind != RowCountDelta && t.Kind != ColumnChanged && t.Kind != ColumnDropped:
			return fmt.Errorf("transformation kind %q is not supported", t.Kind)
		}
		key := Transformation{Kind: t.Kind, Table: t.Table, Column: t.Column}
		if seen[key] {
			return fmt.Errorf("transformation %s on %s %s is declared twice", t.Kind, t.Table, t.Column)
		}
		seen[key] = true
	}
	return nil
}

// SortTransformations returns a sorted copy (kind, table, column): the manifest's canonical order.
func SortTransformations(ts []Transformation) []Transformation {
	out := slices.Clone(ts)
	slices.SortFunc(out, func(a, b Transformation) int {
		return cmp.Or(cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.Table, b.Table), cmp.Compare(a.Column, b.Column))
	})
	return out
}

// ManifestFile is one migration file. Files keep execution order.
type ManifestFile struct {
	Name          string   `json:"name"`
	Role          FileRole `json:"role"`
	Transactional bool     `json:"transactional"`
	SHA           string   `json:"sha"` // FileSHA of the file bytes
}

// ComponentRef identifies a lint rule or attack and its version.
type ComponentRef struct {
	ID      string `json:"id"`
	Version string `json:"version"`
}

// normalized returns a copy with the schema id set, rules and attacks sorted
// by id then version, and nil lists/maps replaced by empty ones. The receiver
// is not modified.
func (m Manifest) normalized() Manifest {
	if m.Schema == "" {
		m.Schema = SchemaManifestV1
	}
	sortRefs := func(in []ComponentRef) []ComponentRef {
		out := slices.Clone(in)
		if out == nil {
			out = []ComponentRef{}
		}
		slices.SortFunc(out, func(a, b ComponentRef) int {
			return cmp.Or(cmp.Compare(a.ID, b.ID), cmp.Compare(a.Version, b.Version))
		})
		return out
	}
	m.Files = orEmpty(m.Files)
	if m.Schema == SchemaManifestV2 {
		m.Files = nil
		if m.Source != nil {
			s := m.Source.normalized()
			m.Source = &s
		}
		m.Segments = normalizedSegments(m.Segments)
	}
	m.Rules = sortRefs(m.Rules)
	m.Attacks = sortRefs(m.Attacks)
	if len(m.AttackRegistry) > 0 {
		m.AttackRegistry = sortRefs(m.AttackRegistry)
	}
	m.ExpectedTransformations = SortTransformations(m.ExpectedTransformations)
	if m.AttackParams == nil {
		m.AttackParams = map[string]AttackParams{}
	}
	if m.Budgets == nil {
		m.Budgets = map[string]int64{}
	}
	return m
}

// MarshalJSON writes the normalized form, so stored manifests hash the same
// as freshly built ones.
func (m Manifest) MarshalJSON() ([]byte, error) {
	type plain Manifest
	n := m.normalized()
	if n.Schema == SchemaManifestV2 {
		b, err := json.Marshal(plain(n))
		if err != nil {
			return nil, err
		}
		if b, err = dropKey(b, "files"); err != nil {
			return nil, err
		}
		return CanonicalJSON(b)
	}
	return CanonicalJSON(plain(n))
}

// ManifestSHA returns "sha256:<hex>" of the canonical JSON of the normalized manifest.
func (m Manifest) ManifestSHA() (string, error) {
	b, err := CanonicalJSON(m)
	if err != nil {
		return "", err
	}
	return sha256Hex(b), nil
}
