package schema

import (
	"encoding/json"
	"testing"
)

func TestPlanContractRejectsMalformedData(t *testing.T) {
	const valid = `{"file":"V1.sql","transactional":true,"statements":[{"n":1,"line":1,"operation":"set","lock":"","subjects":[],"requires":[],"unknown":false,"sql":"SET lock_timeout = '50ms'"}],"findings":[{"code":"concurrently_in_transaction","line":1,"message":"Run outside a transaction."}]}`
	if err := Validate("plan.v1.json", []byte(valid)); err != nil {
		t.Fatal(err)
	}
	for name, mutate := range map[string]func(map[string]any, map[string]any){
		"missing file":           func(d, s map[string]any) { delete(d, "file") },
		"null statements":        func(d, s map[string]any) { d["statements"] = nil },
		"null findings":          func(d, s map[string]any) { d["findings"] = nil },
		"extra field":            func(d, s map[string]any) { d["unexpected"] = true },
		"missing unknown":        func(d, s map[string]any) { delete(s, "unknown") },
		"non boolean unknown":    func(d, s map[string]any) { s["unknown"] = "false" },
		"invalid lock":           func(d, s map[string]any) { s["lock"] = "NONE" },
		"invalid operation":      func(d, s map[string]any) { s["operation"] = "add column" },
		"zero ordinal":           func(d, s map[string]any) { s["n"] = 0 },
		"zero line":              func(d, s map[string]any) { s["line"] = 0 },
		"null subjects":          func(d, s map[string]any) { s["subjects"] = nil },
		"non string requirement": func(d, s map[string]any) { s["requires"] = []any{1} },
		"incomplete finding":     func(d, s map[string]any) { d["findings"] = []any{map[string]any{"code": "problem"}} },
	} {
		t.Run(name, func(t *testing.T) {
			var data map[string]any
			if err := json.Unmarshal([]byte(valid), &data); err != nil {
				t.Fatal(err)
			}
			statement := data["statements"].([]any)[0].(map[string]any)
			mutate(data, statement)
			b, err := json.Marshal(data)
			if err != nil {
				t.Fatal(err)
			}
			if err := Validate("plan.v1.json", b); err == nil {
				t.Fatal("malformed plan accepted")
			}
		})
	}
}
