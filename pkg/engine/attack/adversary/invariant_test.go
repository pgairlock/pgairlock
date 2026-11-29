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
// names no invariant, or another one, is not dropped (that could hide a broke
// result): it is kept, never held, and an otherwise green proof is not green.
func TestRun_ResultWithoutRegisteredInvariantNeverGreen(t *testing.T) {
	if verdict(t, nil) != proof.VerdictGreen {
		t.Fatal("the base proof must be green")
	}
	for name, c := range map[string]struct {
		inv    string
		status proof.AttackStatus
	}{
		"empty, held": {"", proof.AttackHeld}, "other, held": {"index_valid.public.orders", proof.AttackHeld},
		"empty, broke": {"", proof.AttackBroke}, "other, broke": {"index_valid.public.orders", proof.AttackBroke},
	} {
		t.Run(name, func(t *testing.T) {
			ex := &executor{status: map[string]proof.AttackStatus{"ADV-1": c.status}, invariant: func(p Planned, registered string) string {
				if p.Origin == proof.OriginAdversary {
					return c.inv
				}
				return registered
			}}
			g := &scripted{family: "openai", replies: []string{honest}}
			res, ex := runWith(t, g, Config{AuthorFamily: "anthropic"}, catalog(), baseInput(), ex)
			if len(ex.executed) != 3 || len(res.Attacks) != 3 || !paramsInvalid(res, "ADV-1", "read_stall_budget.public.orders") {
				t.Fatalf("attacks %+v events %+v", res.Attacks, res.Events)
			}
			adv := res.Attacks[2]
			if adv.ID != "ADV-1" || adv.Status == proof.AttackHeld || adv.Invariant == "" || len(adv.Evidence) == 0 {
				t.Fatalf("the refused run must be kept with its evidence, not held: %+v", adv)
			}
			if c.status == proof.AttackBroke && adv.Status != proof.AttackBroke {
				t.Fatalf("a broke result was downgraded: %+v", adv)
			}
			if v := verdict(t, []proof.Attack{adv}); v == proof.VerdictGreen {
				t.Fatalf("green proof plus a run without its registered invariant is %s", v)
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
	if len(res.Attacks) != 2 || res.Attacks[1].ID != "ATK-001" || res.Attacks[1].Status != proof.AttackInconclusive ||
		!paramsInvalid(res, "ATK-001", "old_app_queries_ok") {
		t.Fatalf("catalog run without its invariant: attacks %+v events %+v", res.Attacks, res.Events)
	}
}

// Every subject the template's schema permits needs a registered invariant
// before the template is offered.
func TestRun_InvariantForEverySubjectTheSchemaPermits(t *testing.T) {
	cat := catalog()
	cat[2].Invariants = map[string]string{"public.users": "write_stall_budget.public.users"} // schema permits public.orders
	g := &scripted{family: "openai", replies: []string{chooses005b}}
	res, ex := runWith(t, g, Config{AuthorFamily: "anthropic"}, cat, baseInput(), &executor{})
	for _, tpl := range g.inputs[0].Catalog {
		if tpl.ID == "ATK-005b" {
			t.Fatal("ATK-005b offered without an invariant for public.orders")
		}
	}
	if len(ex.executed) != 2 || !paramsInvalid(res, "ATK-005b", "no registered invariant") {
		t.Fatalf("executed %+v events %+v", ex.executed, res.Events)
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
