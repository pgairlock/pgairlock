package adversary

import (
	"strings"
	"testing"

	"github.com/pgairlock/pgairlock/pkg/proof"
)

// chooses005b asks for one ATK-005b run on public.orders.
const chooses005b = `{"round":1,"runs":[{"template":"ATK-005b","params":[{"name":"table","value":"public.orders"}],"cites":["O-1"]}],
"rejected":[{"template":"ATK-005a","reason":"covered by the catalog run"},{"template":"ATK-001","reason":"no previous-version query touches the plan"}],"confidence":"medium"}`

func paramsInvalid(r Result, subject, detail string) bool {
	for _, e := range r.Events {
		if e.Type == EventParamsInvalid && e.Subject == subject && strings.Contains(e.Detail, detail) {
			return true
		}
	}
	return false
}

// A-AC (R08): a template without a registered invariant is never offered to
// the model, and a run the model asks for anyway is refused, not executed.
func TestRun_TemplateWithoutInvariantNotOffered(t *testing.T) {
	cat := catalog()
	cat[2].Invariants = nil // ATK-005b
	g := &scripted{family: "openai", replies: []string{chooses005b}}
	res, ex := runWith(t, g, Config{AuthorFamily: "anthropic"}, cat, baseInput(), &executor{})
	for _, tpl := range g.inputs[0].Catalog {
		if tpl.ID == "ATK-005b" {
			t.Fatal("ATK-005b has no registered invariant but was offered to the model")
		}
	}
	for _, p := range ex.executed {
		if p.Template == "ATK-005b" {
			t.Fatalf("ATK-005b without a registered invariant was executed: %+v", p)
		}
	}
	if !paramsInvalid(res, "ATK-005b", "no registered invariant") {
		t.Fatalf("no attack_params_invalid event for ATK-005b: %+v", res.Events)
	}

	// An invariant registered for another subject only is no invariant for this one.
	cat = catalog()
	cat[2].Invariants = map[string]string{"public.orders": ""}
	g = &scripted{family: "openai", replies: []string{chooses005b}}
	if _, ex := runWith(t, g, Config{AuthorFamily: "anthropic"}, cat, baseInput(), &executor{}); len(ex.executed) != 2 {
		t.Fatalf("an empty registered invariant counted: executed %+v", ex.executed)
	}
}

// R08: only the template's invariant decides. An executed run whose result
// names no invariant, or another one, is refused: not recorded, never green.
func TestRun_ResultWithoutRegisteredInvariantRefused(t *testing.T) {
	for name, inv := range map[string]string{"empty": "", "other": "index_valid.public.orders"} {
		t.Run(name, func(t *testing.T) {
			ex := &executor{invariant: func(p Planned, registered string) string {
				if p.Origin == proof.OriginAdversary {
					return inv
				}
				return registered
			}}
			g := &scripted{family: "openai", replies: []string{honest}}
			res, ex := runWith(t, g, Config{AuthorFamily: "anthropic"}, catalog(), baseInput(), ex)
			if len(ex.executed) != 3 {
				t.Fatalf("executed %+v", ex.executed)
			}
			for _, a := range res.Attacks {
				if a.Origin == proof.OriginAdversary {
					t.Fatalf("a run naming invariant %q instead of read_stall_budget.public.orders was recorded: %+v", inv, a)
				}
			}
			if len(res.Attacks) != 2 || !paramsInvalid(res, "ADV-1", "read_stall_budget.public.orders") {
				t.Fatalf("attacks %+v events %+v", res.Attacks, res.Events)
			}
		})
	}
	// Catalog runs executed by Run are held to the same rule.
	ex := &executor{invariant: func(p Planned, registered string) string {
		if p.Template == "ATK-001" {
			return ""
		}
		return registered
	}}
	res, _ := runWith(t, nil, Config{}, catalog(), baseInput(), ex)
	if len(res.Attacks) != 1 || res.Attacks[0].ID != "ATK-005a" || !paramsInvalid(res, "ATK-001", "old_app_queries_ok") {
		t.Fatalf("catalog run without its invariant: attacks %+v events %+v", res.Attacks, res.Events)
	}
}

// T27.1: a well-formed table that is not a plan subject is refused by the
// template's schema (not by the SQL filter) and nothing executes.
func TestRun_ForeignTableRefused(t *testing.T) {
	foreign := `{"round":1,"runs":[{"template":"ATK-005b","params":[{"name":"table","value":"public.users"}],"cites":["O-1"]}],
"rejected":[{"template":"ATK-005a","reason":"covered by the catalog run"},{"template":"ATK-001","reason":"no previous-version query touches the plan"}],"confidence":"medium"}`
	g := &scripted{family: "openai", replies: []string{foreign}}
	res, ex := run(t, g, Config{AuthorFamily: "anthropic"}, baseInput())
	if len(ex.executed) != 2 {
		t.Fatalf("a run on a foreign table executed: %+v", ex.executed)
	}
	if !paramsInvalid(res, "ATK-005b", "do not match ATK-005b") {
		t.Fatalf("no schema refusal for the foreign table: %+v", res.Events)
	}
	if paramsInvalid(res, "ATK-005b", "SQL-like") {
		t.Fatal("public.users must be refused by the template schema, not the SQL filter")
	}
}
