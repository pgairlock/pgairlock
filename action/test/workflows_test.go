package action_test

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"go.yaml.in/yaml/v4"
)

func TestWorkflowSafety(t *testing.T) {
	root := "../.."
	if override := os.Getenv("PGAIRLOCK_WORKFLOW_ROOT"); override != "" {
		root = override
	}
	paths, err := filepath.Glob(filepath.Join(root, ".github/workflows/*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) == 0 {
		t.Fatal("no workflows found")
	}
	paths = append(paths, filepath.Join(root, "action/README.md"), filepath.Join(root, "docs/site/src/content/docs/github-action.md"))
	for _, path := range paths {
		if ext := filepath.Ext(path); ext != ".yml" && ext != ".yaml" && ext != ".md" {
			continue
		}
		t.Run(path, func(t *testing.T) {
			b, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			blocks := []string{string(b)}
			if filepath.Ext(path) == ".md" {
				blocks = nil
				for _, m := range regexp.MustCompile("(?ms)^```ya?ml[^\\n]*\\n(.*?)^```[ \\t]*$").FindAllStringSubmatch(string(b), -1) {
					blocks = append(blocks, m[1])
				}
				if len(blocks) == 0 {
					t.Fatal("no YAML examples found")
				}
			}
			for i, block := range blocks {
				if err := checkWorkflow(block); err != nil {
					t.Errorf("YAML block %d: %v", i+1, err)
				}
			}
		})
	}
}

func TestWorkflowGuardRejectsUnsafeYAML(t *testing.T) {
	for name, input := range map[string]string{
		"scalar trigger":      "on: pull_request_target\npermissions: {}",
		"list trigger":        "on: [push, pull_request_target]\npermissions: {}",
		"map trigger":         "on: {pull_request_target: {}}\npermissions: {}",
		"quoted write-all":    "on: push\npermissions: 'write-all'",
		"job write-all":       "permissions: {}\njobs: {build: {permissions: write-all}}",
		"missing permissions": "on: push\njobs: {build: {permissions: {contents: read}}}",
		"null permissions":    "on: push\npermissions:",
		"malformed":           "permissions: [",
	} {
		t.Run(name, func(t *testing.T) {
			if checkWorkflow(input) == nil {
				t.Fatal("unsafe workflow accepted")
			}
		})
	}
	for _, input := range []string{
		"on: pull_request # never pull_request_target\npermissions: {}",
		"on: [push, pull_request]\npermissions: read-all",
		"'on': {pull_request: {}}\n'permissions': {contents: read}\njobs: {build: {permissions: {pull-requests: write}}}",
	} {
		if err := checkWorkflow(input); err != nil {
			t.Error(err)
		}
	}
}

func checkWorkflow(input string) error {
	var doc map[string]any
	decoder := yaml.NewDecoder(strings.NewReader(input))
	if err := decoder.Decode(&doc); err != nil {
		return err
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return fmt.Errorf("expected one YAML document")
	}
	if doc["permissions"] == nil {
		return fmt.Errorf("missing top-level permissions")
	}
	var forbiddenTrigger func(any) bool
	forbiddenTrigger = func(v any) bool {
		switch v := v.(type) {
		case string:
			return v == "pull_request_target"
		case []any:
			for _, x := range v {
				if forbiddenTrigger(x) {
					return true
				}
			}
		case map[string]any:
			_, found := v["pull_request_target"]
			return found
		}
		return false
	}
	if forbiddenTrigger(doc["on"]) {
		return fmt.Errorf("pull_request_target is forbidden")
	}
	var checkPermissions func(any) error
	checkPermissions = func(v any) error {
		switch v := v.(type) {
		case map[string]any:
			for k, x := range v {
				if k == "permissions" && x == "write-all" {
					return fmt.Errorf("permissions: write-all is forbidden")
				}
				if err := checkPermissions(x); err != nil {
					return err
				}
			}
		case []any:
			for _, x := range v {
				if err := checkPermissions(x); err != nil {
					return err
				}
			}
		}
		return nil
	}
	return checkPermissions(doc)
}
