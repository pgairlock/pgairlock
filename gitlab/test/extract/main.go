// Command extract prints the script of the pgairlock job in gitlab/templates/pgairlock.yml as
// one bash script (entries joined in order, stopping at the first failing entry like the
// GitLab runner), so CI can run the template's own script without a GitLab instance.
// Usage: go run ./gitlab/test/extract [TEMPLATE] > job-script.sh
package main

import (
	"bytes"
	"fmt"
	"os"

	"go.yaml.in/yaml/v4"
)

func main() {
	path := "gitlab/templates/pgairlock.yml"
	if len(os.Args) > 1 {
		path = os.Args[1]
	}
	b, err := os.ReadFile(path)
	if err != nil {
		fail(err)
	}
	dec := yaml.NewDecoder(bytes.NewReader(b))
	var spec any
	if err := dec.Decode(&spec); err != nil {
		fail(err)
	}
	var jobs map[string]struct {
		Script []string `yaml:"script"`
	}
	if err := dec.Decode(&jobs); err != nil {
		fail(err)
	}
	j, ok := jobs["pgairlock"]
	if !ok || len(j.Script) == 0 {
		fail(fmt.Errorf("%s: no pgairlock job script", path))
	}
	fmt.Println("#!/usr/bin/env bash")
	fmt.Println("set -eo pipefail")
	for _, s := range j.Script {
		fmt.Println(s)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "extract:", err)
	os.Exit(1)
}
