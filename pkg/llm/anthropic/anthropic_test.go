package anthropic

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/pgairlock/pgairlock/pkg/llm"
)

func TestProvider_StructuredOutputRequest(t *testing.T) {
	var got map[string]any
	var key string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key = r.Header.Get("Authorization")
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &got)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"m","type":"message","role":"assistant","model":"claude-x","stop_reason":"end_turn",
			"content":[{"type":"text","text":"{\"answer\":\"ok\"}"}],"usage":{"input_tokens":80,"output_tokens":20}}`)
	}))
	defer srv.Close()
	p := New(Config{BaseURL: srv.URL, APIKey: "sk-ant-test"})
	res, err := p.Complete(context.Background(), llm.ProviderRequest{
		Model: "claude-x", System: "# system", User: "data", SchemaName: "answer",
		Schema:    map[string]any{"type": "object", "additionalProperties": false, "required": []any{"answer"}, "properties": map[string]any{"answer": map[string]any{"type": "string"}}},
		MaxTokens: 200,
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Text != `{"answer":"ok"}` || res.InputTokens != 80 || res.OutputTokens != 20 || res.ReportedCostUSD != nil {
		t.Fatalf("response %+v", res)
	}
	if key != "Bearer sk-ant-test" {
		t.Fatalf("api key header %q", key)
	}
	oc, _ := got["output_config"].(map[string]any)
	f, _ := oc["format"].(map[string]any)
	if f["type"] != "json_schema" || f["schema"] == nil {
		t.Fatalf("output_config %v", got["output_config"])
	}
	if got["max_tokens"] != float64(200) || got["model"] != "claude-x" {
		t.Fatalf("request %v", got)
	}
}

func TestProvider_ErrorStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(503)
		_, _ = io.WriteString(w, `{"type":"error","error":{"type":"overloaded_error","message":"overloaded"}}`)
	}))
	defer srv.Close()
	_, err := New(Config{BaseURL: srv.URL, APIKey: "k"}).Complete(context.Background(), llm.ProviderRequest{Model: "m", User: "x", Schema: map[string]any{"type": "object"}, MaxTokens: 5})
	var se llm.StatusError
	if !errors.As(err, &se) || se.HTTPStatus() != 503 {
		t.Fatalf("err %v", err)
	}
}
