package main

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// schemaNode is the part of a JSON Schema the reference tables show.
type schemaNode struct {
	Type                 any                    `json:"type"`
	Description          string                 `json:"description"`
	Properties           map[string]*schemaNode `json:"properties"`
	Required             []string               `json:"required"`
	Items                *schemaNode            `json:"items"`
	AdditionalProperties json.RawMessage        `json:"additionalProperties"`
	Enum                 []any                  `json:"enum"`
	Default              any                    `json:"default"`
	OneOf                []*schemaNode          `json:"oneOf"`
	AnyOf                []*schemaNode          `json:"anyOf"`
	Pattern              string                 `json:"pattern"`
	MinLength            *int                   `json:"minLength"`
	Minimum              *float64               `json:"minimum"`
}

func (s *schemaNode) types() []string {
	switch t := s.Type.(type) {
	case string:
		return []string{t}
	case []any:
		var out []string
		for _, x := range t {
			out = append(out, fmt.Sprint(x))
		}
		return out
	}
	var out []string
	for _, alt := range append(slices.Clone(s.OneOf), s.AnyOf...) {
		for _, t := range alt.types() {
			if !slices.Contains(out, t) {
				out = append(out, t)
			}
		}
	}
	return out
}

func (s *schemaNode) typeName() string {
	ts := s.types()
	for i, t := range ts {
		if t == "array" && s.Items != nil && len(s.Items.types()) == 1 {
			ts[i] = "array of " + s.Items.types()[0]
		}
	}
	if len(ts) == 0 {
		return "any"
	}
	return strings.Join(ts, " or ")
}

// objectBranch is the object alternative of a oneOf/anyOf, or s itself.
func (s *schemaNode) objectBranch() *schemaNode {
	if s.Properties != nil {
		return s
	}
	for _, alt := range append(slices.Clone(s.OneOf), s.AnyOf...) {
		if alt.Properties != nil {
			return alt
		}
	}
	return nil
}

// additional returns the schema of additionalProperties, when it is one.
func (s *schemaNode) additional() *schemaNode {
	if len(s.AdditionalProperties) == 0 || s.AdditionalProperties[0] != '{' {
		return nil
	}
	var n schemaNode
	if json.Unmarshal(s.AdditionalProperties, &n) != nil {
		return nil
	}
	return &n
}

func (s *schemaNode) notes() string {
	var parts []string
	if s.Description != "" {
		parts = append(parts, inline(s.Description))
	}
	if len(s.Enum) > 0 {
		var vs []string
		for _, v := range s.Enum {
			b, _ := json.Marshal(v)
			vs = append(vs, code(string(b)))
		}
		parts = append(parts, "One of "+strings.Join(vs, ", ")+".")
	}
	if s.Default != nil {
		b, _ := json.Marshal(s.Default)
		parts = append(parts, "Default "+code(string(b))+".")
	}
	if s.Pattern != "" {
		parts = append(parts, "Pattern "+code(s.Pattern)+".")
	}
	if s.MinLength != nil && *s.MinLength > 0 {
		parts = append(parts, fmt.Sprintf("At least %d characters.", *s.MinLength))
	}
	if s.Minimum != nil {
		parts = append(parts, fmt.Sprintf("Minimum %v.", *s.Minimum))
	}
	return strings.Join(parts, " ")
}

// schemaTable flattens the properties of an object schema into one row per
// field: nested objects as parent.child, array items as parent[].child and
// map values as parent.<key>.
func schemaTable(s *schemaNode) string {
	var rows [][]string
	var walk func(prefix string, n *schemaNode)
	walk = func(prefix string, n *schemaNode) {
		obj := n.objectBranch()
		if obj == nil {
			return
		}
		names := make([]string, 0, len(obj.Properties))
		for k := range obj.Properties {
			names = append(names, k)
		}
		slices.Sort(names)
		for _, k := range names {
			p := obj.Properties[k]
			req := "no"
			if slices.Contains(obj.Required, k) {
				req = "yes"
			}
			path := prefix + k
			rows = append(rows, []string{code(path), inline(p.typeName()), req, p.notes()})
			walk(path+".", p)
			if p.Items != nil {
				walk(path+"[].", p.Items)
			}
			if a := p.additional(); a != nil {
				rows = append(rows, []string{code(path + ".<key>"), inline(a.typeName()), "no", a.notes()})
				walk(path+".<key>.", a)
			}
		}
	}
	walk("", s)
	if len(rows) == 0 {
		return "No fields.\n"
	}
	return table([]string{"Field", "Type", "Required", "Description"}, rows)
}
