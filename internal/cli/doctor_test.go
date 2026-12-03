package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pgairlock/pgairlock/lab/golden"
)

// A fake lab endpoint for unit tests; nothing connects to it.
const (
	fakeLabDSN  = "postgres://postgres:secret@127.0.0.1:6543/postgres?sslmode=disable"
	fakeLabPort = 6543
)

type fakeLab struct {
	version   int
	roles     map[string]labRole
	loginErr  map[string]error
	tmpl      *labTemplate
	closed    bool
	connected bool
}

func (f *fakeLab) ServerVersionNum(context.Context) (int, error) { return f.version, nil }
func (f *fakeLab) Role(_ context.Context, name string) (labRole, bool, error) {
	r, ok := f.roles[name]
	return r, ok, nil
}
func (f *fakeLab) Template(context.Context, string) (labTemplate, bool, error) {
	if f.tmpl == nil {
		return labTemplate{}, false, nil
	}
	return *f.tmpl, true, nil
}
func (f *fakeLab) Login(_ context.Context, user, _ string) error { return f.loginErr[user] }
func (f *fakeLab) Close()                                        { f.closed = true }

var goodRole = labRole{Login: true}

func healthyLab() *fakeLab {
	return &fakeLab{
		version:  170004,
		roles:    map[string]labRole{"r_rehearse": goodRole, "r_probe": goodRole},
		loginErr: map[string]error{},
		tmpl:     &labTemplate{IsTemplate: true, AllowConn: false, Size: 512 << 20},
	}
}

func writeLabConfig(t *testing.T, mode os.FileMode) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "lab.json")
	b := []byte(`{"rehearse":{"user":"r_rehearse","password":"a"},"probe":{"user":"r_probe","password":"b"}}`)
	if err := os.WriteFile(p, b, mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, mode); err != nil {
		t.Fatal(err)
	}
	return p
}

func doctorWith(t *testing.T, lab *fakeLab, mutate func(*doctorInputs)) map[string]doctorCheck {
	t.Helper()
	in := doctorInputs{dsn: fakeLabDSN, port: fakeLabPort, cfgPath: writeLabConfig(t, 0o600), template: "tmpl",
		connect: func(context.Context, string, int) (labInspector, error) {
			lab.connected = true
			return lab, nil
		}}
	if mutate != nil {
		mutate(&in)
	}
	checks := runDoctor(context.Background(), in)
	want := []string{"lab_endpoint", "lab_connect", "server_version", "lab_config", "lab_roles", "template", "disk"}
	if len(checks) != len(want) {
		t.Fatalf("got %d checks, want %d: %+v", len(checks), len(want), checks)
	}
	out := map[string]doctorCheck{}
	for i, c := range checks {
		if c.Name != want[i] {
			t.Fatalf("check %d is %q, want %q", i, c.Name, want[i])
		}
		if c.Status != "pass" && c.Status != "skip" && c.Fix == "" && !strings.HasPrefix(c.Detail, "skipped") {
			t.Errorf("%s is %s without a fix", c.Name, c.Status)
		}
		out[c.Name] = c
	}
	return out
}

func wantStatus(t *testing.T, got map[string]doctorCheck, want map[string]string) {
	t.Helper()
	for name, st := range want {
		if got[name].Status != st {
			t.Errorf("%s = %s (%s), want %s", name, got[name].Status, got[name].Detail, st)
		}
	}
}

func TestDoctorHealthyLabPasses(t *testing.T) {
	lab := healthyLab()
	got := doctorWith(t, lab, nil)
	wantStatus(t, got, map[string]string{"lab_endpoint": "pass", "lab_connect": "pass", "server_version": "pass",
		"lab_config": "pass", "lab_roles": "pass", "template": "pass", "disk": "skip"})
	if !strings.Contains(got["template"].Detail, "512.0 MiB") || !strings.Contains(got["disk"].Detail, "512.0 MiB") {
		t.Errorf("size not reported: %q / %q", got["template"].Detail, got["disk"].Detail)
	}
	if !lab.closed {
		t.Error("connection not closed")
	}
}

func TestDoctorEndpointRejectedSkipsServerChecks(t *testing.T) {
	lab := healthyLab()
	got := doctorWith(t, lab, func(in *doctorInputs) {
		in.dsn = "postgres://postgres:secret@db.example.com:6543/postgres"
	})
	wantStatus(t, got, map[string]string{"lab_endpoint": "fail", "lab_connect": "skip", "server_version": "skip",
		"lab_config": "pass", "lab_roles": "skip", "template": "skip", "disk": "skip"})
	if lab.connected {
		t.Error("connected to a non-lab endpoint")
	}
	if strings.Contains(got["lab_endpoint"].Detail, "secret") {
		t.Errorf("detail leaks the password: %q", got["lab_endpoint"].Detail)
	}
}

func TestDoctorConnectErrorSuggestsStartingTheLab(t *testing.T) {
	got := doctorWith(t, healthyLab(), func(in *doctorInputs) {
		in.connect = func(context.Context, string, int) (labInspector, error) { return nil, errors.New("connection refused") }
	})
	wantStatus(t, got, map[string]string{"lab_endpoint": "pass", "lab_connect": "fail", "server_version": "skip",
		"lab_roles": "skip", "template": "skip", "disk": "skip"})
	// The same lab start as the README and the quickstart (#260), on the inspected port.
	for _, want := range []string{"docker start pgairlock-lab",
		fmt.Sprintf("docker run -d --name pgairlock-lab -p 127.0.0.1:%d:5432 -e POSTGRES_PASSWORD=lab postgres:17", fakeLabPort)} {
		if !strings.Contains(got["lab_connect"].Fix, want) {
			t.Errorf("fix = %q, want %q", got["lab_connect"].Fix, want)
		}
	}
}

// Issue #260: one documented way to run the lab; no fix names the removed compose file.
func TestDoctorFixesUseTheDocumentedLabContainer(t *testing.T) {
	lab := healthyLab()
	lab.version = 130010 // warn: the version fix names the lab image
	got := doctorWith(t, lab, nil)
	for _, c := range got {
		if strings.Contains(c.Fix, "compose") {
			t.Errorf("%s fix = %q names docker compose", c.Name, c.Fix)
		}
	}
	if want := "docker exec pgairlock-lab df -h"; !strings.Contains(got["disk"].Fix, want) {
		t.Errorf("disk fix = %q, want %q", got["disk"].Fix, want)
	}
}

func TestDoctorVersionOutOfRangeWarns(t *testing.T) {
	for _, v := range []int{130010, 190000} {
		lab := healthyLab()
		lab.version = v
		got := doctorWith(t, lab, nil)
		wantStatus(t, got, map[string]string{"server_version": "warn", "template": "pass"})
	}
}

func TestDoctorConfigMissing(t *testing.T) {
	got := doctorWith(t, healthyLab(), func(in *doctorInputs) { in.cfgPath = filepath.Join(t.TempDir(), "none.json") })
	wantStatus(t, got, map[string]string{"lab_config": "fail", "lab_roles": "skip"})
	if !strings.Contains(got["lab_config"].Fix, "pgairlock lab init") {
		t.Errorf("fix = %q", got["lab_config"].Fix)
	}
}

func TestDoctorConfigReadableByOthers(t *testing.T) {
	got := doctorWith(t, healthyLab(), func(in *doctorInputs) { in.cfgPath = writeLabConfig(t, 0o644) })
	wantStatus(t, got, map[string]string{"lab_config": "fail", "lab_roles": "skip"})
	if !strings.Contains(got["lab_config"].Fix, "chmod 600") {
		t.Errorf("fix = %q", got["lab_config"].Fix)
	}
}

func TestDoctorRoleProblems(t *testing.T) {
	cases := map[string]func(*fakeLab){
		"missing":      func(l *fakeLab) { delete(l.roles, "r_probe") },
		"superuser":    func(l *fakeLab) { l.roles["r_rehearse"] = labRole{Login: true, Superuser: true} },
		"nologin":      func(l *fakeLab) { l.roles["r_probe"] = labRole{} },
		"member":       func(l *fakeLab) { l.roles["r_probe"] = labRole{Login: true, MemberOf: []string{"pg_monitor"}} },
		"bad_password": func(l *fakeLab) { l.loginErr["r_rehearse"] = errors.New("password authentication failed") },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			lab := healthyLab()
			mutate(lab)
			got := doctorWith(t, lab, nil)
			wantStatus(t, got, map[string]string{"lab_roles": "fail", "template": "pass"})
			// The template is valid: plain lab init repairs the roles and keeps it (#277).
			if fix := got["lab_roles"].Fix; !strings.Contains(fix, "pgairlock lab init") || strings.Contains(fix, "--force") {
				t.Errorf("fix = %q, want lab init without --force", fix)
			}
		})
	}
}

// Issue #277: the role and config fixes rebuild the template only when lab init would refuse it.
func TestDoctorRepairForcesOnlyAnInvalidTemplate(t *testing.T) {
	malformed := filepath.Join(t.TempDir(), "bad.json")
	if err := os.WriteFile(malformed, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name  string
		tmpl  *labTemplate
		force bool
	}{
		{"sealed", &labTemplate{IsTemplate: true}, false},
		{"missing", nil, false},
		{"not a template", &labTemplate{}, true},
		{"accepts connections", &labTemplate{IsTemplate: true, AllowConn: true}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lab := healthyLab()
			lab.tmpl = tc.tmpl
			delete(lab.roles, "r_probe")
			fixes := map[string]string{"lab_roles": doctorWith(t, lab, nil)["lab_roles"].Fix}
			for _, cfg := range []string{filepath.Join(t.TempDir(), "none.json"), malformed} {
				fixes["lab_config "+filepath.Base(cfg)] = doctorWith(t, lab, func(in *doctorInputs) { in.cfgPath = cfg })["lab_config"].Fix
			}
			for name, fix := range fixes {
				if !strings.Contains(fix, "pgairlock lab init") || strings.Contains(fix, "--force") != tc.force {
					t.Errorf("%s fix = %q, want --force=%v", name, fix, tc.force)
				}
			}
		})
	}
}

func TestDoctorTemplateProblems(t *testing.T) {
	missing := healthyLab()
	missing.tmpl = nil
	got := doctorWith(t, missing, nil)
	wantStatus(t, got, map[string]string{"template": "fail", "disk": "skip"})
	if !strings.Contains(got["template"].Fix, "pgairlock lab init --template tmpl") || strings.Contains(got["template"].Fix, "--force") {
		t.Errorf("missing fix = %q", got["template"].Fix)
	}
	for _, tmpl := range []labTemplate{{IsTemplate: false}, {IsTemplate: true, AllowConn: true}} {
		lab := healthyLab()
		lab.tmpl = &tmpl
		got := doctorWith(t, lab, nil)
		wantStatus(t, got, map[string]string{"template": "fail"})
		if !strings.Contains(got["template"].Fix, "--force") {
			t.Errorf("unmarked fix = %q", got["template"].Fix)
		}
	}
}

func TestDoctorCommandJSONAndExitCodes(t *testing.T) {
	orig := doctorConnect
	defer func() { doctorConnect = orig }()
	lab := healthyLab()
	doctorConnect = func(context.Context, string, int) (labInspector, error) { return lab, nil }
	cfg := writeLabConfig(t, 0o600)
	run := func(args ...string) (int, string) {
		var out, errb bytes.Buffer
		code := Run(context.Background(), append([]string{"doctor", "--lab-dsn", fakeLabDSN, "--lab-port", "6543",
			"--lab-config", cfg, "--template", "tmpl"}, args...), Deps{Stdout: &out, Stderr: &errb, Getenv: func(string) string { return "" }})
		return code, out.String() + errb.String()
	}
	code, out := run()
	if code != 0 || !strings.Contains(out, "lab_roles") || !strings.Contains(out, "pass") {
		t.Fatalf("healthy: exit %d\n%s", code, out)
	}
	lab.tmpl = nil
	code, out = run("--json")
	if code != 5 {
		t.Fatalf("failing check: exit %d, want 5\n%s", code, out)
	}
	var env struct {
		OK   bool `json:"ok"`
		Data struct {
			Checks []doctorCheck `json:"checks"`
		} `json:"data"`
		Recovery []string `json:"recovery"`
	}
	if err := json.Unmarshal([]byte(out), &env); err != nil {
		t.Fatalf("not one JSON envelope: %v\n%s", err, out)
	}
	if len(env.Data.Checks) != 7 || env.Data.Checks[5].Status != "fail" || len(env.Recovery) == 0 {
		t.Fatalf("envelope: %+v", env)
	}
}

// Review of #278: a malformed config cannot be repaired by lab init, which reloads it.
func TestDoctorConfigMalformedMovesItAside(t *testing.T) {
	p := filepath.Join(t.TempDir(), "lab.json")
	if err := os.WriteFile(p, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	got := doctorWith(t, healthyLab(), func(in *doctorInputs) { in.cfgPath = p })
	wantStatus(t, got, map[string]string{"lab_config": "fail"})
	fix := got["lab_config"].Fix
	if !strings.HasPrefix(fix, "mv "+p+" "+p+".bak && pgairlock lab init") {
		t.Errorf("fix = %q, want the invalid file moved aside before lab init", fix)
	}
}

// Review of #278: the repair targets the inspected lab, not the default one; no password in the fix.
func TestDoctorFixKeepsExplicitEndpoint(t *testing.T) {
	got := doctorWith(t, healthyLab(), func(in *doctorInputs) {
		in.cfgPath = filepath.Join(t.TempDir(), "none.json")
		in.dsnFlag, in.portFlag = true, true
	})
	fix := got["lab_config"].Fix
	if !strings.HasPrefix(fix, fmt.Sprintf("%s=%d pgairlock lab init", golden.LabPortEnv, fakeLabPort)) || !strings.Contains(fix, "--dsn '") {
		t.Errorf("fix = %q, want the port and the DSN of the inspected lab", fix)
	}
	if strings.Contains(fix, "secret") {
		t.Errorf("fix leaks the password: %q", fix)
	}
}

// Review of #278: the password is never echoed, whatever its encoding or the DSN form.
func TestDoctorFixRedactsEveryPasswordForm(t *testing.T) {
	for _, tc := range []struct{ name, dsn, password string }{
		{"percent-encoded", "postgres://postgres:p%40ss%3Aw%2Frd@127.0.0.1:6543/postgres?sslmode=disable", "p@ss:w/rd"},
		{"password inside the user name", "postgres://lab:la@127.0.0.1:6543/postgres?sslmode=disable", "la"},
		{"keyword form", "host=127.0.0.1 port=6543 user=postgres password='k3y w0rd' dbname=postgres sslmode=disable", "k3y w0rd"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := doctorInputs{dsn: tc.dsn, port: fakeLabPort, dsnFlag: true, template: defaultTemplate, cfgPath: golden.DefaultLabConfigPath()}
			fix := labInitFix(in, false)
			for _, leak := range []string{tc.password, url.QueryEscape(tc.password), url.PathEscape(tc.password)} {
				if strings.Contains(fix, ":"+leak+"@") || strings.Contains(fix, "password="+leak) || strings.Contains(fix, "password='"+leak) {
					t.Errorf("fix leaks the password: %q", fix)
				}
			}
			if !strings.Contains(fix, "<password>") || !strings.Contains(fix, "127.0.0.1:6543") {
				t.Errorf("fix = %q, want the endpoint with a <password> placeholder", fix)
			}
		})
	}
}

// Review of #278: paths in repair commands are shell-quoted.
func TestDoctorFixesShellQuotePaths(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "my lab")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	open := filepath.Join(dir, "it's.json")
	if err := os.WriteFile(open, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := doctorWith(t, healthyLab(), func(in *doctorInputs) { in.cfgPath = open })
	if want := "chmod 600 " + shellQuote(open); got["lab_config"].Fix != want || !strings.Contains(want, `'\''`) {
		t.Errorf("fix = %q, want %q", got["lab_config"].Fix, want)
	}
	missing := filepath.Join(dir, "none.json")
	got = doctorWith(t, healthyLab(), func(in *doctorInputs) { in.cfgPath = missing })
	if !strings.Contains(got["lab_config"].Fix, "--lab-config '"+missing+"'") {
		t.Errorf("fix = %q, want the quoted path", got["lab_config"].Fix)
	}
	if shellQuote("/plain/path.json") != "/plain/path.json" {
		t.Error("plain paths stay unquoted")
	}
}
