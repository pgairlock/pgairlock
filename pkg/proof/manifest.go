package proof

import (
	"cmp"
	"slices"
)

// Manifest mirrors schema/manifest.v1.json: every input that determines a
// rehearsal's outcome. Clone names and timestamps are deliberately absent, so
// the same inputs on another clone or another day give the same sha.
type Manifest struct {
	Schema           string                  `json:"schema"`
	Files            []ManifestFile          `json:"files"`
	GoldenSchemaSHA  string                  `json:"golden_schema_sha"`
	FixtureSeed      int64                   `json:"fixture_seed"`
	WorkloadSHA      string                  `json:"workload_sha"`
	QPS              int                     `json:"qps"`
	Concurrency      int                     `json:"concurrency"`
	Rules            []ComponentRef          `json:"rules"`
	Attacks          []ComponentRef          `json:"attacks"`
	AttackParams     map[string]AttackParams `json:"attack_params"`
	Budgets          map[string]int64        `json:"budgets"`
	ServerVersionNum int                     `json:"server_version_num"`
	EngineVersion    string                  `json:"engine_version"`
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
	m.Rules = sortRefs(m.Rules)
	m.Attacks = sortRefs(m.Attacks)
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
	return CanonicalJSON(plain(m.normalized()))
}

// ManifestSHA returns "sha256:<hex>" of the canonical JSON of the normalized manifest.
func (m Manifest) ManifestSHA() (string, error) {
	b, err := CanonicalJSON(m)
	if err != nil {
		return "", err
	}
	return sha256Hex(b), nil
}
