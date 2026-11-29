package llm

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"sync"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/pgairlock/pgairlock/pkg/proof"
)

var (
	// ErrPromptContainsSecret: the payload matched a secret pattern or canary; nothing was sent.
	ErrPromptContainsSecret = errors.New("llm: prompt_contains_secret")
	// ErrBudgetExceeded: the next call could exceed the cost budget (or the model is unpriced).
	ErrBudgetExceeded = errors.New("llm: budget_exceeded")
	// ErrInvalidOutput: the response is not exactly one JSON document valid against the schema.
	ErrInvalidOutput = errors.New("llm: model_output_invalid")
)

// ProviderRequest is what an adapter sends: a system prompt, the rendered
// data message and a strict JSON schema for the answer.
type ProviderRequest struct {
	Model       string
	System      string
	User        string
	SchemaName  string
	Schema      map[string]any
	MaxTokens   int64
	Temperature float64
}

type ProviderResponse struct {
	Text            string
	InputTokens     int64
	OutputTokens    int64
	ReportedCostUSD *float64 // set when the provider reports the charge (OpenRouter)
}

// Provider is one model API (pkg/llm/openaicompat, pkg/llm/anthropic). SDKs
// are imported only by the adapters.
type Provider interface {
	Name() string
	Complete(ctx context.Context, r ProviderRequest) (ProviderResponse, error)
}

// StatusError is implemented by adapter errors that carry an HTTP status.
type StatusError interface {
	error
	HTTPStatus() int
	RetryAfter() time.Duration
}

type Limits struct {
	MaxTokens   int64         // output tokens per call
	MaxCostUSD  float64       // total for this gateway (one change request)
	Timeout     time.Duration // per attempt
	MaxAttempts int           // including the first (retries only on 429/503)
}

// Pricing in USD per million tokens; used when the provider does not report the cost.
type Pricing struct {
	InputPerMTok  float64
	OutputPerMTok float64
}

// Gateway is the only way the product talks to a model.
type Gateway struct {
	Provider    Provider
	Model       string
	Family      string // model family (vendor), compared with the change author's family
	Temperature float64
	Limits      Limits
	Pricing     Pricing
	Canaries    []string            // planted secrets that must never leave (tests, staging)
	Sleep       func(time.Duration) // backoff; nil = time.Sleep
	NewNonce    func() string       // data-block delimiter nonce; nil = 128 random bits (tests only)

	mu    sync.Mutex
	spent float64
}

// ModelFamily implements the adversary's view of the gateway.
func (g *Gateway) ModelFamily() string { return g.Family }

// SpentUSD is the total charged so far.
func (g *Gateway) SpentUSD() float64 {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.spent
}

// RunConfig is the per-call snapshot recorded with the proof (runs[].config_sha).
type RunConfig struct {
	Task        string  `json:"task"`
	Provider    string  `json:"provider"`
	Model       string  `json:"model"`
	MaxTokens   int64   `json:"max_tokens"`
	Temperature float64 `json:"temperature"`
	PromptSHA   string  `json:"prompt_sha"`
	SchemaName  string  `json:"schema_name"`
	SchemaSHA   string  `json:"schema_sha"`
	InputSHA    string  `json:"input_sha"`
}

// Completion is a validated answer with its run record.
type Completion struct {
	JSON    json.RawMessage
	CostUSD float64
	Run     proof.Run
	Config  RunConfig
}

func sha(b []byte) string {
	s := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(s[:])
}

// Complete sends task's prompt with in rendered as data, and returns the
// answer only if it is exactly one JSON document valid against schema.
func (g *Gateway) Complete(ctx context.Context, task string, in Input, schemaName string, schemaJSON []byte) (Completion, error) {
	system, err := Prompt(task)
	if err != nil {
		return Completion{}, err
	}
	nonce := newNonce()
	if g.NewNonce != nil {
		nonce = g.NewNonce()
	}
	user, err := in.render(nonce)
	if err != nil {
		return Completion{}, err
	}
	if what, hit := scanSecrets(system+"\n"+user, g.Canaries); hit {
		return Completion{}, fmt.Errorf("%w (%s)", ErrPromptContainsSecret, what)
	}
	var schemaDoc map[string]any
	if err := json.Unmarshal(schemaJSON, &schemaDoc); err != nil {
		return Completion{}, fmt.Errorf("llm: schema: %w", err)
	}
	validator, err := compile(schemaJSON)
	if err != nil {
		return Completion{}, err
	}
	inputJSON, err := proof.CanonicalJSON(in) // independent of the per-request delimiter nonce
	if err != nil {
		return Completion{}, err
	}
	cfg := RunConfig{Task: task, Provider: g.Provider.Name(), Model: g.Model, MaxTokens: g.Limits.MaxTokens,
		Temperature: g.Temperature, PromptSHA: sha([]byte(system)), SchemaName: schemaName, SchemaSHA: sha(schemaJSON),
		InputSHA: sha(inputJSON)}

	if err := g.reserve(len(system) + len(user)); err != nil {
		return Completion{}, err
	}
	req := ProviderRequest{Model: g.Model, System: system, User: user, SchemaName: schemaName, Schema: schemaDoc,
		MaxTokens: g.Limits.MaxTokens, Temperature: g.Temperature}
	resp, err := g.call(ctx, req)
	if err != nil {
		return Completion{}, err
	}
	cost := g.charge(resp)

	out, err := strictJSON(resp.Text, validator)
	cfgJSON, _ := proof.CanonicalJSON(cfg)
	n := proof.NumberFromFloat(cost)
	c := Completion{JSON: out, CostUSD: cost, Config: cfg,
		Run: proof.Run{Kind: task, Provider: cfg.Provider, Model: g.Model, ConfigSHA: sha(cfgJSON), CostUSD: &n}}
	return c, err
}

// reserve refuses a call whose worst case (prompt + all output tokens) could exceed the budget.
func (g *Gateway) reserve(promptBytes int) error {
	if g.Pricing.InputPerMTok <= 0 && g.Pricing.OutputPerMTok <= 0 {
		return fmt.Errorf("%w: no pricing configured for %s", ErrBudgetExceeded, g.Model)
	}
	worst := (float64(promptBytes)/3*g.Pricing.InputPerMTok + float64(g.Limits.MaxTokens)*g.Pricing.OutputPerMTok) / 1e6
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.spent+worst > g.Limits.MaxCostUSD {
		return fmt.Errorf("%w: spent %.4f + worst case %.4f > %.4f USD", ErrBudgetExceeded, g.spent, worst, g.Limits.MaxCostUSD)
	}
	return nil
}

func (g *Gateway) charge(r ProviderResponse) float64 {
	cost := (float64(r.InputTokens)*g.Pricing.InputPerMTok + float64(r.OutputTokens)*g.Pricing.OutputPerMTok) / 1e6
	if r.ReportedCostUSD != nil {
		cost = *r.ReportedCostUSD
	}
	g.mu.Lock()
	g.spent += cost
	g.mu.Unlock()
	return cost
}

// call runs the provider with a per-attempt timeout, retrying 429 and 503
// with exponential backoff (Retry-After wins).
func (g *Gateway) call(ctx context.Context, req ProviderRequest) (ProviderResponse, error) {
	attempts := max(g.Limits.MaxAttempts, 1)
	sleep := g.Sleep
	if sleep == nil {
		sleep = time.Sleep
	}
	var last error
	for i := range attempts {
		actx, cancel := context.WithTimeout(ctx, g.Limits.Timeout)
		resp, err := g.Provider.Complete(actx, req)
		cancel()
		if err == nil {
			return resp, nil
		}
		last = err
		var se StatusError
		if !errors.As(err, &se) || (se.HTTPStatus() != 429 && se.HTTPStatus() != 503) || i == attempts-1 {
			return ProviderResponse{}, err
		}
		wait := se.RetryAfter()
		if wait <= 0 {
			wait = time.Duration(math.Pow(2, float64(i))*500)*time.Millisecond + time.Duration(rand.IntN(250))*time.Millisecond
		}
		sleep(wait)
	}
	return ProviderResponse{}, last
}

func compile(schemaJSON []byte) (*jsonschema.Schema, error) {
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(schemaJSON))
	if err != nil {
		return nil, fmt.Errorf("llm: schema: %w", err)
	}
	c := jsonschema.NewCompiler()
	if err := c.AddResource("mem://output.json", doc); err != nil {
		return nil, err
	}
	return c.Compile("mem://output.json")
}

// strictJSON accepts exactly one JSON document, valid against the schema.
func strictJSON(text string, v *jsonschema.Schema) (json.RawMessage, error) {
	dec := json.NewDecoder(bytes.NewReader([]byte(text)))
	dec.UseNumber()
	var doc any
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("%w: not JSON", ErrInvalidOutput)
	}
	var extra any
	if err := dec.Decode(&extra); err == nil {
		return nil, fmt.Errorf("%w: trailing content", ErrInvalidOutput)
	}
	inst, err := jsonschema.UnmarshalJSON(bytes.NewReader([]byte(text)))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidOutput, err)
	}
	if err := v.Validate(inst); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidOutput, err)
	}
	out, err := proof.CanonicalJSON(json.RawMessage(text))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidOutput, err)
	}
	return out, nil
}
