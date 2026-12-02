package npm

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The lockfiles are trimmed from real installs of prisma@7.10.1 (see the
// prisma adapter's testdata README): npm 11 lockfileVersion 3, pnpm 10
// lockfileVersion 9.0, yarn 1.
func TestVersionFromLockfiles(t *testing.T) {
	for _, kind := range []string{"npm", "pnpm", "yarn"} {
		dir := filepath.Join("testdata", kind)
		v, f, err := Version(dir, "prisma")
		if err != nil || v != "7.10.1" || f == nil {
			t.Fatalf("%s: version %q file %+v err %v", kind, v, f, err)
		}
		if !strings.HasSuffix(f.Rel, map[string]string{"npm": "package-lock.json", "pnpm": "pnpm-lock.yaml", "yarn": "yarn.lock"}[kind]) {
			t.Errorf("%s: lockfile %q", kind, f.Rel)
		}
	}
}

// The nearest lockfile wins, found from a subdirectory; its path is relative
// to the start directory.
func TestVersionWalksUp(t *testing.T) {
	root := t.TempDir()
	write(t, root, ".git", "gitdir: elsewhere\n")
	write(t, root, "package-lock.json", `{"lockfileVersion":3,"packages":{"node_modules/prisma":{"version":"7.3.0"}}}`)
	sub := filepath.Join(root, "prisma", "migrations")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	v, f, err := Version(sub, "prisma")
	if err != nil || v != "7.3.0" || f.Rel != "../../package-lock.json" {
		t.Fatalf("version %q file %+v err %v", v, f, err)
	}
}

// Two different versions of the package in one lockfile (or two lockfiles
// that disagree) cannot say which one runs.
func TestVersionAmbiguous(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, ".git", "")
	write(t, dir, "yarn.lock", "prisma@^7.3.0:\n  version \"7.3.0\"\n\nprisma@^7.10.0:\n  version \"7.10.1\"\n")
	if _, _, err := Version(dir, "prisma"); err == nil || !strings.Contains(err.Error(), "7.10.1") {
		t.Fatalf("err %v, want an ambiguity naming both versions", err)
	}
	dir = t.TempDir()
	write(t, dir, ".git", "")
	write(t, dir, "yarn.lock", "prisma@^7.3.0:\n  version \"7.3.0\"\n")
	write(t, dir, "package-lock.json", `{"packages":{"node_modules/prisma":{"version":"7.10.1"}}}`)
	if _, _, err := Version(dir, "prisma"); err == nil {
		t.Fatal("two lockfiles that disagree: want an error")
	}
}

// No lockfile, or the package not in it: no version and no error.
func TestVersionAbsent(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, ".git", "")
	if v, f, err := Version(dir, "prisma"); v != "" || f != nil || err != nil {
		t.Fatalf("%q %+v %v", v, f, err)
	}
	write(t, dir, "package-lock.json", `{"packages":{"node_modules/pg":{"version":"8.23.1"}}}`)
	if v, _, err := Version(dir, "prisma"); v != "" || err != nil {
		t.Fatalf("%q %v", v, err)
	}
}

// Berry (yarn 2+) writes "name@npm:range" keys and an unquoted version.
func TestVersionYarnBerry(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, ".git", "")
	write(t, dir, "yarn.lock", "__metadata:\n  version: 8\n\n\"drizzle-orm@npm:^0.45.4\":\n  version: 0.45.4\n  resolution: \"drizzle-orm@npm:0.45.4\"\n")
	if v, _, err := Version(dir, "drizzle-orm"); v != "0.45.4" || err != nil {
		t.Fatalf("%q %v", v, err)
	}
}

func TestDependencies(t *testing.T) {
	root := t.TempDir()
	write(t, root, ".git", "")
	write(t, root, "package.json", `{"dependencies":{"pg":"^8"},"devDependencies":{"drizzle-kit":"^0.31"}}`)
	sub := filepath.Join(root, "drizzle")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	deps, f, err := Dependencies(sub)
	if err != nil || f.Rel != "../package.json" || deps["pg"] != "^8" || deps["drizzle-kit"] != "^0.31" {
		t.Fatalf("deps %v file %+v err %v", deps, f, err)
	}
	empty := t.TempDir()
	write(t, empty, ".git", "")
	if _, f, err := Dependencies(empty); f != nil || err != nil {
		t.Fatalf("no package.json: %+v %v", f, err)
	}
}

func write(t *testing.T, dir, name, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}
