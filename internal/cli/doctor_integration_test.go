//go:build integration

package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/pgairlock/pgairlock/lab/golden"
	"github.com/pgairlock/pgairlock/lab/labtest"
)

// On a prepared lab (test template, this test's own lab roles) every doctor
// check passes; disk is always skipped (not measurable from a client).
func TestDoctorPreparedLabPasses(t *testing.T) {
	ctx := context.Background()
	dsn := labtest.DSN(t)
	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close(ctx)
	if err := golden.EnsureTestTemplate(ctx, admin); err != nil {
		t.Fatal(err)
	}
	_, cfg := labtest.Roles(t, admin)
	var out, errb bytes.Buffer
	code := Run(ctx, []string{"doctor", "--json", "--lab-dsn", dsn, "--lab-port", fmt.Sprint(admin.Config().Port),
		"--lab-config", cfg, "--template", golden.TestTemplate}, Deps{Stdout: &out, Stderr: &errb, Getenv: func(string) string { return "" }})
	var env struct {
		Data doctorData `json:"data"`
	}
	if err := json.Unmarshal(out.Bytes(), &env); err != nil {
		t.Fatalf("exit %d: %v\n%s%s", code, err, out.String(), errb.String())
	}
	if code != 0 || len(env.Data.Checks) != 7 {
		t.Fatalf("exit %d\n%s", code, out.String())
	}
	for _, c := range env.Data.Checks {
		want := checkPass
		if c.Name == "disk" {
			want = checkSkip
		}
		if c.Status != want && !(c.Name == "server_version" && c.Status == checkWarn) {
			t.Errorf("%s = %s (%s), want %s", c.Name, c.Status, c.Detail, want)
		}
	}
}
