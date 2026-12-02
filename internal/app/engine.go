package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/pgairlock/pgairlock/internal/store"
	"github.com/pgairlock/pgairlock/pkg/proof"
	"github.com/pgairlock/pgairlock/schema"
)

// Change is a change request with its migration files, as the engine sees it.
type Change struct {
	store.Change
	Files []store.File
	// Source is the migration source of a source change (then Files is empty).
	Source *store.Source
	// AuthorFamily is the model family of the agent that authored the change,
	// as declared by the caller ("" = unknown); the adversary must differ from it.
	AuthorFamily string
}

// Finding is one lint result.
type Finding struct {
	Rule      string `json:"rule"`
	Statement int    `json:"statement"`
	Message   string `json:"message"`
}

// Engine is the port to the rehearsal engine (pkg/engine; adapter from the engine track).
type Engine interface {
	Lint(ctx context.Context, c Change) ([]Finding, error)
	// Manifest returns the engine's inputs for c: golden schema hash, fixture
	// seed, workload, rules/attacks and versions, the budget invariants it
	// will check, server version and engine version. The store overlays the
	// files and budget values it holds.
	Manifest(ctx context.Context, c Change) (proof.Manifest, error)
	// Rehearse runs c under m and returns the proof (verdict computed by code).
	Rehearse(ctx context.Context, c Change, m proof.Manifest) (proof.Proof, error)
}

// ErrEngineUnavailable is returned by UnavailableEngine.
var ErrEngineUnavailable = errors.New("app: rehearsal engine not configured")

// UnavailableEngine refuses every call. `serve` uses it until the engine
// adapter lands, so a console never shows a proof that was not measured.
type UnavailableEngine struct{}

func (UnavailableEngine) Lint(context.Context, Change) ([]Finding, error) {
	return nil, ErrEngineUnavailable
}
func (UnavailableEngine) Manifest(context.Context, Change) (proof.Manifest, error) {
	return proof.Manifest{}, ErrEngineUnavailable
}
func (UnavailableEngine) Rehearse(context.Context, Change, proof.Manifest) (proof.Proof, error) {
	return proof.Proof{}, ErrEngineUnavailable
}

// FakeEngine returns the schema example proofs (schema/examples/proof-<verdict>.json),
// bound to the change and manifest, for tests. Verdicts are queued.
type FakeEngine struct {
	// Version, when set, is reported as the engine version (EngineVersion).
	Version string

	mu     sync.Mutex
	queue  []proof.Verdict
	family string
}

// LastAuthorFamily is the author family of the last rehearsed change (tests).
func (f *FakeEngine) LastAuthorFamily() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.family
}

// EngineVersion reports f.Version; an empty version means "unversioned".
func (f *FakeEngine) EngineVersion() string { return f.Version }

// VersionedEngine is an engine that reports its version. On startup the app
// records it and, when it changed since the last start, makes every change
// with a proof stale (approval spec, P-AC26). An engine without a version
// (UnavailableEngine) skips that sweep.
type VersionedEngine interface {
	EngineVersion() string
}

// Queue appends verdicts for the next rehearsals.
func (f *FakeEngine) Queue(v ...proof.Verdict) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.queue = append(f.queue, v...)
}

func (f *FakeEngine) Lint(_ context.Context, c Change) ([]Finding, error) {
	var out []Finding
	for _, file := range c.Files {
		if strings.Contains(strings.ToUpper(string(file.Body)), "CREATE INDEX ") &&
			!strings.Contains(strings.ToUpper(string(file.Body)), "CONCURRENTLY") {
			out = append(out, Finding{Rule: "PGA001", Statement: 1, Message: "CREATE INDEX without CONCURRENTLY blocks writes"})
		}
	}
	return out, nil
}

// FakeGoldenSHA is the golden schema hash the fake engine reports.
const FakeGoldenSHA = "sha256:6e5d4c3b2a1f0e9d8c7b6a5f4e3d2c1b0a9f8e7d6c5b4a3f2e1d0c9b8a7f6e5d"

func (f *FakeEngine) Manifest(context.Context, Change) (proof.Manifest, error) {
	return proof.Manifest{
		GoldenSchemaSHA: FakeGoldenSHA, FixtureSeed: 42,
		WorkloadSHA: "sha256:1c2b3a4d5e6f708192a3b4c5d6e7f8091a2b3c4d5e6f708192a3b4c5d6e7f809",
		QPS:         200, Concurrency: 8,
		Rules:            []proof.ComponentRef{{ID: "PGA001", Version: "1"}},
		Attacks:          []proof.ComponentRef{{ID: "ATK-003", Version: "1"}, {ID: "ATK-005b", Version: "1"}},
		Budgets:          map[string]int64{"write_stall_budget.public.customer_interactions": 200},
		ServerVersionNum: 170002, EngineVersion: "fake",
	}, nil
}

func (f *FakeEngine) Rehearse(_ context.Context, c Change, m proof.Manifest) (proof.Proof, error) {
	f.mu.Lock()
	f.family = c.AuthorFamily
	if len(f.queue) == 0 {
		f.mu.Unlock()
		return proof.Proof{}, errors.New("fake engine: no verdict queued")
	}
	v := f.queue[0]
	f.queue = f.queue[1:]
	f.mu.Unlock()

	raw, err := schema.Example("proof-" + string(v) + ".json")
	if err != nil {
		return proof.Proof{}, err
	}
	var p proof.Proof
	if err := json.Unmarshal(raw, &p); err != nil {
		return proof.Proof{}, err
	}
	// Bind identities to the change (id, file names and shas, manifest) and keep
	// the example's plan: its statements and the transactional flag of the file
	// they run in, which the example's verdict depends on. The fake describes the
	// example's rehearsal, not an analysis of the change's SQL.
	p.Change.ID = fmt.Sprintf("CR-%d", c.ID)
	exampleTx := len(p.Change.Files) > 0 && p.Change.Files[0].Transactional
	p.Change.Files = nil
	forward := ""
	for _, file := range c.Files {
		cf := proof.ChangeFile{Name: file.Name, Transactional: file.Transactional, SHA: proof.FileSHA(file.Body)}
		if file.Kind == "V" {
			forward, cf.Transactional = file.Name, exampleTx
		}
		p.Change.Files = append(p.Change.Files, cf)
	}
	for i := range p.Change.Statements {
		p.Change.Statements[i].File = forward
	}
	if c.Source != nil {
		fakeScript(&p, m, exampleTx)
	}
	if p.ManifestSHA, err = m.ManifestSHA(); err != nil {
		return proof.Proof{}, err
	}
	p.Verdict = proof.ComputeVerdict(p)
	if p.Verdict != v {
		return proof.Proof{}, fmt.Errorf("fake engine: example proof-%s.json evaluates to %s after binding", v, p.Verdict)
	}
	if p.ProofDigest, err = proof.Digest(p); err != nil {
		return proof.Proof{}, err
	}
	return p, nil
}

// fakeScript makes the bound example a v2 proof of a source change: the
// manifest's source (without its facts, which the example has no invariants
// for) and script_sha, and one segment holding the example's statements in
// the example's transaction mode, written in the script's first migration file.
func fakeScript(p *proof.Proof, m proof.Manifest, tx bool) {
	origin := proof.Origin{Line: 1}
	for _, g := range m.Segments {
		for _, b := range g.Batches {
			for _, st := range b.Statements {
				if origin.Path == "" && b.Issuer == proof.IssuerMigration {
					origin = st.Origin
				}
			}
		}
	}
	var src proof.Source
	if m.Source != nil {
		src = *m.Source
	}
	src.Facts = nil
	seg := proof.ScriptSegment{Tx: tx, Savepoints: proof.SavepointsNone}
	for i := range p.Change.Statements {
		p.Change.Statements[i].File = origin.Path
		seg.Batches = append(seg.Batches, proof.ScriptBatch{Issuer: proof.IssuerMigration, SHA: proof.FileSHA([]byte(p.Change.Statements[i].SQL)),
			Statements: []proof.ScriptStatement{{N: p.Change.Statements[i].N, Origin: origin}}})
	}
	p.Schema, p.Change.Files = proof.SchemaProofV2, nil
	p.Change.Source, p.Change.Segments, p.Change.ScriptSHA = &src, []proof.ScriptSegment{seg}, m.ScriptSHA
}
