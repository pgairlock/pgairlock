package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/pgairlock/pgairlock/pkg/proof"
	"github.com/pgairlock/pgairlock/schema"
	"go.yaml.in/yaml/v4"
)

// SchemaName is the case metadata schema (schema/gallery-case.v1.json).
const SchemaName = "gallery-case.v1.json"

// Case mirrors schema/gallery-case.v1.json (spec 2026-12-01-failure-gallery).
type Case struct {
	ID            string    `json:"id"`
	Title         string    `json:"title"`
	Source        Source    `json:"source"`
	Summary       string    `json:"summary"`
	Reproduced    []string  `json:"reproduced"`
	NotReproduced []string  `json:"not_reproduced"`
	WhyNot        string    `json:"why_not"`
	Template      *Template `json:"template"`
	BudgetMS      int64     `json:"budget_ms"`
	Files         []string  `json:"files"`
	Incident      *Variant  `json:"incident"`
	Fixed         *Variant  `json:"fixed"`
	Reproducible  bool      `json:"reproducible"`

	Dir string `json:"-"` // the case directory
}

type Source struct {
	URL       string `json:"url"`
	Published string `json:"published"`
	Checked   string `json:"checked"`
}

type Template struct {
	Name string `json:"name"`
	Rows int64  `json:"rows"`
}

type Variant struct {
	File    string  `json:"file"`
	Undo    *string `json:"undo"`
	Queries *string `json:"queries"`
	Expect  Expect  `json:"expect"`
}

type Expect struct {
	Verdict proof.Verdict `json:"verdict"`
	Broke   []Broke       `json:"broke"`
	Lint    []string      `json:"lint"`
}

type Broke struct {
	Attack   string   `json:"attack"`
	Evidence Evidence `json:"evidence"`
}

// Evidence kinds.
const (
	EvWriteStall = "write_stall"
	EvReadStall  = "read_stall"
	EvSQLState   = "sqlstate"
)

type Evidence struct {
	Kind      string  `json:"kind"`
	Table     string  `json:"table,omitempty"`
	MinMargin float64 `json:"min_margin,omitempty"`
	SQLState  string  `json:"sqlstate,omitempty"`
	Query     string  `json:"query,omitempty"`
}

// timing reports whether an expectation depends on measured time (pass^3).
func (e Expect) timing() bool {
	return slices.ContainsFunc(e.Broke, func(b Broke) bool {
		return b.Evidence.Kind == EvWriteStall || b.Evidence.Kind == EvReadStall
	})
}

// LoadAll loads every case directory under root, sorted by name. A file
// directly under root is an error: everything in the gallery is a case.
func LoadAll(root string) ([]*Case, error) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	var out []*Case
	var errs []error
	for _, e := range entries {
		if !e.IsDir() {
			errs = append(errs, fmt.Errorf("gallery: %s is not a case directory", filepath.Join(root, e.Name())))
			continue
		}
		c, err := LoadCase(filepath.Join(root, e.Name()))
		if err != nil {
			errs = append(errs, err)
			continue
		}
		out = append(out, c)
	}
	return out, errors.Join(errs...)
}

// LoadCase reads and validates dir/case.yaml: schema, the id against the
// directory name, and the sealed file inventory.
func LoadCase(dir string) (*Case, error) {
	name := filepath.Base(dir)
	fail := func(err error) (*Case, error) { return nil, fmt.Errorf("gallery case %s: %w", name, err) }
	raw, err := os.ReadFile(filepath.Join(dir, "case.yaml"))
	if err != nil {
		return fail(err)
	}
	doc, err := yamlToJSON(raw)
	if err != nil {
		return fail(fmt.Errorf("case.yaml: %w", err))
	}
	if err := schema.Validate(SchemaName, doc); err != nil {
		return fail(fmt.Errorf("case.yaml does not match %s: %w", SchemaName, err))
	}
	var c Case
	dec := json.NewDecoder(bytes.NewReader(doc))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return fail(fmt.Errorf("case.yaml: %w", err))
	}
	c.Dir = dir
	if c.ID != name {
		return fail(fmt.Errorf("id %q differs from the directory name", c.ID))
	}
	if err := c.checkInventory(); err != nil {
		return fail(err)
	}
	return &c, nil
}

// checkInventory enforces files: every file in the directory is listed, every
// listed file exists, and every file the case refers to is listed.
func (c *Case) checkInventory() error {
	var present []string
	err := filepath.WalkDir(c.Dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("%s is not a regular file", p)
		}
		rel, err := filepath.Rel(c.Dir, p)
		if err != nil {
			return err
		}
		present = append(present, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		return err
	}
	var errs []error
	for _, f := range present {
		if !slices.Contains(c.Files, f) {
			errs = append(errs, fmt.Errorf("file %s is not listed in files", f))
		}
	}
	for _, f := range c.Files {
		if !slices.Contains(present, f) {
			errs = append(errs, fmt.Errorf("listed file %s does not exist", f))
		}
	}
	need := func(f string) {
		if !slices.Contains(c.Files, f) {
			errs = append(errs, fmt.Errorf("%s is used by the case but not listed in files", f))
		}
	}
	if c.Reproducible {
		need("template.sql")
		for _, v := range []*Variant{c.Incident, c.Fixed} {
			need(v.File)
			if v.Undo != nil {
				need(*v.Undo)
			}
			if v.Queries != nil && !slices.ContainsFunc(c.Files, func(f string) bool { return strings.HasPrefix(f, "queries/") }) {
				errs = append(errs, fmt.Errorf("variant %s names queries/ but no query file is listed", v.File))
			}
		}
	}
	return errors.Join(errs...)
}

// yamlToJSON converts exactly one YAML document to JSON. Only plain mappings
// with string keys, sequences and scalars are accepted (no aliases, merges,
// tags beyond the core schema or duplicate keys); a timestamp scalar keeps
// its text, so dates validate as JSON Schema dates.
func yamlToJSON(b []byte) ([]byte, error) {
	dec := yaml.NewDecoder(bytes.NewReader(b))
	var doc yaml.Node
	if err := dec.Decode(&doc); err != nil {
		return nil, err
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); err != io.EOF {
		return nil, errors.New("expected exactly one YAML document")
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 {
		return nil, errors.New("expected one document")
	}
	v, err := nodeValue(doc.Content[0])
	if err != nil {
		return nil, err
	}
	return json.Marshal(v)
}

func nodeValue(n *yaml.Node) (any, error) {
	switch n.Kind {
	case yaml.MappingNode:
		m := make(map[string]any, len(n.Content)/2)
		for i := 0; i < len(n.Content); i += 2 {
			k, v := n.Content[i], n.Content[i+1]
			if k.Kind != yaml.ScalarNode || k.Tag != "!!str" {
				return nil, fmt.Errorf("line %d: mapping keys must be plain strings", k.Line)
			}
			if _, dup := m[k.Value]; dup {
				return nil, fmt.Errorf("line %d: duplicate key %q", k.Line, k.Value)
			}
			val, err := nodeValue(v)
			if err != nil {
				return nil, err
			}
			m[k.Value] = val
		}
		return m, nil
	case yaml.SequenceNode:
		out := make([]any, 0, len(n.Content))
		for _, c := range n.Content {
			v, err := nodeValue(c)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		return out, nil
	case yaml.ScalarNode:
		switch n.Tag {
		case "!!str", "!!timestamp":
			return n.Value, nil
		case "!!null":
			return nil, nil
		case "!!bool":
			return strconv.ParseBool(n.Value)
		case "!!int":
			i, err := strconv.ParseInt(n.Value, 10, 64)
			if err != nil {
				return nil, fmt.Errorf("line %d: integer %q: %w", n.Line, n.Value, err)
			}
			return i, nil
		case "!!float":
			f, err := strconv.ParseFloat(n.Value, 64)
			if err != nil {
				return nil, fmt.Errorf("line %d: number %q: %w", n.Line, n.Value, err)
			}
			return f, nil
		}
		return nil, fmt.Errorf("line %d: unsupported scalar tag %s", n.Line, n.Tag)
	case yaml.AliasNode:
		return nil, fmt.Errorf("line %d: YAML aliases are not allowed", n.Line)
	}
	return nil, fmt.Errorf("line %d: unsupported YAML node", n.Line)
}
