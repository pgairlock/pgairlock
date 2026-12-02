package action_test

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"go.yaml.in/yaml/v4"
)

type step struct {
	ID       string            `yaml:"id"`
	Env      map[string]string `yaml:"env"`
	Name     string            `yaml:"name"`
	Run      string            `yaml:"run"`
	Uses     string            `yaml:"uses"`
	If       string            `yaml:"if"`
	Continue any               `yaml:"continue-on-error"`
}
type action struct {
	Runs struct {
		Steps []step `yaml:"steps"`
	} `yaml:"runs"`
}

func readAction(t *testing.T) action {
	t.Helper()
	b, err := os.ReadFile("../action.yml")
	if err != nil {
		t.Fatal(err)
	}
	var a action
	if err := yaml.Unmarshal(b, &a); err != nil {
		t.Fatal(err)
	}
	return a
}

func TestActionStructure(t *testing.T) {
	if err := checkAction(readAction(t)); err != nil {
		t.Fatal(err)
	}
}

func TestActionRejectsRegressions(t *testing.T) {
	mutations := map[string]func(*action){
		"order":        func(a *action) { a.Runs.Steps[4], a.Runs.Steps[5] = a.Runs.Steps[5], a.Runs.Steps[4] },
		"missing step": func(a *action) { a.Runs.Steps = a.Runs.Steps[:5] },
		"soft decide":  func(a *action) { a.Runs.Steps[5].Continue = true },
	}
	for _, i := range []int{2, 3, 4} {
		mutations[fmt.Sprintf("always %d", i)] = func(a *action) { a.Runs.Steps[i].If = strings.ReplaceAll(a.Runs.Steps[i].If, "always()", "success()") }
	}
	for _, i := range []int{3, 4} {
		mutations[fmt.Sprintf("fork %d", i)] = func(a *action) {
			a.Runs.Steps[i].If = strings.ReplaceAll(a.Runs.Steps[i].If, "head.repo.full_name == github.repository", "head.repo.full_name != github.repository")
		}
	}
	for name, mutate := range mutations {
		t.Run(name, func(t *testing.T) {
			a := readAction(t)
			mutate(&a)
			if checkAction(a) == nil {
				t.Fatal("unsafe action accepted")
			}
		})
	}
}

func checkAction(a action) error {
	steps := a.Runs.Steps
	targets := []string{"resolve-binary.sh", "run.sh", "actions/upload-artifact@", "github/codeql-action/upload-sarif@", "comment.sh", "decide.sh"}
	if len(steps) != len(targets) {
		return fmt.Errorf("expected six ordered steps, got %d", len(steps))
	}
	for i, target := range targets {
		if !strings.Contains(steps[i].Run+steps[i].Uses, target) {
			return fmt.Errorf("step %d must invoke %s", i+1, target)
		}
	}
	// Compare the complete conditions: merely finding a guard substring would accept
	// bypasses such as `true || guard` or `!always()`.
	conditions := map[int]string{
		2: "${{ always() && steps.run.outputs.out-dir != '' }}",
		3: "${{ always() && inputs.sarif == 'true' && steps.run.outputs.sarif != '' && (github.event_name != 'pull_request' || github.event.pull_request.head.repo.full_name == github.repository) }}",
		4: "${{ always() && inputs.comment == 'true' && github.event_name == 'pull_request' && github.event.pull_request.head.repo.full_name == github.repository && steps.run.outputs.markdown != '' }}",
	}
	for i, want := range conditions {
		if strings.Join(strings.Fields(steps[i].If), " ") != want {
			return fmt.Errorf("unsafe condition on %s", steps[i].Name)
		}
	}
	if steps[5].Continue != nil {
		return fmt.Errorf("Decide must not have continue-on-error")
	}
	return nil
}

// #307: the migration-source inputs reach run.sh through the environment, with the
// pull request's base commit for changed-migration detection.
func TestActionSourceInputs(t *testing.T) {
	b, err := os.ReadFile("../action.yml")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Inputs  map[string]struct{ Default string } `yaml:"inputs"`
		Outputs map[string]struct{ Value string }   `yaml:"outputs"`
	}
	if err := yaml.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	env := readAction(t).Runs.Steps[1].Env
	for input, name := range map[string]string{"from": "INPUT_FROM", "dir": "INPUT_DIR", "tool-version": "INPUT_TOOL_VERSION",
		"pending": "INPUT_PENDING", "prisma-parse": "INPUT_PRISMA_PARSE"} {
		if _, ok := doc.Inputs[input]; !ok {
			t.Errorf("input %s missing", input)
		}
		if got, want := env[name], "${{ inputs."+input+" }}"; got != want {
			t.Errorf("run step env %s = %q, want %q", name, got, want)
		}
	}
	if got := env["BASE_SHA"]; got != "${{ inputs.base-sha }}" {
		t.Errorf("run step env BASE_SHA = %q", got)
	}
	if got := doc.Inputs["base-sha"].Default; got != "${{ github.event.pull_request.base.sha }}" {
		t.Errorf("input base-sha defaults to %q, want the pull request's base commit", got)
	}
	if got := doc.Outputs["skipped"].Value; got != "${{ steps.run.outputs.skipped }}" {
		t.Errorf("output skipped = %q", got)
	}
}
