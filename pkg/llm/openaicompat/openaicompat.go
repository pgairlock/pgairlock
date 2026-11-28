// Package openaicompat is the llm.Provider for OpenAI-compatible chat APIs:
// OpenRouter (default), OpenAI and xAI. It is the only package importing the
// OpenAI SDK.
package openaicompat

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"github.com/openai/openai-go/v3/shared"

	"github.com/pgairlock/pgairlock/pkg/llm"
)

// Base URLs of the supported OpenAI-compatible APIs.
const (
	OpenRouterBaseURL = "https://openrouter.ai/api/v1"
	OpenAIBaseURL     = "https://api.openai.com/v1"
	XAIBaseURL        = "https://api.x.ai/v1"
)

// Config selects the API. Empty BaseURL means OpenRouter.
type Config struct {
	Name    string // recorded in runs[].provider, e.g. "openrouter"
	BaseURL string
	APIKey  string
}

type Provider struct {
	cfg    Config
	client openai.Client
}

func New(cfg Config) *Provider {
	if cfg.BaseURL == "" {
		cfg.BaseURL = OpenRouterBaseURL
	}
	if cfg.Name == "" {
		cfg.Name = "openrouter"
	}
	return &Provider{cfg: cfg, client: openai.NewClient(
		option.WithBaseURL(cfg.BaseURL), option.WithAPIKey(cfg.APIKey),
		option.WithMaxRetries(0), // retries belong to the gateway (429/503 only, with its budget)
	)}
}

func (p *Provider) Name() string { return p.cfg.Name }

func (p *Provider) openRouter() bool {
	return p.cfg.Name == "openrouter" || strings.Contains(p.cfg.BaseURL, "openrouter.ai")
}

func (p *Provider) Complete(ctx context.Context, r llm.ProviderRequest) (llm.ProviderResponse, error) {
	params := openai.ChatCompletionNewParams{
		Model: shared.ChatModel(r.Model),
		Messages: []openai.ChatCompletionMessageParamUnion{
			openai.SystemMessage(r.System),
			openai.UserMessage(r.User),
		},
		MaxCompletionTokens: openai.Int(r.MaxTokens),
		ResponseFormat: openai.ChatCompletionNewParamsResponseFormatUnion{OfJSONSchema: &shared.ResponseFormatJSONSchemaParam{
			JSONSchema: shared.ResponseFormatJSONSchemaJSONSchemaParam{Name: r.SchemaName, Strict: openai.Bool(true), Schema: r.Schema},
		}},
	}
	if r.Temperature > 0 { // some reasoning models reject an explicit temperature
		params.Temperature = openai.Float(r.Temperature)
	}
	var opts []option.RequestOption
	if p.openRouter() {
		opts = append(opts, option.WithJSONSet("usage", map[string]any{"include": true}))
	}
	resp, err := p.client.Chat.Completions.New(ctx, params, opts...)
	if err != nil {
		var apiErr *openai.Error
		if errors.As(err, &apiErr) {
			he := &llm.HTTPError{Provider: p.cfg.Name, Status: apiErr.StatusCode, Err: err}
			if apiErr.Response != nil {
				he.After = llm.RetryAfter(apiErr.Response.Header)
			}
			return llm.ProviderResponse{}, he
		}
		return llm.ProviderResponse{}, err
	}
	if len(resp.Choices) == 0 {
		return llm.ProviderResponse{}, errors.New("openaicompat: no choices")
	}
	out := llm.ProviderResponse{
		Text:         resp.Choices[0].Message.Content,
		InputTokens:  resp.Usage.PromptTokens,
		OutputTokens: resp.Usage.CompletionTokens,
	}
	var raw struct {
		Usage struct {
			Cost *float64 `json:"cost"`
		} `json:"usage"`
	}
	if json.Unmarshal([]byte(resp.RawJSON()), &raw) == nil && raw.Usage.Cost != nil {
		out.ReportedCostUSD = raw.Usage.Cost
	}
	return out, nil
}

// Family is the vendor prefix of an OpenRouter model id ("openai/gpt-x" → "openai").
func Family(model string) string {
	if i := strings.Index(model, "/"); i > 0 {
		return model[:i]
	}
	return ""
}
