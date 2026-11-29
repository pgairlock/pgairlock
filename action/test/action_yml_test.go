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
