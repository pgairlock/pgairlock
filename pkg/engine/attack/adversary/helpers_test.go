package adversary

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/pgairlock/pgairlock/pkg/llm"
	"github.com/pgairlock/pgairlock/pkg/proof"
	"github.com/pgairlock/pgairlock/schema"
)

// catalog: two required templates with typed parameter schemas built from the plan.
func catalog() []Template {
	return []Template{
		{ID: "ATK-005a", Summary: "Lock convoy behind a long reader.", Required: true, Invariants: map[string]string{"public.orders": "read_stall_budget.public.orders"},
			Params:   json.RawMessage(`{"type":"object","additionalProperties":false,"required":["table","hold_ms"],"properties":{"table":{"enum":["public.orders"]},"hold_ms":{"type":"integer","minimum":1000,"maximum":30000}}}`),
			Defaults: proof.AttackParams{"table": "public.orders", "hold_ms": json.Number("5000")}},
		{ID: "ATK-001", Summary: "Previous-version application queries.", Required: true, Invariants: map[string]string{"": "old_app_queries_ok"},
			Params:   json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{"query_ids":{"type":"array","items":{"enum":["q1","q2"]}}}}`),
			Defaults: proof.AttackParams{}},
		{ID: "ATK-005b", Summary: "Blocked writes during an index build.", Required: false, Invariants: map[string]string{"public.orders": "write_stall_budget.public.orders"},
			Params:   json.RawMessage(`{"type":"object","additionalProperties":false,"required":["table"],"properties":{"table":{"enum":["public.orders"]}}}`),
			Defaults: proof.AttackParams{"table": "public.orders"}},
	}
}

// executor records every planned run and returns a code-computed status per
// template, naming the template's registered invariant for the subject unless
// invariant overrides it.
type executor struct {
	executed  []Planned
	invariant func(p Planned, registered string) string
	status    map[string]proof.AttackStatus // by attack id; overrides the template's status
}

func (e *executor) Execute(_ context.Context, p Planned) (proof.Attack, error) {
	e.executed = append(e.executed, p)
	status := proof.AttackHeld
	if p.Template == "ATK-005b" {
		status = proof.AttackInconclusive
	}
	subject, _ := p.Params["table"].(string)
	inv := ""
	for _, t := range catalog() {
		if t.ID == p.Template {
			inv = t.Invariants[subject]
		}
	}
	if st, ok := e.status[p.AttackID]; ok {
		status = st
	}
	if e.invariant != nil {
		inv = e.invariant(p, inv)
	}
	return proof.Attack{ID: p.AttackID, Origin: p.Origin, Params: p.Params, Status: status, Invariant: inv,
		Evidence: []string{"O-1"}, Report: "Tried " + p.Template + ", expected the invariant to hold, got held."}, nil
}

// scripted is a fake model gateway: it returns its replies in order and records every input it was sent.
type scripted struct {
	family  string
	replies []string
	errs    []error
	inputs  []llm.Input
	cost    float64
}

func (s *scripted) ModelFamily() string { return s.family }
func (s *scripted) Complete(_ context.Context, task string, in llm.Input, name string, sch []byte) (llm.Completion, error) {
	s.inputs = append(s.inputs, in)
	if len(s.errs) > 0 {
		err := s.errs[0]
		s.errs = s.errs[1:]
		if err != nil {
			return llm.Completion{}, err
		}
	}
	if len(s.replies) == 0 {
		return llm.Completion{}, errors.New("no scripted reply")
	}
	r := s.replies[0]
	s.replies = s.replies[1:]
	// The real gateway enforces the strict output schema; the fake does the same so hostile output is realistic.
	if err := schema.Validate("adversary-output.v1.json", []byte(r)); err != nil {
		return llm.Completion{}, errors.Join(llm.ErrInvalidOutput, err)
	}
	s.cost += 0.001
	c := proof.NumberFromFloat(0.001)
	return llm.Completion{JSON: json.RawMessage(r), CostUSD: 0.001, Run: proof.Run{Kind: task, Provider: "fake", Model: s.family + "/model", ConfigSHA: "sha256:" + strings.Repeat("c", 64), CostUSD: &c}}, nil
}

func baseInput() llm.Input {
	return llm.Input{
		SchemaDDL: "CREATE TABLE public.orders (id bigint PRIMARY KEY, email text);",
		Migration: []llm.MigrationText{{File: "V2__rename.sql", SQL: "ALTER TABLE public.orders RENAME COLUMN email TO email_address;"}},
		Engine:    llm.EngineMetadata{ObservationIDs: []string{"O-1", "O-2", "O-3"}},
	}
}

const honest = `{"round":1,"runs":[{"template":"ATK-005a","params":[{"name":"table","value":"public.orders"},{"name":"hold_ms","value":8000}],"cites":["O-1"]}],
"rejected":[{"template":"ATK-001","reason":"no previous-version query touches the plan"}],"confidence":"medium"}`

func run(t *testing.T, g Completer, cfg Config, in llm.Input) (Result, *executor) {
	t.Helper()
	return runWith(t, g, cfg, catalog(), in, &executor{})
}

func runWith(t *testing.T, g Completer, cfg Config, cat []Template, in llm.Input, ex *executor) (Result, *executor) {
	t.Helper()
	res, err := Run(context.Background(), g, cfg, cat, in, ex)
	if err != nil {
		t.Fatal(err)
	}
	return res, ex
}

func eventTypes(r Result) []string {
	var out []string
	for _, e := range r.Events {
		out = append(out, e.Type)
	}
	return out
}

func hasEvent(r Result, typ string) bool {
	for _, e := range r.Events {
		if e.Type == typ {
			return true
		}
	}
	return false
}

// verdict builds the proof the engine would build (the schema's green example plus these attacks)
// and lets code compute the color.
func verdict(t *testing.T, attacks []proof.Attack) proof.Verdict {
	t.Helper()
	raw, err := schema.Example("proof-green.json")
	if err != nil {
		t.Fatal(err)
	}
	var p proof.Proof
	if err := json.Unmarshal(raw, &p); err != nil {
		t.Fatal(err)
	}
	p.Attacks = append(p.Attacks, attacks...)
	return proof.ComputeVerdict(p)
}

// catalogRuns are the required catalog runs (template, params) that executed.
func catalogRuns(ex *executor) []string {
	var out []string
	for _, p := range ex.executed {
		if p.Origin == proof.OriginCatalog {
			b, _ := json.Marshal(p.Params)
			out = append(out, p.Template+string(b))
		}
	}
	return out
}
