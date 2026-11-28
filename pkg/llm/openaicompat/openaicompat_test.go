package openaicompat

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/pgairlock/pgairlock/pkg/llm"
)

func TestProvider_StrictJSONSchemaRequestAndCost(t *testing.T) {
	var got map[string]any
	var auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		if r.URL.Path != "/api/v1/chat/completions" {
			t.Errorf("path %s", r.URL.Path)
		}
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &got)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"x","object":"chat.completion","created":1,"model":"openai/gpt-x","choices":[{"index":0,"finish_reason":"stop",
			"message":{"role":"assistant","content":"{\"answer\":\"ok\"}"}}],"usage":{"prompt_tokens":120,"completion_tokens":30,"total_tokens":150,"cost":0.00042}}`)
	}))
	defer srv.Close()

	p := New(Config{Name: "openrouter", BaseURL: srv.URL + "/api/v1", APIKey: "sk-or-test"})
	res, err := p.Complete(context.Background(), llm.ProviderRequest{
		Model: "openai/gpt-x", System: "# system", User: "data", SchemaName: "answer",
		Schema:    map[string]any{"type": "object", "additionalProperties": false, "required": []any{"answer"}, "properties": map[string]any{"answer": map[string]any{"type": "string"}}},
		MaxTokens: 300, Temperature: 0,
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Text != `{"answer":"ok"}` || res.InputTokens != 120 || res.OutputTokens != 30 || res.ReportedCostUSD == nil || *res.ReportedCostUSD != 0.00042 {
		t.Fatalf("response %+v", res)
	}
	if auth != "Bearer sk-or-test" {
		t.Fatalf("auth header %q", auth)
	}
	rf, _ := got["response_format"].(map[string]any)
	js, _ := rf["json_schema"].(map[string]any)
	if rf["type"] != "json_schema" || js["strict"] != true || js["name"] != "answer" || js["schema"] == nil {
		t.Fatalf("response_format %v", got["response_format"])
	}
	if got["model"] != "openai/gpt-x" || got["max_completion_tokens"] != float64(300) {
		t.Fatalf("request %v", got)
	}
	if u, _ := got["usage"].(map[string]any); u["include"] != true {
		t.Fatalf("OpenRouter usage accounting not requested: %v", got["usage"])
	}
	msgs, _ := got["messages"].([]any)
	if len(msgs) != 2 {
		t.Fatalf("messages %v", msgs)
	}
}

func TestProvider_ErrorsCarryStatusAndRetryAfter(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Retry-After", "7")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(429)
		_, _ = io.WriteString(w, `{"error":{"message":"rate limited","type":"rate_limit"}}`)
	}))
	defer srv.Close()
	p := New(Config{Name: "openai", BaseURL: srv.URL, APIKey: "k"})
	_, err := p.Complete(context.Background(), llm.ProviderRequest{Model: "m", User: "x", SchemaName: "a", Schema: map[string]any{"type": "object"}, MaxTokens: 10})
	var se llm.StatusError
	if !errors.As(err, &se) || se.HTTPStatus() != 429 || se.RetryAfter() != 7*time.Second {
		t.Fatalf("err %v", err)
	}
	if calls != 1 {
		t.Fatalf("the SDK retried on its own (%d calls); retries belong to the gateway", calls)
	}
}

func TestFamily(t *testing.T) {
	for model, want := range map[string]string{"openai/gpt-x": "openai", "anthropic/claude-x": "anthropic", "x-ai/grok-x": "x-ai", "gpt-x": ""} {
		if got := Family(model); got != want {
			t.Errorf("Family(%q) = %q, want %q", model, got, want)
		}
	}
}
