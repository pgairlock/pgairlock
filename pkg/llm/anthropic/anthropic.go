// Package anthropic is the llm.Provider for the Anthropic Messages API with
// structured output. It is the only package importing the Anthropic SDK.
package anthropic

import (
	"context"
	"errors"
	"strings"

	sdk "github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"

	"github.com/pgairlock/pgairlock/pkg/llm"
)

type Config struct {
	BaseURL string // empty: the SDK default
	APIKey  string
}

type Provider struct{ client sdk.Client }

func New(cfg Config) *Provider {
	opts := []option.RequestOption{option.WithAPIKey(cfg.APIKey), option.WithMaxRetries(0)}
	if cfg.BaseURL != "" {
		opts = append(opts, option.WithBaseURL(cfg.BaseURL))
	}
	return &Provider{client: sdk.NewClient(opts...)}
}

func (p *Provider) Name() string { return "anthropic" }

func (p *Provider) Complete(ctx context.Context, r llm.ProviderRequest) (llm.ProviderResponse, error) {
	params := sdk.MessageNewParams{
		Model:        sdk.Model(r.Model),
		MaxTokens:    r.MaxTokens,
		System:       []sdk.TextBlockParam{{Text: r.System}},
		Messages:     []sdk.MessageParam{sdk.NewUserMessage(sdk.NewTextBlock(r.User))},
		OutputConfig: sdk.OutputConfigParam{Format: sdk.JSONOutputFormatParam{Schema: r.Schema}},
	}
	// Sampling temperature is not set: the v2 Messages params have no temperature field;
	// structured output and the strict schema bound the answer instead.
	msg, err := p.client.Messages.New(ctx, params)
	if err != nil {
		var apiErr *sdk.Error
		if errors.As(err, &apiErr) {
			he := &llm.HTTPError{Provider: "anthropic", Status: apiErr.StatusCode, Err: err}
			if apiErr.Response != nil {
				he.After = llm.RetryAfter(apiErr.Response.Header)
			}
			return llm.ProviderResponse{}, he
		}
		return llm.ProviderResponse{}, err
	}
	var text strings.Builder
	for _, b := range msg.Content {
		if b.Type == "text" {
			text.WriteString(b.Text)
		}
	}
	return llm.ProviderResponse{Text: text.String(), InputTokens: msg.Usage.InputTokens, OutputTokens: msg.Usage.OutputTokens}, nil
}
