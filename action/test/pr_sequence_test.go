package action_test

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestSameRepoPRCommentsBeforeFailure(t *testing.T) {
	if err := runPRSequence(t, readAction(t)); err != nil {
		t.Fatal(err)
	}
}

func TestPRSequenceRejectsMissingComment(t *testing.T) {
	a := readAction(t)
	a.Runs.Steps[4].Run = ":" // A silently skipped comment must not pass the sequence test.
	if runPRSequence(t, a) == nil {
		t.Fatal("missing comment accepted")
	}
}

// Execute the local steps from action.yml with a same-repo PR and comment=true.
// Upload actions are external services and are covered by the structural check.
func runPRSequence(t *testing.T, a action) error {
	t.Helper()
	root, err := filepath.Abs("../..")
	if err != nil {
		return err
	}
	tmp := t.TempDir()
	output, log := filepath.Join(tmp, "outputs"), filepath.Join(tmp, "gh.log")
	values := map[string]string{
		"github.action_path": filepath.Join(root, "action"),
		"github.repository":  "acme/shop", "github.event_name": "pull_request",
		"github.event.pull_request.head.repo.full_name": "acme/shop",
		"github.event.pull_request.number":              "12",
		"inputs.binary-path":                            filepath.Join(root, "action/test/fake-pgairlock"),
		"inputs.version":                                "", "inputs.github-token": "fake-token",
		"inputs.files": "action/test/fixtures/red/V4__idx.sql", "inputs.pattern": "",
		"inputs.pg-version": "17", "inputs.artifact-name": "red", "inputs.fail-on": "red",
		"inputs.comment": "true", "runner.temp": tmp,
		"inputs.from": "", "inputs.dir": "", "inputs.tool-version": "", "inputs.pending": "", "inputs.prisma-parse": "",
		"inputs.base-sha": "",
	}
	expression := regexp.MustCompile(`\$\{\{\s*([^{}]+?)\s*\}\}`)
	for _, s := range a.Runs.Steps {
		if s.Uses != "" {
			continue
		}
		if s.Name == "Decide" {
			if values["steps.run.outputs.exit-code"] != "1" || values["steps.run.outputs.verdict"] != "red" {
				return fmt.Errorf("run did not record a red proof with exit 1")
			}
			body, err := os.ReadFile(log + ".body")
			if err != nil {
				return fmt.Errorf("before Decide: %w", err)
			}
			proof, err := os.ReadFile(values["steps.run.outputs.markdown"])
			if err != nil {
				return err
			}
			if !bytes.Equal(body, proof) || !bytes.Contains(body, []byte("RED: do not approve")) {
				return fmt.Errorf("comment is not the red proof")
			}
			calls, err := os.ReadFile(log)
			if err != nil {
				return err
			}
			if !strings.Contains(string(calls), "api -X POST repos/acme/shop/issues/12/comments") {
				return fmt.Errorf("PR comment not posted")
			}
		}
		cmd := exec.Command("bash", "-e", "-c", s.Run)
		cmd.Dir = root
		// Isolate test controls from the caller's environment, including real GitHub tokens.
		for _, e := range os.Environ() {
			key := strings.SplitN(e, "=", 2)[0]
			if key == "PATH" || strings.HasPrefix(key, "FAKE_") || strings.HasPrefix(key, "GH_") || strings.HasPrefix(key, "GITHUB_") {
				continue
			}
			if _, overridden := s.Env[key]; !overridden {
				cmd.Env = append(cmd.Env, e)
			}
		}
		cmd.Env = append(cmd.Env, "PATH="+filepath.Join(root, "action/test/bin")+":"+os.Getenv("PATH"), "FAKE_GH_LOG="+log, "FAKE_VERDICT=red", "GITHUB_OUTPUT="+output, "TMPDIR="+tmp)
		for k, v := range s.Env {
			var missing string
			v = expression.ReplaceAllStringFunc(v, func(m string) string {
				key := strings.TrimSpace(expression.FindStringSubmatch(m)[1])
				value, ok := values[key]
				if !ok {
					missing = key
				}
				return value
			})
			if missing != "" {
				return fmt.Errorf("unknown expression %s", missing)
			}
			cmd.Env = append(cmd.Env, k+"="+v)
		}
		if err := os.WriteFile(output, nil, 0600); err != nil {
			return err
		}
		result, err := cmd.CombinedOutput()
		if s.Name == "Decide" {
			exit, ok := err.(*exec.ExitError)
			if !ok || exit.ExitCode() != 1 {
				return fmt.Errorf("Decide must fail with exit 1: %v: %s", err, result)
			}
			return nil
		}
		if err != nil {
			return fmt.Errorf("%s: %w: %s", s.Name, err, result)
		}
		b, err := os.ReadFile(output)
		if err != nil {
			return err
		}
		for _, line := range strings.Split(string(b), "\n") {
			if k, v, ok := strings.Cut(line, "="); ok {
				values["steps."+s.ID+".outputs."+k] = v
			}
		}
	}
	return fmt.Errorf("Decide not executed")
}
