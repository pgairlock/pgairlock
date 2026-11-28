package engineadapter

import (
	"strings"
	"testing"

	"github.com/pgairlock/pgairlock/pkg/llm"
)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestAdversaryFromSpec(t *testing.T) {
	if o, err := AdversaryFromSpec("", env(nil)); o != nil || err != nil {
		t.Fatalf("empty spec must mean off: %v %v", o, err)
	}
	o, err := AdversaryFromSpec("openrouter:openai/gpt-4.1-nano", env(map[string]string{"OPENROUTER_API_KEY": "sk-or-test"}))
	if err != nil {
		t.Fatal(err)
	}
	g, ok := o.Model.(*llm.Gateway)
	if !ok || g.Family != "openai" || g.Model != "openai/gpt-4.1-nano" || g.Provider.Name() != "openrouter" || o.Label != "openrouter:openai/gpt-4.1-nano" {
		t.Fatalf("options %+v gateway %+v", o, g)
	}
	if g.Limits.MaxCostUSD != 0.05 || g.Limits.MaxTokens <= 0 || g.Limits.Timeout <= 0 || g.Limits.MaxAttempts != 3 {
		t.Fatalf("limits %+v", g.Limits)
	}
	o, err = AdversaryFromSpec("openrouter:openai/gpt-4.1-nano", env(map[string]string{"OPENROUTER_API_KEY": "k", EnvAdversaryMaxUSD: "0.02"}))
	if err != nil || o.Model.(*llm.Gateway).Limits.MaxCostUSD != 0.02 {
		t.Fatalf("budget override: %v", err)
	}
	for spec, fam := range map[string]string{"anthropic:claude-x": "anthropic", "openai:gpt-x": "openai", "xai:grok-x": "xai"} {
		keys := map[string]string{"ANTHROPIC_API_KEY": "a", "OPENAI_API_KEY": "o", "XAI_API_KEY": "x"}
		o, err := AdversaryFromSpec(spec, env(keys))
		if err != nil || o.Model.(*llm.Gateway).Family != fam {
			t.Errorf("%s: %v", spec, err)
		}
	}
	for name, tc := range map[string]struct {
		spec string
		env  map[string]string
	}{
		"missing key":     {"openrouter:openai/gpt-4.1-nano", nil},
		"unknown":         {"bogus:model", map[string]string{"OPENROUTER_API_KEY": "k"}},
		"no model":        {"openrouter:", map[string]string{"OPENROUTER_API_KEY": "k"}},
		"no provider":     {"gpt-4.1-nano", map[string]string{"OPENROUTER_API_KEY": "k"}},
		"bad model chars": {"openrouter:openai/gpt 4\n", map[string]string{"OPENROUTER_API_KEY": "k"}},
		"bad budget":      {"openrouter:openai/x", map[string]string{"OPENROUTER_API_KEY": "k", EnvAdversaryMaxUSD: "lots"}},
		"budget too high": {"openrouter:openai/x", map[string]string{"OPENROUTER_API_KEY": "k", EnvAdversaryMaxUSD: "50"}},
	} {
		if _, err := AdversaryFromSpec(tc.spec, env(tc.env)); err == nil {
			t.Errorf("%s: accepted", name)
		} else if strings.Contains(err.Error(), "sk-or") || strings.Contains(err.Error(), "=k") {
			t.Errorf("%s: error leaks the key: %v", name, err)
		}
	}
}

func TestValidAuthorFamily(t *testing.T) {
	for f, ok := range map[string]bool{"": true, "anthropic": true, "x-ai": true, "openai": true, "Open AI": false, "a\nb": false, strings.Repeat("a", 41): false} {
		if ValidAuthorFamily(f) != ok {
			t.Errorf("ValidAuthorFamily(%q) = %v", f, !ok)
		}
	}
}
