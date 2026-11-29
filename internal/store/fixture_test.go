//go:build integration

package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/pgairlock/pgairlock/internal/policy"
	"github.com/pgairlock/pgairlock/internal/store/storetest"
	"github.com/pgairlock/pgairlock/pkg/proof"
)

const (
	goldenSHA = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	budgetKey = "write_stall_budget.public.t"
)

func shaOf(c byte) string { return "sha256:" + strings.Repeat(string(c), 64) }

// fx is the shared fixture: team A (developer D, DBAs B and B2), team B (DBA BB),
// projects PA and PA2 in team A, PB in team B, a lab_target environment per project.
type fx struct {
	s             *Store
	ctx           context.Context
	teamA, teamB  Team
	D, B, B2, BB  User
	PA, PA2, PB   Project
	envA, envA2   Connection
	envB, goldenA Connection
	agentOfB      Token // agent:propose token owned by DBA B, project PA
	agentOfD      Token // agent:propose token owned by developer D, project PA
}

var admin = Actor{Kind: ActorAdminCLI, Name: "admin_cli:test"}

func newFx(t *testing.T) *fx {
	t.Helper()
	ctx := context.Background()
	dsn := storetest.NewDatabase(t)
	if err := Migrate(ctx, dsn); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	s, err := Open(ctx, dsn, Options{Sealer: mustSealer(t)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	f := &fx{s: s, ctx: ctx}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	var e error
	f.teamA, e = s.CreateTeam(ctx, admin, "team-a")
	must(e)
	f.teamB, e = s.CreateTeam(ctx, admin, "team-b")
	must(e)
	for _, u := range []struct {
		p    *User
		mail string
		team Team
		role string
	}{
		{&f.D, "d@a.test", f.teamA, RoleDeveloper},
		{&f.B, "b@a.test", f.teamA, RoleDBA},
		{&f.B2, "b2@a.test", f.teamA, RoleDBA},
		{&f.BB, "bb@b.test", f.teamB, RoleDBA},
	} {
		*u.p, e = s.CreateUser(ctx, admin, u.mail, "argon2id$test")
		must(e)
		must(s.AddMember(ctx, admin, u.p.ID, u.team.ID, u.role))
	}
	f.PA, e = s.CreateProject(ctx, admin, f.teamA.ID, "pa")
	must(e)
	f.PA2, e = s.CreateProject(ctx, admin, f.teamA.ID, "pa2")
	must(e)
	f.PB, e = s.CreateProject(ctx, admin, f.teamB.ID, "pb")
	must(e)
	conn := func(p Project, env, kind string) Connection {
		c, err := s.CreateConnection(ctx, admin, ConnectionInput{ProjectID: p.ID, Env: env, Kind: kind,
			DSN: "postgres://app:s3cret@db.internal:5432/" + env, SystemIdentifier: "7300000000000" + env})
		must(err)
		return c
	}
	f.envA = conn(f.PA, "staging", KindLabTarget)
	f.goldenA = conn(f.PA, "golden", KindLabGolden)
	f.envA2 = conn(f.PA2, "staging", KindLabTarget)
	f.envB = conn(f.PB, "staging", KindLabTarget)
	for _, p := range []Project{f.PA, f.PA2, f.PB} {
		must(s.SetBudget(ctx, admin, p.ID, budgetKey, 200))
	}
	f.agentOfB, e = s.CreateToken(ctx, admin, TokenInput{OwnerID: f.B.ID, ProjectID: f.PA.ID, Scope: ScopeAgentPropose,
		Name: "b-agent", Hash: []byte("hash-b-agent"), ExpiresAt: time.Now().Add(time.Hour)})
	must(e)
	f.agentOfD, e = s.CreateToken(ctx, admin, TokenInput{OwnerID: f.D.ID, ProjectID: f.PA.ID, Scope: ScopeAgentPropose,
		Name: "d-agent", Hash: []byte("hash-d-agent"), ExpiresAt: time.Now().Add(time.Hour)})
	must(e)
	return f
}

func userActor(u User) Actor { return Actor{Kind: ActorUser, UserID: u.ID} }
func tokenActor(tk Token) Actor {
	return Actor{Kind: ActorToken, UserID: tk.OwnerID, TokenID: tk.ID, TokenProject: tk.ProjectID, Agent: tk.Scope == ScopeAgentPropose}
}

var vFile = File{Kind: "V", Name: "V2__idx.sql", Body: []byte("CREATE INDEX CONCURRENTLY i ON public.t (a);"), Transactional: false}

// manifestFor builds the manifest a rehearsal of cr would record now.
func (f *fx) manifestFor(t *testing.T, c Change) proof.Manifest {
	t.Helper()
	m, err := f.s.CurrentManifest(f.ctx, c.ID, baseManifest())
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func baseManifest() proof.Manifest {
	return proof.Manifest{
		GoldenSchemaSHA: goldenSHA, FixtureSeed: 42, WorkloadSHA: shaOf('b'), QPS: 200, Concurrency: 4,
		Rules:   []proof.ComponentRef{{ID: "PGA001", Version: "1"}},
		Attacks: []proof.ComponentRef{{ID: "ATK-003", Version: "1"}},
		Budgets: map[string]int64{budgetKey: 0}, ServerVersionNum: 170002, EngineVersion: "0.1.0",
	}
}

// makeProof builds a proof with the requested verdict for manifest m.
func makeProof(t *testing.T, crID int64, m proof.Manifest, v proof.Verdict) proof.Proof {
	t.Helper()
	f64 := func(x float64) *proof.Number { n := proof.NumberFromFloat(x); return &n } // lossless JSON numbers (#41)
	budget := m.Budgets[budgetKey]
	stall := 40.0
	invStatus := proof.StatusHeld
	atkStatus := proof.AttackHeld
	switch v {
	case proof.VerdictRed:
		stall, invStatus = float64(budget)+1000, proof.StatusBroken
	case proof.VerdictAmber:
		atkStatus = proof.AttackInconclusive
	}
	mSHA, err := m.ManifestSHA()
	if err != nil {
		t.Fatal(err)
	}
	// The proof describes the change's current files, as recorded in the manifest.
	var files []proof.ChangeFile
	forward := vFile.Name
	for _, mf := range m.Files {
		files = append(files, proof.ChangeFile{Name: mf.Name, SHA: mf.SHA})
		if mf.Role == proof.RoleForward {
			forward = mf.Name
		}
	}
	p := proof.Proof{
		Schema: proof.SchemaProofV1, ManifestSHA: mSHA, Label: proof.Label,
		Change: proof.Change{ID: fmt.Sprintf("CR-%d", crID), Files: files,
			Statements: []proof.Statement{{File: forward, N: 1, SQL: string(vFile.Body), Lock: "SHARE UPDATE EXCLUSIVE",
				Operation: "create_index_concurrently", Subjects: []string{"public.t"},
				Requires: []string{"write_stall_budget", "ATK-003"}}}},
		Trials: []proof.Trial{{Kind: proof.TrialPerformance, Clone: "pgairlock_clone_x", MigrationCompleted: true,
			WorkloadSHA: m.WorkloadSHA, OfferedQPS: f64(200), CompletedQPS: f64(199), ObservationIDs: []string{"O-1", "O-2", "O-3", "O-4", "O-5"}}},
		Observations: []proof.Observation{
			{ID: "O-1", Type: "probe_stall_ms", Probe: proof.ProbeWrite, Subject: "public.t", Value: f64(stall),
				ScheduledAt: "2026-11-28T10:00:00Z", StartedAt: "2026-11-28T10:00:00Z", SHA: shaOf('4')},
			{ID: "O-2", Type: "invalid_indexes_after_repair", Subject: "public.t", Value: f64(0),
				ScheduledAt: "2026-11-28T10:00:05Z", StartedAt: "2026-11-28T10:00:05Z", SHA: shaOf('5')},
			// Migration outcome (pkg/proof verifies migration_completed against it).
			{ID: "O-3", Type: proof.ObsMigrationPlanned, Subject: vFile.Name, Value: f64(1),
				ScheduledAt: "2026-11-28T10:00:01Z", StartedAt: "2026-11-28T10:00:01Z", SHA: shaOf('6')},
			{ID: "O-4", Type: proof.ObsMigrationExecuted, Subject: vFile.Name, Value: f64(1),
				ScheduledAt: "2026-11-28T10:00:01Z", StartedAt: "2026-11-28T10:00:01Z", SHA: shaOf('6')},
			{ID: "O-5", Type: proof.ObsMigrationSQLState, Subject: proof.SQLStateSuccess, Value: f64(1),
				ScheduledAt: "2026-11-28T10:00:01Z", StartedAt: "2026-11-28T10:00:01Z", SHA: shaOf('6')},
		},
		Invariants: []proof.Invariant{{ID: budgetKey, Required: true, BudgetMS: &budget, Status: invStatus, Evidence: []string{"O-1"}}},
		Attacks: []proof.Attack{{ID: "ATK-003", Origin: proof.OriginCatalog, Params: proof.AttackParams{"cancel_after_ms": 50},
			Status: atkStatus, Invariant: "no_invalid_index.public.t", Evidence: []string{"O-2"}, Report: "cancelled and repaired"}},
	}
	p.Verdict = v
	if got, reasons := proof.Evaluate(p); got != v {
		t.Fatalf("fixture proof is %s, want %s: %v", got, v, reasons)
	}
	p.ProofDigest, err = proof.Digest(p)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// rehearsed creates a change authored by author and drives it to rehearsed_<v>.
func (f *fx) rehearsed(t *testing.T, author Actor, v proof.Verdict) (Change, proof.Proof) {
	t.Helper()
	c, err := f.s.CreateChange(f.ctx, author, ChangeInput{ProjectID: f.PA.ID, Title: "idx", Files: []File{vFile}})
	if err != nil {
		t.Fatal(err)
	}
	if c, err = f.s.LintChange(f.ctx, author, c.ID, c.Version); err != nil {
		t.Fatal(err)
	}
	return f.rehearse(t, author, c, v)
}

func (f *fx) rehearse(t *testing.T, actor Actor, c Change, v proof.Verdict) (Change, proof.Proof) {
	t.Helper()
	m := f.manifestFor(t, c)
	p := makeProof(t, c.ID, m, v)
	c, err := f.s.RecordProof(f.ctx, actor, c.ID, c.Version, p, m)
	if err != nil {
		t.Fatal(err)
	}
	return c, p
}

func approveReq(c Change, p proof.Proof, env Connection) DecisionRequest {
	return DecisionRequest{Action: policy.Approve, ChangeID: c.ID, ProofDigest: p.ProofDigest, ManifestSHA: p.ManifestSHA,
		EnvironmentID: env.ID, ExpectedFromSchemaSHA: goldenSHA, ExpectedVersion: c.Version}
}

func wantCode(t *testing.T, err error, code string) {
	t.Helper()
	var pe *policy.Error
	if !errors.As(err, &pe) || pe.Code != code {
		t.Fatalf("error = %v, want policy %s", err, code)
	}
}

func (f *fx) status(t *testing.T, id int64) policy.Status {
	t.Helper()
	c, err := f.s.GetChange(f.ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	return c.Status
}
