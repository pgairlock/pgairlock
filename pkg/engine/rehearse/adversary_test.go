package rehearse

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/pgairlock/pgairlock/pkg/engine/attack"
	"github.com/pgairlock/pgairlock/pkg/engine/parse"
	"github.com/pgairlock/pgairlock/pkg/engine/plan"
	"github.com/pgairlock/pgairlock/pkg/proof"
	"github.com/pgairlock/pgairlock/schema"
)

func TestAdversaryCatalog_FromRegistryAndPlan(t *testing.T) {
	pl := plan.Build(parse.ParseFile("V3__col.sql", "ALTER TABLE customer_interactions ADD COLUMN note text;\n"))
	cat := adversaryCatalog(pl, attack.Env{Plan: pl})
	byID := map[string]int{}
	for i, tpl := range cat {
		byID[tpl.ID] = i
		if tpl.Summary == "" || len(tpl.Params) == 0 {
			t.Errorf("%s: no summary or parameter schema", tpl.ID)
		}
	}
	i, ok := byID["ATK-005a"]
	if !ok {
		t.Fatalf("ATK-005a not offered for ADD COLUMN: %+v", cat)
	}
	a := cat[i]
	if !a.Required {
		t.Fatal("ATK-005a must be marked required (plan requires it)")
	}
	var s struct {
		Properties map[string]map[string]any `json:"properties"`
		Required   []string                  `json:"required"`
		AddlProps  bool                      `json:"additionalProperties"`
	}
	if err := json.Unmarshal(a.Params, &s); err != nil {
		t.Fatal(err)
	}
	enum, _ := s.Properties["table"]["enum"].([]any)
	if len(enum) != 1 || enum[0] != "public.customer_interactions" || s.AddlProps {
		t.Fatalf("ATK-005a table must be an enum of plan subjects, closed object: %s", a.Params)
	}
	if s.Properties["hold_ms"]["minimum"] != float64(1000) || s.Properties["hold_ms"]["maximum"] != float64(30000) {
		t.Fatalf("hold_ms range: %s", a.Params)
	}
	if _, ok := byID["ATK-005b"]; ok {
		t.Fatal("ATK-005b offered for a plan without an index build")
	}
	for _, tpl := range cat {
		b, _ := json.Marshal(tpl.Defaults)
		if err := schema.Validate("attack-params.v1.json", b); err != nil {
			t.Errorf("%s defaults not valid attack params: %v", tpl.ID, err)
		}
	}
}

func TestAdversaryParams_NumbersBecomeFloats(t *testing.T) {
	var p proof.AttackParams
	if err := json.Unmarshal([]byte(`{"table":"public.t","hold_ms":2500,"ids":[1,"q2"]}`), &p); err != nil {
		t.Fatal(err)
	}
	n := runnerParams(p)
	if v, ok := n["hold_ms"].(float64); !ok || v != 2500 {
		t.Fatalf("hold_ms %T %v: attack runners read float64", n["hold_ms"], n["hold_ms"])
	}
	if ids, _ := n["ids"].([]any); len(ids) != 2 || ids[0] != float64(1) || ids[1] != "q2" {
		t.Fatalf("ids %v", n["ids"])
	}
	if n["table"] != "public.t" {
		t.Fatal("strings untouched")
	}
}

func TestManifest_AdversaryIsAnInput(t *testing.T) {
	pl := plan.Build(parse.ParseFile("V3__col.sql", "ALTER TABLE customer_interactions ADD COLUMN note text;\n"))
	env := attack.Env{Plan: pl}
	off := buildManifest(Options{}, pl, nil, "sha256:"+strings.Repeat("a", 64), 170002, planAttacks(pl, env))
	on := buildManifest(Options{Adversary: &AdversaryOptions{Label: "openrouter:openai/gpt-4.1-nano"}}, pl, nil, "sha256:"+strings.Repeat("a", 64), 170002, planAttacks(pl, env))
	a, _ := off.ManifestSHA()
	b, _ := on.ManifestSHA()
	if a == b {
		t.Fatal("enabling the adversary must change the manifest (it changes which attacks can run)")
	}
	found := false
	for _, r := range on.Attacks {
		if r.ID == "adversary" && r.Version == "openrouter:openai/gpt-4.1-nano" {
			found = true
		}
	}
	if !found {
		t.Fatalf("adversary component missing: %+v", on.Attacks)
	}
}
