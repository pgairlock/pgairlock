package cli

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/pgairlock/pgairlock/internal/envelope"
)

// M-AC8 (negative): --pending history reads only from the lab. A non-lab
// DSN is refused by the lab guard before any connection, on every command.
func TestPendingHistory_LabOnly(t *testing.T) {
	dir := filepath.Join(flywayTestdata, "cic")
	for _, cmd := range []string{"lint", "plan", "rehearse"} {
		t.Run(cmd, func(t *testing.T) {
			out, stderr, code := runCLI(t, nil, cmd, "--json", "--from", "flyway", "--dir", dir, "--tool-version", "13.13.0",
				"--pending", "history", "--lab-dsn", "postgres://app:secret@db.example.com:5432/postgres")
			env := parseEnvelope(t, out)
			if code == 0 || env.OK || env.Error.Code != envelope.CodePolicyRefused || !strings.Contains(env.Error.Message, "not a lab target") {
				t.Fatalf("exit %d, want a policy refusal (not a lab target)\n%s%s", code, out, stderr)
			}
		})
	}
}

// --pending history needs an adapter that knows its history table; the
// refusal is invalid input, before the lab is touched.
func TestPendingHistory_UnsupportedTool(t *testing.T) {
	registerFake(t, fakeAdapter{})
	out, stderr, code := runCLI(t, nil, "lint", "--json", "--from", "faketool", "--dir", t.TempDir(), "--pending", "history",
		"--lab-dsn", "postgres://app:secret@db.example.com:5432/postgres")
	env := parseEnvelope(t, out)
	if code == 0 || env.OK || env.Error.Code != envelope.CodeInvalidInput || !strings.Contains(env.Error.Message, "--pending history is not supported for --from faketool") {
		t.Fatalf("exit %d, want invalid input\n%s%s", code, out, stderr)
	}
}

// The lab flags are only for --pending history on lint and plan.
func TestPendingHistory_LabFlagsNeedHistory(t *testing.T) {
	dir := filepath.Join(flywayTestdata, "cic")
	out, stderr, code := runCLI(t, nil, "lint", "--json", "--from", "flyway", "--dir", dir, "--tool-version", "13.13.0", "--template", "x")
	env := parseEnvelope(t, out)
	if code != envelope.ExitUsage || env.Error.Code != envelope.CodeUsage || !strings.Contains(env.Error.Message, "--template needs --pending history") {
		t.Fatalf("exit %d, want a usage error\n%s%s", code, out, stderr)
	}
	out, stderr, code = runCLI(t, nil, "plan", "--json", "--lab-dsn", "postgres://x@127.0.0.1/postgres", greenFixture)
	env = parseEnvelope(t, out)
	if code != envelope.ExitUsage || env.Error.Code != envelope.CodeUsage || !strings.Contains(env.Error.Message, "--lab-dsn needs --pending history") {
		t.Fatalf("single file: exit %d, want a usage error\n%s%s", code, out, stderr)
	}
}

// Prisma and Drizzle read their history only from the lab too (M-AC8).
func TestPendingHistory_PrismaDrizzleLabOnly(t *testing.T) {
	td := filepath.Join("..", "..", "pkg", "engine", "source")
	for tool, args := range map[string][]string{
		"prisma":  {"--dir", filepath.Join(td, "prisma", "testdata", "cic_mixed"), "--tool-version", "7.10.1"},
		"drizzle": {"--dir", filepath.Join(td, "drizzle", "testdata", "cic", "drizzle")},
	} {
		out, _, code := runCLI(t, nil, append([]string{"lint", "--json", "--from", tool, "--pending", "history",
			"--lab-dsn", "postgres://app:secret@db.example.com:5432/postgres"}, args...)...)
		env := parseEnvelope(t, out)
		if code == 0 || env.Error.Code != envelope.CodePolicyRefused || !strings.Contains(env.Error.Message, "not a lab target") {
			t.Errorf("%s: exit %d\n%s", tool, code, out)
		}
	}
}
