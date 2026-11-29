// Package schema embeds the pgairlock v1 JSON Schemas and validates documents
// against them. The .json files in this directory are the public contract;
// Go types in pkg/proof and internal/envelope mirror them.
package schema

import (
	"bytes"
	"embed"
	"fmt"
	"sync"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

//go:embed *.v1.json
var files embed.FS

//go:embed examples/*.json
var exampleFS embed.FS

// Raw returns a schema file's bytes, e.g. Raw("adversary-output.v1.json").
func Raw(name string) ([]byte, error) { return files.ReadFile(name) }

// Example returns a valid example document, e.g. Example("proof-green.json").
func Example(name string) ([]byte, error) { return exampleFS.ReadFile("examples/" + name) }

// BaseURL is the $id prefix shared by all schemas.
const BaseURL = "https://pgairlock.dev/schema/"

// Names lists the embedded schema files.
var Names = []string{
	"adversary-output.v1.json",
	"attack-params.v1.json",
	"change-request.v1.json",
	"envelope.v1.json",
	"manifest.v1.json",
	"observation.v1.json",
	"plan.v1.json",
	"proof.v1.json",
}

var (
	once     sync.Once
	compiled map[string]*jsonschema.Schema
	errInit  error
)

func compileAll() {
	c := jsonschema.NewCompiler()
	c.DefaultDraft(jsonschema.Draft2020)
	c.AssertFormat()
	for _, n := range Names {
		b, err := files.ReadFile(n)
		if err != nil {
			errInit = err
			return
		}
		doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(b))
		if err != nil {
			errInit = fmt.Errorf("%s: %w", n, err)
			return
		}
		if err := c.AddResource(BaseURL+n, doc); err != nil {
			errInit = fmt.Errorf("%s: %w", n, err)
			return
		}
	}
	compiled = make(map[string]*jsonschema.Schema, len(Names))
	for _, n := range Names {
		s, err := c.Compile(BaseURL + n)
		if err != nil {
			errInit = fmt.Errorf("%s: %w", n, err)
			return
		}
		compiled[n] = s
	}
}

// Compile returns the compiled schema for a file name such as "proof.v1.json".
func Compile(name string) (*jsonschema.Schema, error) {
	once.Do(compileAll)
	if errInit != nil {
		return nil, errInit
	}
	s, ok := compiled[name]
	if !ok {
		return nil, fmt.Errorf("schema: unknown schema %q", name)
	}
	return s, nil
}

// Validate checks a JSON document against the named schema.
func Validate(name string, doc []byte) error {
	s, err := Compile(name)
	if err != nil {
		return err
	}
	inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(doc))
	if err != nil {
		return fmt.Errorf("schema: %s: invalid JSON: %w", name, err)
	}
	return s.Validate(inst)
}
