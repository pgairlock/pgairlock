//go:build integration

package rehearse_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/pgairlock/pgairlock/lab/golden"
	"github.com/pgairlock/pgairlock/pkg/engine/clone"
	"github.com/pgairlock/pgairlock/pkg/engine/rehearse"
	"github.com/pgairlock/pgairlock/pkg/llm"
	"github.com/pgairlock/pgairlock/pkg/proof"
)

// scriptedModel answers with a fixed output after an optional delay, or fails,
// and may run a hook before answering.
type scriptedModel struct {
	delay  time.Duration
	answer string
	err    error
	before func()
	calls  int
}

func (m *scriptedModel) ModelFamily() string { return "openai" }
func (m *scriptedModel) Complete(ctx context.Context, task string, _ llm.Input, _ string, _ []byte) (llm.Completion, error) {
	m.calls++
	if m.before != nil {
		m.before()
	}
	select {
	case <-time.After(m.delay):
	case <-ctx.Done():
		return llm.Completion{}, ctx.Err()
	}
	if m.err != nil {
		return llm.Completion{}, m.err
	}
	c := proof.Number("0.0001")
	return llm.Completion{JSON: json.RawMessage(m.answer), CostUSD: 0.0001,
		Run: proof.Run{Kind: task, Provider: "fake", Model: "openai/fake-1", ConfigSHA: "sha256:" + strings.Repeat("f", 64), CostUSD: &c}}, nil
}

const advATK005a = `{"round":1,"runs":[{"template":"ATK-005a","params":[{"name":"table","value":"public.customer_interactions"},{"name":"hold_ms","value":1500}],"cites":[]}],"rejected":[],"confidence":"medium"}`

const advSQL = "SET lock_timeout = '50ms';\nALTER TABLE customer_interactions ADD COLUMN note text;\n"

func advRun(t *testing.T, a *pgx.Conn, cr string, model *scriptedModel) (rehearse.Result, error) {
	t.Helper()
	return rehearse.Run(context.Background(), rehearse.Options{
		Admin: a, Roles: roles(t, a), Template: golden.TestOptions.Database, ChangeID: cr, FixtureSeed: int64(golden.TestOptions.Seed),
		Forward: rehearse.File{Name: "V3__col.sql", SQL: advSQL}, HoldMS: 1500,
		Adversary: &rehearse.AdversaryOptions{Model: model, Label: "fake:openai/fake-1", AuthorFamily: "anthropic"},
		Lease: func(c *clone.Config) { // a short lease (3 s; shorter lost the lease between steps on slow CI runners): a model call outlasts it unless it heartbeats
			c.TTL, c.TakeoverWait = 3*time.Second, 4*time.Second
		},
	})
}

func notChecked(p proof.Proof, prefix string) bool {
	for _, nc := range p.NotChecked {
		if strings.HasPrefix(nc.What, prefix) {
			return true
		}
	}
	return false
}

// A model call longer than the lease TTL keeps the lease (it runs as a lease
// step that heartbeats), so the run the model then picks still executes.
func TestRehearse_SlowAdversaryKeepsTheLease(t *testing.T) {
	a := admin(t, golden.TestOptions)
	model := &scriptedModel{delay: 9 * time.Second, answer: advATK005a}
	res, err := advRun(t, a, "CR-SLOW", model)
	if err != nil {
		t.Fatalf("a slow model call lost the rehearsal: %v", err)
	}
	found := false
	for _, at := range res.Proof.Attacks {
		found = found || (at.ID == "ADV-1" && len(at.Evidence) > 0)
	}
	if !found {
		t.Fatalf("ADV-1 did not run after the slow call: %+v", res.Proof.Attacks)
	}
}

// A run the adversary picked that cannot execute (its clone name is taken)
// becomes an event and a not_checked entry; the catalog evidence is kept.
func TestRehearse_FailedAdversaryRunKeepsTheProof(t *testing.T) {
	a := admin(t, golden.TestOptions)
	var taken []string
	model := &scriptedModel{answer: advATK005a, before: func() {
		// Take the names the adversary run's clone can get, so CREATE DATABASE fails.
		for n := 1; n <= 40; n++ {
			name := fmt.Sprintf("%scrfail_atk005a_%d", clone.Prefix, n)
			if _, err := a.Exec(context.Background(), "CREATE DATABASE "+pgx.Identifier{name}.Sanitize()); err == nil {
				taken = append(taken, name)
			}
		}
	}}
	t.Cleanup(func() {
		for _, n := range taken {
			_, _ = a.Exec(context.Background(), "DROP DATABASE IF EXISTS "+pgx.Identifier{n}.Sanitize()+" WITH (FORCE)")
		}
	})
	res, err := advRun(t, a, "CR-FAIL", model)
	if err != nil {
		t.Fatalf("a failed adversary run discarded the proof: %v", err)
	}
	p := res.Proof
	if !notChecked(p, "adversary run ADV-1") {
		t.Fatalf("no not_checked entry for the failed run: %+v", p.NotChecked)
	}
	catalog := false
	for _, at := range p.Attacks {
		catalog = catalog || (at.ID == "ATK-005a" && at.Origin == proof.OriginCatalog)
		if at.ID == "ADV-1" {
			t.Fatalf("a run that did not execute is in the proof: %+v", at)
		}
	}
	if !catalog {
		t.Fatalf("catalog evidence lost: %+v", p.Attacks)
	}
	if got := proof.ComputeVerdict(p); got != p.Verdict {
		t.Fatalf("stored verdict %s, computed %s", p.Verdict, got)
	}
}

// An adversary that ends early (here a transport error) leaves one
// informational not_checked entry; the verdict is unchanged by it.
func TestRehearse_AdversaryEndingEarlyIsNotChecked(t *testing.T) {
	a := admin(t, golden.TestOptions)
	model := &scriptedModel{err: errors.New("connection reset by peer")}
	res, err := advRun(t, a, "CR-EARLY", model)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, nc := range res.Proof.NotChecked {
		if strings.HasPrefix(nc.What, "adversary ended early") {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("want one 'adversary ended early' entry, got %d: %+v", n, res.Proof.NotChecked)
	}
}
