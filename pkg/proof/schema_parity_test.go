package proof

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/pgairlock/pgairlock/schema"
)

// The Go types in this package are hand-written mirrors of schema/*.v1.json.
// TestSchemaParity keeps them honest: for every object schema that maps to a
// Go struct, each schema property has a json-tagged field and each exported
// json-tagged field is a schema property, recursively through $ref, $defs,
// items and oneOf/anyOf/allOf branches.

// parityAllowlist lists intentional differences between a schema and its Go
// struct, keyed "<Struct>.<json name>", with the reason as the value. An
// entry that no longer matches a difference fails the test, so the list
// cannot go stale. Keep it empty unless a difference is deliberate.
var parityAllowlist = map[string]string{
	// One Go type mirrors both versions of the proof and the manifest (v2: an
	// execution script read from a migration tool); v1 writers leave the v2
	// fields empty (omitempty) and v2 writers drop files (MarshalJSON).
	"Change.files":        "v1 only: proof.v2 replaces change.files with the script",
	"Change.script_sha":   "v2 only",
	"Change.source":       "v2 only",
	"Change.segments":     "v2 only",
	"Manifest.files":      "v1 only: manifest.v2 replaces files with the script",
	"Manifest.script_sha": "v2 only",
	"Manifest.source":     "v2 only",
	"Manifest.segments":   "v2 only",
}

// parityRoots maps each schema file to the Go type that mirrors its root.
var parityRoots = []struct {
	file string
	typ  reflect.Type
}{
	{"proof.v1.json", reflect.TypeFor[Proof]()},
	{"observation.v1.json", reflect.TypeFor[Observation]()},
	{"manifest.v1.json", reflect.TypeFor[Manifest]()},
	{"proof.v2.json", reflect.TypeFor[Proof]()},
	{"manifest.v2.json", reflect.TypeFor[Manifest]()},
	{"change-request.v1.json", reflect.TypeFor[ChangeRequest]()},
}

type parityChecker struct {
	t       *testing.T
	docs    map[string]map[string]any
	used    map[string]bool
	visited map[string]bool
}

func TestSchemaParity(t *testing.T) {
	c := &parityChecker{t: t, docs: map[string]map[string]any{}, used: map[string]bool{}, visited: map[string]bool{}}
	for _, r := range parityRoots {
		c.compare(r.typ, c.doc(r.file), r.file, r.typ.Name())
	}
	for _, k := range sortedKeys(parityAllowlist) {
		if !c.used[k] {
			t.Errorf("parityAllowlist entry %q matches no schema/Go difference; remove it", k)
		}
	}
}

func (c *parityChecker) doc(file string) map[string]any {
	if d, ok := c.docs[file]; ok {
		return d
	}
	b, err := schema.Raw(file)
	if err != nil {
		c.t.Fatalf("schema %s: %v", file, err)
	}
	var d map[string]any
	if err := json.Unmarshal(b, &d); err != nil {
		c.t.Fatalf("schema %s: %v", file, err)
	}
	c.docs[file] = d
	return d
}

// resolve follows $ref chains. It returns the referenced node and the file it
// lives in, which later local refs resolve against.
func (c *parityChecker) resolve(node map[string]any, file string) (map[string]any, string) {
	for range 16 {
		ref, ok := node["$ref"].(string)
		if !ok {
			return node, file
		}
		target, ptr, _ := strings.Cut(ref, "#")
		if target != "" {
			file = target
		}
		node = c.doc(file)
		for _, part := range strings.Split(strings.TrimPrefix(ptr, "/"), "/") {
			if part == "" {
				continue
			}
			next, ok := node[part].(map[string]any)
			if !ok {
				c.t.Fatalf("schema %s: unresolvable $ref %q", file, ref)
			}
			node = next
		}
	}
	c.t.Fatalf("schema %s: $ref chain too deep", file)
	return nil, ""
}

// properties collects an object schema's properties, including those that
// oneOf/anyOf/allOf branches declare. A boolean placeholder ("clone": true in
// a oneOf branch) only names a property; a schema object wins over it.
func (c *parityChecker) properties(node map[string]any, file string) (map[string]any, string) {
	node, file = c.resolve(node, file)
	props := map[string]any{}
	add := func(n map[string]any) {
		p, _ := n["properties"].(map[string]any)
		for k, v := range p {
			if _, isObj := props[k].(map[string]any); !isObj {
				props[k] = v
			}
		}
	}
	add(node)
	for _, kw := range []string{"oneOf", "anyOf", "allOf"} {
		branches, _ := node[kw].([]any)
		for _, b := range branches {
			if bm, ok := b.(map[string]any); ok {
				rb, _ := c.resolve(bm, file)
				add(rb)
			}
		}
	}
	return props, file
}

// elemSchema descends from a property schema to the schema of the struct it
// holds: through $ref, array items, and allOf wrappers.
func (c *parityChecker) elemSchema(node map[string]any, file string) (map[string]any, string) {
	node, file = c.resolve(node, file)
	if items, ok := node["items"].(map[string]any); ok {
		return c.elemSchema(items, file)
	}
	if _, ok := node["properties"]; !ok {
		if all, ok := node["allOf"].([]any); ok {
			for _, b := range all {
				if bm, ok := b.(map[string]any); ok {
					if n, f := c.elemSchema(bm, file); n["properties"] != nil {
						return n, f
					}
				}
			}
		}
	}
	return node, file
}

type goField struct {
	name      string
	typ       reflect.Type
	omitempty bool
}

func jsonFields(t reflect.Type) map[string]goField {
	out := map[string]goField{}
	for f := range t.Fields() {
		if !f.IsExported() {
			continue
		}
		tag, ok := f.Tag.Lookup("json")
		if !ok || tag == "-" {
			continue
		}
		name, opts, _ := strings.Cut(tag, ",")
		if name == "" {
			name = f.Name
		}
		out[name] = goField{name: f.Name, typ: f.Type, omitempty: slices.Contains(strings.Split(opts, ","), "omitempty")}
	}
	return out
}

// structType returns the struct a field holds (through pointers and slices),
// or nil when the field is not a struct mirrored property by property:
// scalars, maps, and types with their own JSON encoding (Number).
func structType(t reflect.Type) reflect.Type {
	for t.Kind() == reflect.Pointer || t.Kind() == reflect.Slice {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct {
		return nil
	}
	if t.Implements(reflect.TypeFor[json.Marshaler]()) {
		return nil
	}
	return t
}

func (c *parityChecker) compare(t reflect.Type, node map[string]any, file, path string) {
	key := file + "|" + path + "|" + t.String()
	if c.visited[key] {
		return
	}
	c.visited[key] = true

	resolved, _ := c.resolve(node, file)
	props, file := c.properties(node, file)
	fields := jsonFields(t)
	report := func(prop, msg string) {
		k := t.Name() + "." + prop
		if _, ok := parityAllowlist[k]; ok {
			c.used[k] = true
			return
		}
		c.t.Errorf("%s (%s, struct %s): %s", path, file, t.Name(), msg)
	}

	for _, prop := range sortedKeys(props) {
		if _, ok := fields[prop]; !ok {
			report(prop, fmt.Sprintf("schema property %q has no field with json tag %q", prop, prop))
		}
	}
	for _, name := range sortedKeys(fields) {
		if _, ok := props[name]; !ok {
			report(name, fmt.Sprintf("field %s has json tag %q, which is not a schema property", fields[name].name, name))
		}
	}
	required, _ := resolved["required"].([]any)
	for _, r := range required {
		if f, ok := fields[r.(string)]; ok && f.omitempty {
			report(r.(string), fmt.Sprintf("field %s is omitempty but schema property %q is required", f.name, r))
		}
	}

	for _, name := range sortedKeys(fields) {
		st := structType(fields[name].typ)
		sub, ok := props[name].(map[string]any)
		if st == nil || !ok {
			continue
		}
		subNode, subFile := c.elemSchema(sub, file)
		if subNode["properties"] == nil && subNode["oneOf"] == nil {
			c.t.Errorf("%s.%s (%s): Go field %s is struct %s but the schema is not an object with properties",
				path, name, file, fields[name].name, st.Name())
			continue
		}
		c.compare(st, subNode, subFile, path+"."+name)
	}
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
