package rehearse

import (
	"errors"
	"fmt"
	"time"

	"github.com/pgairlock/pgairlock/pkg/engine/attack"
	"github.com/pgairlock/pgairlock/pkg/engine/parse"
	"github.com/pgairlock/pgairlock/pkg/engine/plan"
	"github.com/pgairlock/pgairlock/pkg/engine/script"
	"github.com/pgairlock/pgairlock/pkg/engine/source"
	"github.com/pgairlock/pgairlock/pkg/proof"
)

// buildPlan plans what the rehearsal runs: the forward file and its undo, or
// the execution script of Options.Source (no undo). A script's plan carries
// the tool as its name and script_sha as its sha, which observations cite.
func (o Options) buildPlan(popts plan.Options) (plan.Plan, *plan.Plan, error) {
	if o.Source == nil {
		pl := plan.BuildWith(parse.ParseFile(o.Forward.Name, o.Forward.SQL), popts)
		if o.Undo == nil {
			return pl, nil, nil
		}
		u := plan.BuildWith(parse.ParseFile(o.Undo.Name, o.Undo.SQL), popts)
		return pl, &u, nil
	}
	if o.Forward != (File{}) || o.Undo != nil {
		return plan.Plan{}, nil, errors.New("rehearse: a script (migration source) is rehearsed without a forward or undo file")
	}
	if len(o.Source.Script.Statements()) == 0 {
		return plan.Plan{}, nil, errors.New("rehearse: the migration source has no pending statement")
	}
	if err := o.Source.Script.Validate(); err != nil {
		return plan.Plan{}, nil, fmt.Errorf("rehearse: %w", err)
	}
	_, _, sha, err := DescribeScript(*o.Source)
	if err != nil {
		return plan.Plan{}, nil, err
	}
	pl := plan.BuildScript(o.Source.Script, popts)
	pl.File = plan.FileInfo{Name: o.Source.Source.Tool, SHA: sha}
	return pl, nil, nil
}

// sessionSchema is the schema Flyway puts first in the migration session's
// search path when it is not public, or "".
func (o Options) sessionSchema() string {
	if o.Source == nil || o.Source.Source.Tool != "flyway" || o.Source.Source.Config["defaultSchema"] == "public" {
		return ""
	}
	return o.Source.Source.Config["defaultSchema"]
}

// adversaryRuns reports whether the model adversary runs in this rehearsal.
// Its input is built from the forward file only, so a migration source is
// rehearsed without it (#307): a server with PGAIRLOCK_ADVERSARY set still
// rehearses source changes, and the proof says what was skipped.
func (o Options) adversaryRuns() bool { return o.Adversary != nil && o.Source == nil }

// adversaryNotChecked is the not_checked entry of an adversary that is on but
// skipped for a migration source, or nil.
func (o Options) adversaryNotChecked() *proof.NotChecked {
	if o.Adversary == nil || o.Source == nil {
		return nil
	}
	return &proof.NotChecked{What: "model adversary (" + o.Adversary.Label + ")",
		Why: "the adversary takes a single forward file and does not support a migration source yet; only the catalog attacks ran on this script"}
}

// DescribeScript is the script's description in the v2 manifest and proof,
// and its binding (proof.ScriptSHA). Statement numbers follow the plan's.
func DescribeScript(res source.Result) (proof.Source, []proof.ScriptSegment, string, error) {
	s := res.Source
	src := proof.Source{Tool: s.Tool, ToolVersion: s.ToolVersion, VersionSource: s.VersionSource, Driver: s.Driver,
		Config: map[string]string{}, Files: []proof.SourceFile{}, Pending: append([]string{}, s.Pending...), Facts: []proof.SourceFact{}}
	for k, v := range s.Config {
		src.Config[k] = v
	}
	for _, f := range s.Files {
		src.Files = append(src.Files, proof.SourceFile{Path: f.Path, SHA: "sha256:" + f.SHA256})
	}
	for _, f := range s.Facts {
		src.Facts = append(src.Facts, proof.SourceFact{Kind: string(f.Kind), Name: f.Name, Migration: f.Migration, Path: f.Path, Detail: f.Detail})
	}
	segs := []proof.ScriptSegment{}
	n := 0
	for _, g := range res.Script.Segments {
		sg := proof.ScriptSegment{Tx: g.Tx, Savepoints: proof.SavepointsNone, Batches: []proof.ScriptBatch{}}
		if g.Savepoints != script.SavepointsNone {
			sg.Savepoints = string(g.Savepoints)
		}
		for _, b := range g.Batches {
			pb := proof.ScriptBatch{Issuer: string(b.Issuer), SHA: proof.FileSHA([]byte(b.SQL)), Statements: []proof.ScriptStatement{}}
			for _, st := range b.Statements {
				n++
				pb.Statements = append(pb.Statements, proof.ScriptStatement{N: n,
					Origin: proof.Origin{Path: st.Origin.Path, Line: st.Origin.Line, Migration: st.Origin.Migration}})
			}
			sg.Batches = append(sg.Batches, pb)
		}
		segs = append(segs, sg)
	}
	sha, err := proof.ScriptSHA(src, segs)
	return src, segs, sha, err
}

// checkScript refuses a manifest that does not describe exactly the script
// that is about to run: its schema version, script_sha recomputed from the
// migrations, and the recorded source and segments.
func checkScript(m proof.Manifest, res *source.Result) error {
	switch {
	case res == nil && m.Schema == proof.SchemaManifestV2:
		return errors.New("rehearse: the manifest describes a migration source script, not a single file")
	case res == nil:
		return nil
	case m.Schema != proof.SchemaManifestV2:
		return fmt.Errorf("rehearse: manifest %s cannot bind a migration source script (want %s)", m.Schema, proof.SchemaManifestV2)
	case m.Source == nil:
		return errors.New("rehearse: the manifest has no script source")
	}
	src, _, sha, err := DescribeScript(*res)
	if err != nil {
		return err
	}
	if m.ScriptSHA != sha {
		return fmt.Errorf("rehearse: the migration script changed since the manifest was computed (script_sha %s, now %s)", m.ScriptSHA, sha)
	}
	recorded, err := proof.ScriptSHA(*m.Source, m.Segments)
	if err != nil {
		return err
	}
	// script_sha covers the script, tool, version, driver, config and facts;
	// the rest of the source must match too.
	rest := func(s proof.Source) string {
		return fmt.Sprintf("%q %q %v %v", s.VersionSource, s.Pending, len(s.Files), s.Files)
	}
	if recorded != sha || rest(*m.Source) != rest(src) {
		return errors.New("rehearse: the manifest's script description does not match its script_sha or the migrations")
	}
	return nil
}

// sourceFacts records each source fact as an observation and returns its
// required invariant: a declared fact is never verified
// (source_semantics_declared); Flyway's lock transaction with a CREATE INDEX
// CONCURRENTLY or REINDEX … CONCURRENTLY in a non-transactional migration never
// finishes (verified with Flyway 13.13.0: tool_runner_completes broken; DROP
// INDEX CONCURRENTLY does finish); any other fact, or a fact of an unknown kind,
// is not reproduced (source_semantics_unreproduced).
func (r *run) sourceFacts() []proof.Invariant {
	if r.o.Source == nil {
		return nil
	}
	var out []proof.Invariant
	seen := map[string]bool{}
	now := attack.Ts(time.Now())
	for _, f := range r.o.Source.Source.Facts {
		pf := proof.SourceFact{Kind: string(f.Kind), Name: f.Name, Migration: f.Migration, Path: f.Path, Detail: f.Detail}
		subject := proof.FactSubject(pf)
		kind, typ, value, status := proof.InvSourceUnreproduced, proof.ObsSourceFact, 1, proof.StatusUnobserved
		if f.Kind == source.FactDeclared {
			kind = proof.InvSourceDeclared
		}
		if f.Kind == source.FactUnreproduced && f.Name == proof.FlywayTransactionalLock {
			for _, s := range r.plan.Statements {
				if s.File == f.Path && !s.Tool && (s.Operation == plan.CreateIndexConcurrently || s.ReindexConcurrently) {
					kind, typ, value, status = proof.InvToolRunnerCompletes, proof.ObsToolRunnerHang, s.N, proof.StatusBroken
					break
				}
			}
		}
		id := kind + "." + subject
		if seen[id] {
			continue
		}
		seen[id] = true
		obs := r.b.add(proof.Observation{Type: typ, Subject: subject, Value: attack.Num(float64(value)), ScheduledAt: now, StartedAt: now, SHA: attack.SHA(pf)})
		out = append(out, proof.Invariant{ID: id, Required: true, Status: status, Evidence: []string{obs}})
	}
	return out
}
