// Package workload loads declared synthetic workloads; it does not execute SQL.
package workload

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"go.yaml.in/yaml/v4"
)

// Config is the complete workload. Slice order and exact SQL text are significant.
type Config struct {
	Seed        int64    `yaml:"seed" json:"seed"`
	OfferedQPS  int      `yaml:"offered_qps" json:"offered_qps"`
	Concurrency int      `yaml:"concurrency" json:"concurrency"`
	HotTables   []string `yaml:"hot_tables" json:"hot_tables"`
	Mix         []Query  `yaml:"mix" json:"mix"`
}

// Query declares a template and its percentage of the offered queries.
// Params are ordered to match SQL placeholders. SQL must be one statement
// that does not control transactions (checked lexically); its semantics are
// not validated.
type Query struct {
	Name   string      `yaml:"name" json:"name"`
	SQL    string      `yaml:"sql" json:"sql"`
	Weight int         `yaml:"weight" json:"weight"`
	Params []Parameter `yaml:"params" json:"params"`
}

// Parameter declares a uniform_int generator over an inclusive nonnegative range.
type Parameter struct {
	Generator string `yaml:"generator" json:"generator"`
	Min       int64  `yaml:"min" json:"min"`
	Max       int64  `yaml:"max" json:"max"`
}

// Load reads exactly one YAML document, rejecting unknown keys and invalid values.
// QPS is 1..1,000,000, concurrency is 1..1024, seed is 0..MaxInt64,
// and positive integer mix weights must total 100.
func Load(path string) (Config, error) {
	var c Config
	data, err := os.ReadFile(path)
	if err != nil {
		return c, fmt.Errorf("workload: %w", err)
	}
	// Inspect scalar tags before decoding: YAML's integer decoder otherwise
	// coerces fractional values, and null silently becomes a Go zero value.
	var doc yaml.Node
	dec := yaml.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(&doc); err != nil {
		return c, fmt.Errorf("workload: %w", err)
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); err != io.EOF {
		return c, fmt.Errorf("workload: expected exactly one document")
	}
	if len(doc.Content) != 1 {
		return c, fmt.Errorf("workload: expected mapping")
	}
	if err := checkShape(doc.Content[0], "seed", "offered_qps", "concurrency", "hot_tables", "mix"); err != nil {
		return c, err
	}
	dec = yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&c); err != nil {
		return Config{}, fmt.Errorf("workload: %w", err)
	}
	if err := c.validate(); err != nil {
		return Config{}, err
	}
	return c, nil
}

// checkShape rejects YAML aliases, merges, nulls and implicit scalar coercion.
func checkShape(n *yaml.Node, required ...string) error {
	if n.Kind != yaml.MappingNode {
		return fmt.Errorf("workload: expected mapping")
	}
	seen := map[string]bool{}
	for i := 0; i < len(n.Content); i += 2 {
		key, value := n.Content[i], n.Content[i+1]
		if key.Tag != "!!str" || seen[key.Value] {
			return fmt.Errorf("workload: invalid or duplicate key %q", key.Value)
		}
		seen[key.Value] = true
		var fields []string
		switch key.Value {
		case "mix":
			fields = []string{"name", "sql", "weight", "params"}
		case "params":
			fields = []string{"generator", "min", "max"}
		case "hot_tables":
			if value.Kind != yaml.SequenceNode {
				return fmt.Errorf("workload: hot_tables must be a list")
			}
			for _, item := range value.Content {
				if item.Kind != yaml.ScalarNode || item.Tag != "!!str" {
					return fmt.Errorf("workload: hot table must be a string")
				}
			}
			continue
		default:
			tag := "!!str"
			switch key.Value {
			case "seed", "offered_qps", "concurrency", "weight", "min", "max":
				tag = "!!int"
			}
			if value.Kind != yaml.ScalarNode || value.Tag != tag {
				return fmt.Errorf("workload: invalid type for %s", key.Value)
			}
		}
		if fields != nil {
			if value.Kind != yaml.SequenceNode {
				return fmt.Errorf("workload: %s must be a list", key.Value)
			}
			for _, item := range value.Content {
				if err := checkShape(item, fields...); err != nil {
					return err
				}
			}
		}
	}
	for _, key := range required {
		if !seen[key] {
			return fmt.Errorf("workload: missing %s", key)
		}
	}
	return nil
}

func (c Config) validate() error {
	if c.Seed < 0 || c.OfferedQPS < 1 || c.OfferedQPS > 1000000 || c.Concurrency < 1 || c.Concurrency > 1024 {
		return fmt.Errorf("workload: seed, offered_qps or concurrency out of range")
	}
	tables := map[string]bool{}
	for _, table := range c.HotTables {
		if strings.TrimSpace(table) == "" || tables[table] {
			return fmt.Errorf("workload: empty or duplicate hot table")
		}
		tables[table] = true
	}
	if len(tables) == 0 || len(c.Mix) == 0 {
		return fmt.Errorf("workload: hot_tables and mix must not be empty")
	}
	names := map[string]bool{}
	total := 0
	for _, q := range c.Mix {
		if strings.TrimSpace(q.Name) == "" || names[q.Name] || strings.TrimSpace(q.SQL) == "" {
			return fmt.Errorf("workload: empty SQL or empty/duplicate query name")
		}
		names[q.Name] = true
		if err := checkStatement(q.SQL); err != nil {
			return fmt.Errorf("workload: query %s: %w", q.Name, err)
		}
		if q.Weight < 1 || q.Weight > 100 || total > 100-q.Weight {
			return fmt.Errorf("workload: invalid mix weights")
		}
		total += q.Weight
		for _, p := range q.Params {
			if p.Generator != "uniform_int" || p.Min < 0 || p.Max < p.Min {
				return fmt.Errorf("workload: invalid parameter generator or range in %s", q.Name)
			}
		}
	}
	if total != 100 {
		return fmt.Errorf("workload: mix weights must total 100")
	}
	return nil
}

// Sha returns lowercase SHA-256 of canonical JSON, independent of YAML layout.
// It covers all configuration fields; callers should use a Config from Load.
func (c Config) Sha() string {
	data, _ := json.Marshal(c) // This type contains only JSON-supported values.
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
