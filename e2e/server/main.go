//go:build e2etest

// Command server is the browser E2E test server: the real REST API and the
// embedded console (build with -tags 'e2etest webdist'), with the fake
// rehearsal engine and a seeded state database. It is a separate test binary:
// `pgairlock serve` never uses a fake engine.
//
//	E2E_PASSWORD=… go run -tags 'e2etest webdist' ./e2e/server -database-url … -seed-out e2e/.seed.json
//
// A rehearsal's verdict comes from a "-- e2e:verdict=red|amber|green" comment
// in the forward migration (default green): the proofs are the schema's
// example proofs bound to the change, not measurements.
package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"regexp"
	"time"

	"github.com/pgairlock/pgairlock/internal/api"
	"github.com/pgairlock/pgairlock/internal/app"
	"github.com/pgairlock/pgairlock/internal/auth"
	"github.com/pgairlock/pgairlock/internal/store"
	"github.com/pgairlock/pgairlock/pkg/proof"
	"github.com/pgairlock/pgairlock/web"
)

// verdictEngine picks each rehearsal's verdict from a comment in the migration.
type verdictEngine struct{ *app.FakeEngine }

var marker = regexp.MustCompile(`--\s*e2e:verdict=(red|amber|green)`)

func (e verdictEngine) Rehearse(ctx context.Context, c app.Change, m proof.Manifest) (proof.Proof, error) {
	v := proof.VerdictGreen
	for _, f := range c.Files {
		if mm := marker.FindSubmatch(f.Body); mm != nil && f.Kind == "V" {
			v = proof.Verdict(mm[1])
		}
	}
	e.Queue(v)
	return e.FakeEngine.Rehearse(ctx, c, m)
}

// The lock budget the fake engine's example proofs evaluate (internal/app FakeEngine.Manifest).
const (
	fakeBudgetKey = "write_stall_budget.public.customer_interactions"
	fakeBudgetMS  = 200
)

// Seed is what the tests read (the ids the database assigned).
type Seed struct {
	Projects      map[string]int64  `json:"projects"`
	Users         map[string]string `json:"users"` // role key → email
	ForeignChange string            `json:"foreign_change"`
	EnvironmentA  int64             `json:"environment_a"`
}

func main() {
	addr := flag.String("addr", "127.0.0.1:8081", "listen address (loopback only)")
	dsn := flag.String("database-url", os.Getenv("PGAIRLOCK_DATABASE_URL"), "empty state database")
	seedOut := flag.String("seed-out", "e2e/.seed.json", "where to write the seeded ids")
	flag.Parse()
	pw := os.Getenv("E2E_PASSWORD")
	if pw == "" || *dsn == "" {
		log.Fatal("E2E_PASSWORD and -database-url are required")
	}
	if host, _, err := net.SplitHostPort(*addr); err != nil || (host != "127.0.0.1" && host != "localhost") {
		log.Fatal("the E2E server listens on loopback only")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := store.Migrate(ctx, *dsn); err != nil {
		log.Fatal(err)
	}
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	sealer, _ := store.NewAESSealer(key)
	st, err := store.Open(ctx, *dsn, store.Options{Sealer: sealer})
	if err != nil {
		log.Fatal(err)
	}
	defer st.Close()
	seed, err := seedDB(ctx, st, pw)
	if err != nil {
		log.Fatal("seed: ", err)
	}
	b, _ := json.MarshalIndent(seed, "", "  ")
	if err := os.WriteFile(*seedOut, b, 0o600); err != nil {
		log.Fatal(err)
	}
	if web.Dist() == nil {
		log.Fatal("build with -tags 'e2etest webdist' (the console must be embedded)")
	}
	srv := &http.Server{Addr: *addr, ReadHeaderTimeout: 10 * time.Second,
		Handler: api.New(app.New(st, verdictEngine{&app.FakeEngine{}}), api.Options{Web: web.Dist(), InsecureCookies: true}).Handler()}
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(sctx)
	}()
	fmt.Println("e2e server ready on http://" + *addr)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}

func seedDB(ctx context.Context, st *store.Store, pw string) (Seed, error) {
	admin := store.Actor{Kind: store.ActorAdminCLI, Name: "admin_cli:e2e"}
	hash, err := auth.HashPassword(pw)
	if err != nil {
		return Seed{}, err
	}
	s := Seed{Projects: map[string]int64{}, Users: map[string]string{
		"developer": "dev@a.test", "dba": "dba@a.test", "dbaB": "dba@b.test"}}
	teamA, err := st.CreateTeam(ctx, admin, "payments")
	if err != nil {
		return s, err
	}
	teamB, err := st.CreateTeam(ctx, admin, "billing")
	if err != nil {
		return s, err
	}
	users := map[string]store.User{}
	for key, team := range map[string]store.Team{"developer": teamA, "dba": teamA, "dbaB": teamB} {
		u, err := st.CreateUser(ctx, admin, s.Users[key], hash)
		if err != nil {
			return s, err
		}
		role := store.RoleDBA
		if key == "developer" {
			role = store.RoleDeveloper
		}
		if err := st.AddMember(ctx, admin, u.ID, team.ID, role); err != nil {
			return s, err
		}
		users[key] = u
	}
	pa, err := st.CreateProject(ctx, admin, teamA.ID, "orders")
	if err != nil {
		return s, err
	}
	pb, err := st.CreateProject(ctx, admin, teamB.ID, "invoices")
	if err != nil {
		return s, err
	}
	// A second team A project for tests that change manifest inputs (a budget change stales every
	// proof of its project, so it must not run against the project the approval tests use).
	pa2, err := st.CreateProject(ctx, admin, teamA.ID, "ledger")
	if err != nil {
		return s, err
	}
	s.Projects["a"], s.Projects["a2"], s.Projects["b"] = pa.ID, pa2.ID, pb.ID
	// The fake engine's proofs check this budget; a proof's budgets must be the
	// project's (manifest) budgets, so the projects need it configured.
	for _, id := range []int64{pa.ID, pa2.ID} {
		if err := st.SetBudget(ctx, admin, id, fakeBudgetKey, fakeBudgetMS); err != nil {
			return s, err
		}
	}
	env, err := st.CreateConnection(ctx, admin, store.ConnectionInput{ProjectID: pa.ID, Env: "staging", Kind: store.KindLabTarget,
		DSN: "postgres://app:not-a-real-password@staging.invalid/orders", SystemIdentifier: "7300000000000000001"})
	if err != nil {
		return s, err
	}
	s.EnvironmentA = env.ID
	foreign, err := st.CreateChange(ctx, store.Actor{Kind: store.ActorUser, UserID: users["dbaB"].ID}, store.ChangeInput{
		ProjectID: pb.ID, Title: "Team B private change",
		Files: []store.File{{Kind: "V", Name: "V1__b.sql", Body: []byte("ALTER TABLE public.invoices ADD COLUMN note text;"), Transactional: true}}})
	if err != nil {
		return s, err
	}
	s.ForeignChange = fmt.Sprintf("CR-%d", foreign.ID)
	return s, nil
}
