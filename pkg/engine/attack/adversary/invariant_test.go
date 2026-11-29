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

// A required template whose invariant is not registered is not executed, but
// it never disappears: each required subject gets an inconclusive catalog
// entry, so an otherwise green proof is not green.
func TestRun_RequiredTemplateWithoutInvariantNeverGreen(t *testing.T) {
	if verdict(t, nil) != proof.VerdictGreen {
		t.Fatal("the base proof must be green")
	}
	for name, cfg := range map[string]Config{
		"Run executes the catalog": {},
		"engine catalog results":   {CatalogResults: []proof.Attack{}},
	} {
		t.Run(name, func(t *testing.T) {
			cat := catalog()
			cat[0].Invariants = nil // ATK-005a, required
			res, ex := runWith(t, nil, cfg, cat, baseInput(), &executor{})
			for _, p := range ex.executed {
				if p.Template == "ATK-005a" {
					t.Fatalf("ATK-005a without a registered invariant was executed: %+v", p)
				}
			}
			var got []proof.Attack
			for _, a := range res.Attacks {
				if a.ID == "ATK-005a" {
					got = append(got, a)
				}
			}
			if len(got) != 1 || got[0].Status != proof.AttackInconclusive || got[0].Origin != proof.OriginCatalog ||
				got[0].Params["table"] != "public.orders" || got[0].Invariant == "" || got[0].Report == "" {
				t.Fatalf("ATK-005a entries %+v", got)
			}
			if !paramsInvalid(res, "ATK-005a", "no registered invariant") {
				t.Fatalf("events %+v", res.Events)
			}
			if v := verdict(t, got); v == proof.VerdictGreen {
				t.Fatalf("green proof plus the required ATK-005a without its invariant is %s", v)
			}
		})
	}
	// A required run the engine already recorded is not duplicated.
	cat := catalog()
	cat[0].Invariants = nil
	done := proof.Attack{ID: "ATK-005a", Origin: proof.OriginCatalog, Params: proof.AttackParams{"table": "public.orders"}, Status: proof.AttackBroke,
		Invariant: "read_stall_budget.public.orders", Evidence: []string{"O-1"}, Report: "broke"}
	res, _ := runWith(t, nil, Config{CatalogResults: []proof.Attack{done}}, cat, baseInput(), &executor{})
	for _, a := range res.Attacks {
		if a.ID == "ATK-005a" {
			t.Fatalf("the engine's ATK-005a result was duplicated: %+v", res.Attacks)
		}
	}
}

// A held result the engine recorded for a required template without a
// registered invariant was not decided by one: it does not count as recorded,
// the inconclusive entry is added, and the proof is not green.
func TestRun_RequiredWithoutInvariantHeldResultNotAccepted(t *testing.T) {
	cat := catalog()
	cat[0].Invariants = nil // ATK-005a, required
	held := proof.Attack{ID: "ATK-005a", Origin: proof.OriginCatalog, Params: proof.AttackParams{"table": "public.orders"}, Status: proof.AttackHeld,
		Invariant: "read_stall_budget.public.orders", Evidence: []string{"O-1"}, Report: "held"}
	res, _ := runWith(t, nil, Config{CatalogResults: []proof.Attack{held}}, cat, baseInput(), &executor{})
	var added []proof.Attack
	for _, a := range res.Attacks {
		if a.ID == "ATK-005a" {
			added = append(added, a)
		}
	}
	if len(added) != 1 || added[0].Status != proof.AttackInconclusive {
		t.Fatalf("ATK-005a entries %+v", added)
	}
	if v := verdict(t, append([]proof.Attack{held}, res.Attacks...)); v == proof.VerdictGreen {
		t.Fatalf("a held ATK-005a without a registered invariant left the proof %s", v)
	}
}
