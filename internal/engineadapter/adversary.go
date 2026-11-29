package engineadapter

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/pgairlock/pgairlock/internal/app"
	"github.com/pgairlock/pgairlock/pkg/engine/rehearse"
	"github.com/pgairlock/pgairlock/pkg/llm"
	"github.com/pgairlock/pgairlock/pkg/llm/anthropic"
	"github.com/pgairlock/pgairlock/pkg/llm/openaicompat"
)

const (
	// EnvAdversary turns the adversary on: "<provider>:<model>", e.g.
	// "openrouter:openai/gpt-4.1-nano". Providers: openrouter, openai, xai, anthropic. Off when empty.
	EnvAdversary = "PGAIRLOCK_ADVERSARY"
	// EnvAdversaryMaxUSD caps model spend per rehearsal (default 0.05, at most 1).
	EnvAdversaryMaxUSD = "PGAIRLOCK_ADVERSARY_MAX_USD"
)

var modelID = regexp.MustCompile(`^[A-Za-z0-9._:/-]{1,100}$`)

type providerSpec struct {
	keyEnv  string
	family  func(model string) string
	newProv func(key string) llm.Provider
	pricing llm.Pricing // conservative ceiling for the worst-case reservation; OpenRouter reports the real charge
}

var providers = map[string]providerSpec{
	"openrouter": {"OPENROUTER_API_KEY", openaicompat.Family,
		func(k string) llm.Provider {
			return openaicompat.New(openaicompat.Config{Name: "openrouter", APIKey: k})
		},
		llm.Pricing{InputPerMTok: 5, OutputPerMTok: 20}},
	"openai": {"OPENAI_API_KEY", func(string) string { return "openai" },
		func(k string) llm.Provider {
			return openaicompat.New(openaicompat.Config{Name: "openai", BaseURL: openaicompat.OpenAIBaseURL, APIKey: k})
		},
		llm.Pricing{InputPerMTok: 5, OutputPerMTok: 20}},
	"xai": {"XAI_API_KEY", func(string) string { return "xai" },
		func(k string) llm.Provider {
			return openaicompat.New(openaicompat.Config{Name: "xai", BaseURL: openaicompat.XAIBaseURL, APIKey: k})
		},
		llm.Pricing{InputPerMTok: 5, OutputPerMTok: 20}},
	"anthropic": {"ANTHROPIC_API_KEY", func(string) string { return "anthropic" },
		func(k string) llm.Provider { return anthropic.New(anthropic.Config{APIKey: k}) },
		llm.Pricing{InputPerMTok: 5, OutputPerMTok: 25}},
}

// AdversaryFromSpec builds the adversary from "<provider>:<model>" (empty: off).
// The API key comes from the provider's environment variable; errors never include it.
func AdversaryFromSpec(spec string, getenv func(string) string) (*rehearse.AdversaryOptions, error) {
	if spec == "" {
		return nil, nil
	}
	prov, model, ok := strings.Cut(spec, ":")
	p, known := providers[prov]
	if !ok || !known || !modelID.MatchString(model) {
		return nil, fmt.Errorf("engine: %s must be <provider>:<model> with provider openrouter, openai, xai or anthropic", EnvAdversary)
	}
	key := getenv(p.keyEnv)
	if key == "" {
		return nil, fmt.Errorf("engine: %s=%s needs %s", EnvAdversary, prov, p.keyEnv)
	}
	budget := 0.05
	if v := getenv(EnvAdversaryMaxUSD); v != "" {
		f, err := strconv.ParseFloat(v, 64)
		if err != nil || f <= 0 || f > 1 {
			return nil, fmt.Errorf("engine: %s must be a number in (0, 1]", EnvAdversaryMaxUSD)
		}
		budget = f
	}
	g := &llm.Gateway{
		Provider: p.newProv(key), Model: model, Family: p.family(model),
		Limits:  llm.Limits{MaxTokens: 800, MaxCostUSD: budget, Timeout: 60 * time.Second, MaxAttempts: 3},
		Pricing: p.pricing,
	}
	return &rehearse.AdversaryOptions{Model: g, Label: spec}, nil
}

func adversaryFromEnv(getenv func(string) string) (*rehearse.AdversaryOptions, error) {
	return AdversaryFromSpec(getenv(EnvAdversary), getenv)
}

// adversaryFor returns this change's adversary options (a copy carrying the
// author's declared family), or nil when the adversary is off.
func (e *Engine) adversaryFor(c app.Change) *rehearse.AdversaryOptions {
	if e.cfg.Adversary == nil {
		return nil
	}
	o := *e.cfg.Adversary
	o.AuthorFamily = c.AuthorFamily
	return &o
}

var familyRE = regexp.MustCompile(`^[a-z0-9-]{0,40}$`)

// ValidAuthorFamily accepts "" (unknown) or a lowercase family name such as "anthropic".
func ValidAuthorFamily(f string) bool { return familyRE.MatchString(f) }
