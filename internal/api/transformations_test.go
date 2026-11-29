//go:build integration

package api

import (
	"encoding/json"
	"fmt"
	"reflect"
	"testing"

	"github.com/pgairlock/pgairlock/pkg/proof"
)

func TestChangeTransformations(t *testing.T) {
	w := newWorld(t)
	dev := w.login("dev@a.test")
	path := fmt.Sprintf("/projects/%d/changes", w.pa.ID)
	delta := int64(-2)
	want := []proof.Transformation{{Kind: proof.RowCountDelta, Table: "public.t", Delta: &delta}, {Kind: proof.ColumnChanged, Table: "public.t", Column: "a"}}
	body := map[string]any{"title": "transform", "files": []any{vFile}, "expected_transformations": want}
	r := dev.do("POST", path, body, "Idempotency-Key", "transform")
	if r.Status != 201 {
		t.Fatalf("create: %d %s", r.Status, r.Raw)
	}
	var c struct {
		ID              int64                  `json:"id"`
		Version         int64                  `json:"version"`
		Transformations []proof.Transformation `json:"expected_transformations"`
	}
	c.Transformations = nil
	r.data(t, &c)
	if !reflect.DeepEqual(c.Transformations, want) {
		t.Fatalf("create declarations: %+v", c.Transformations)
	}
	replay := dev.do("POST", path, body, "Idempotency-Key", "transform")
	if replay.Status != 201 || replay.Raw != r.Raw {
		t.Fatalf("replay changed: %d %s", replay.Status, replay.Raw)
	}
	var listed []ChangeView
	dev.do("GET", path, nil).data(t, &listed)
	if len(listed) != 1 || !reflect.DeepEqual(listed[0].ExpectedTransformations, want) {
		t.Fatalf("list lost declarations: %+v", listed)
	}
	changePath := fmt.Sprintf("/changes/%d", c.ID)
	c.Transformations = nil
	dev.do("GET", changePath, nil).data(t, &c)
	if !reflect.DeepEqual(c.Transformations, want) {
		t.Fatal("read lost declarations")
	}
	body["expected_transformations"] = want[1:]
	if r := dev.do("POST", path, body, "Idempotency-Key", "transform"); r.Status != 409 {
		t.Fatalf("idempotency: %d %s", r.Status, r.Raw)
	}
	r = dev.do("PATCH", changePath, map[string]any{"expected_version": c.Version, "expected_transformations": want[1:]})
	if r.Status != 200 {
		t.Fatalf("patch: %d %s", r.Status, r.Raw)
	}
	c.Transformations = nil
	r.data(t, &c)
	if !reflect.DeepEqual(c.Transformations, want[1:]) {
		t.Fatal("patch lost declarations")
	}
	r = dev.do("PATCH", changePath, map[string]any{"expected_version": c.Version, "title": "keep"})
	c.Transformations = nil
	r.data(t, &c)
	if !reflect.DeepEqual(c.Transformations, want[1:]) {
		t.Fatal("omission cleared declarations")
	}
	r = dev.do("PATCH", changePath, map[string]any{"expected_version": c.Version, "expected_transformations": []any{}})
	if r.Status != 200 {
		t.Fatalf("clear: %d %s", r.Status, r.Raw)
	}
	c.Transformations = nil
	dev.do("GET", changePath, nil).data(t, &c)
	if len(c.Transformations) != 0 {
		t.Fatal("clear not persisted")
	}
}

func TestChangeTransformationsInvalid(t *testing.T) {
	w := newWorld(t)
	dev := w.login("dev@a.test")
	ch := dev.createChange(w.pa.ID)
	for _, bad := range []any{
		[]any{map[string]any{"kind": "row_count_delta", "table": "public.t"}},
		[]any{map[string]any{"kind": "column_changed", "table": "public.t"}},
		[]any{map[string]any{"kind": "unknown", "table": "public.t"}},
	} {
		for _, method := range []string{"POST", "PATCH"} {
			path := fmt.Sprintf("/projects/%d/changes", w.pa.ID)
			body := map[string]any{"files": []any{vFile}, "expected_transformations": bad}
			if method == "PATCH" {
				path = fmt.Sprintf("/changes/%d", ch.ID)
				body = map[string]any{"expected_version": ch.Version, "expected_transformations": bad}
			}
			r := dev.do(method, path, body)
			var response struct {
				Error struct {
					Fields map[string]string `json:"fields"`
				} `json:"error"`
			}
			_ = json.Unmarshal([]byte(r.Raw), &response)
			if r.Status != 422 || response.Error.Fields["expected_transformations"] == "" {
				t.Fatalf("invalid %s: %d %s", method, r.Status, r.Raw)
			}
		}
	}
}
