package gitlab_test

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v4"
)

type input struct {
	Default any      `yaml:"default"`
	Type    string   `yaml:"type"`
	Options []string `yaml:"options"`
}

type header struct {
	Spec struct {
		Inputs map[string]input `yaml:"inputs"`
	} `yaml:"spec"`
}

type job struct {
	Stage string `yaml:"stage"`
	Image struct {
		Name       string   `yaml:"name"`
		Entrypoint []string `yaml:"entrypoint"`
	} `yaml:"image"`
	Rules []struct {
		If      string `yaml:"if"`
		Changes struct {
			Paths []string `yaml:"paths"`
		} `yaml:"changes"`
	} `yaml:"rules"`
	Variables map[string]any `yaml:"variables"`
	Script    []string       `yaml:"script"`
	Artifacts struct {
		When    string   `yaml:"when"`
		Paths   []string `yaml:"paths"`
		Reports struct {
			CodeQuality string `yaml:"codequality"`
		} `yaml:"reports"`
	} `yaml:"artifacts"`
}

// readTemplate parses the component template: the spec header, then the job document.
func readTemplate(t *testing.T) (header, map[string]job, string) {
	t.Helper()
	b, err := os.ReadFile("../templates/pgairlock.yml")
	if err != nil {
		t.Fatal(err)
	}
	dec := yaml.NewDecoder(bytes.NewReader(b))
	var h header
	if err := dec.Decode(&h); err != nil {
		t.Fatal(err)
	}
	var jobs map[string]job
	if err := dec.Decode(&jobs); err != nil {
		t.Fatal(err)
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		t.Fatalf("want exactly two YAML documents (spec, jobs), got more or %v", err)
	}
	return h, jobs, string(b)
}

func TestTemplateStructure(t *testing.T) {
	h, jobs, raw := readTemplate(t)
	j, ok := jobs["pgairlock"]
	if !ok || len(jobs) != 1 {
		t.Fatalf("want one job named pgairlock, got %d jobs", len(jobs))
	}
	if j.Image.Name != "$[[ inputs.image_prefix ]]postgres:$[[ inputs.pg_version ]]" || !slices.Equal(j.Image.Entrypoint, []string{""}) {
		t.Errorf("the job image must be postgres:<pg_version> with an empty entrypoint, got %q %q", j.Image.Name, j.Image.Entrypoint)
	}
	if !slices.Equal(h.Spec.Inputs["pg_version"].Options, []string{"15", "16", "17", "18"}) {
		t.Errorf("pg_version options: %v", h.Spec.Inputs["pg_version"].Options)
	}
	if !slices.Equal(h.Spec.Inputs["fail_on"].Options, []string{"red", "amber", "never"}) || h.Spec.Inputs["fail_on"].Default != "red" {
		t.Errorf("fail_on: %+v", h.Spec.Inputs["fail_on"])
	}
	if len(j.Rules) != 1 || j.Rules[0].If != `$CI_PIPELINE_SOURCE == "merge_request_event"` ||
		!slices.Equal(j.Rules[0].Changes.Paths, []string{"$[[ inputs.migrations ]]"}) {
		t.Errorf("the job must run only in merge request pipelines that change migrations: %+v", j.Rules)
	}
	if j.Artifacts.When != "always" {
		t.Errorf("artifacts must be uploaded when the job fails (when: always), got %q", j.Artifacts.When)
	}
	out, _ := j.Variables["PGAIRLOCK_OUT_DIR"].(string)
	if out != "$CI_PROJECT_DIR/pgairlock" || !slices.Contains(j.Artifacts.Paths, "pgairlock/") ||
		j.Artifacts.Reports.CodeQuality != "pgairlock/gl-code-quality-report.json" {
		t.Errorf("artifacts and the Code Quality report must come from PGAIRLOCK_OUT_DIR: out=%q paths=%v report=%q", out, j.Artifacts.Paths, j.Artifacts.Reports.CodeQuality)
	}

	// Inputs reach the scripts only through variables: no interpolation inside script.
	for i, s := range j.Script {
		if strings.Contains(s, "$[[") {
			t.Errorf("script entry %d interpolates an input; pass it through variables", i+1)
		}
	}
	// Every declared input is used and every used input is declared.
	used := map[string]bool{}
	for _, m := range regexp.MustCompile(`\$\[\[\s*inputs\.([a-z_]+)\s*\]\]`).FindAllStringSubmatch(raw, -1) {
		used[m[1]] = true
	}
	for name := range h.Spec.Inputs {
		if !used[name] {
			t.Errorf("input %s is declared but not used", name)
		}
	}
	for name := range used {
		if _, ok := h.Spec.Inputs[name]; !ok {
			t.Errorf("input %s is used but not declared", name)
		}
	}
	// A shell command or a file list must not be expanded by GitLab.
	for _, name := range []string{"PGAIRLOCK_TEMPLATE_COMMAND", "PGAIRLOCK_FILES", "PGAIRLOCK_MIGRATIONS", "PGAIRLOCK_DIR"} {
		v, ok := j.Variables[name].(map[string]any)
		if !ok || v["expand"] != false {
			t.Errorf("variable %s must set expand: false", name)
		}
	}
}

// TestTemplateEmbedsScripts checks that the template carries the current scripts byte for
// byte (gitlab/build-template.sh regenerates it), so the tested scripts are the shipped ones.
func TestTemplateEmbedsScripts(t *testing.T) {
	_, jobs, _ := readTemplate(t)
	body := strings.Join(jobs["pgairlock"].Script, "\n")
	re := regexp.MustCompile(`(?ms)^cat > "\$PGAIRLOCK_SCRIPTS/([a-z-]+\.sh)" <<'PGAIRLOCK_SCRIPT_EOF'\n(.*?)^PGAIRLOCK_SCRIPT_EOF$`)
	found := map[string]string{}
	for _, m := range re.FindAllStringSubmatch(body, -1) {
		found[m[1]] = m[2]
	}
	paths, err := filepath.Glob("../scripts/*.sh")
	if err != nil || len(paths) == 0 {
		t.Fatalf("no scripts: %v", err)
	}
	for _, p := range paths {
		name := filepath.Base(p)
		want, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		got, ok := found[name]
		if !ok {
			t.Errorf("%s is not embedded in the template; run gitlab/build-template.sh", name)
			continue
		}
		if got != string(want) {
			t.Errorf("%s in the template differs from gitlab/scripts/%s; run gitlab/build-template.sh", name, name)
		}
	}
	if len(found) != len(paths) {
		t.Errorf("template embeds %d scripts, gitlab/scripts has %d", len(found), len(paths))
	}
	if !strings.Contains(body, `bash "$PGAIRLOCK_SCRIPTS/job.sh"`) {
		t.Error("the template does not run job.sh")
	}
}
